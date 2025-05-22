package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type Datasource struct {
	httpClient *http.Client
	path       string
}

type Config struct {
	Path string `json:"path"`
}

type LokiResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func NewDatasource(_ context.Context, settings backend.DataSourceInstanceSettings) (instancemgmt.Instance, error) {
	var config Config
	if err := json.Unmarshal(settings.JSONData, &config); err != nil {
		log.DefaultLogger.Error("Failed to parse datasource configuration", "error", err)
		return nil, err
	}
	ds := &Datasource{
		httpClient: &http.Client{},
		path:       config.Path,
	}

	return ds, nil
}

func (d *Datasource) QueryData(ctx context.Context, req *backend.QueryDataRequest) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()

	for _, query := range req.Queries {
		var rawQuery map[string]interface{}
		if err := json.Unmarshal(query.JSON, &rawQuery); err != nil {
			log.DefaultLogger.Error("Failed to unmarshal query JSON", "error", err)
			return nil, fmt.Errorf("failed to parse query JSON: %w", err)
		}

		queryText, ok := rawQuery["queryText"].(string)
		if !ok || queryText == "" {
			return nil, fmt.Errorf("queryText is required and cannot be empty")
		}

		parsedQuery := make(map[string]string)
		queryParts := strings.Split(queryText[1:len(queryText)-1], ",")
		for _, part := range queryParts {
			kv := strings.SplitN(part, "=", 2)
			if len(kv) == 2 {
				key := strings.TrimSpace(kv[0])
				valueRaw := strings.TrimSpace(kv[1])

				var value string
				// We will try to remove outer quotes, if any
				if unq, err := strconv.Unquote(valueRaw); err == nil {
					value = unq
				} else {
					value = valueRaw
				}

				if strings.HasSuffix(key, "~") { // for the ~ operator - regular expression, values ​​are not in quotes
					parsedQuery[strings.TrimSuffix(key, "~")] = "~" + value
				} else {
					parsedQuery[key] = value
				}
			} else {
				log.DefaultLogger.Warn("Invalid query part", "part", part)
			}
		}

		queryConditions := []string{}
		for key, value := range parsedQuery {
			if strings.HasPrefix(value, "~") {
				// Regular expression operator, leave without quotes
				queryConditions = append(queryConditions, fmt.Sprintf("%s=%s", key, value))
			} else {
				// Escape the string value via strconv.Quote to insert it correctly into LogQL
				quotedValue := strconv.Quote(value)
				queryConditions = append(queryConditions, fmt.Sprintf("%s=%s", key, quotedValue))
			}
		}
		queryString := fmt.Sprintf("{%s}", strings.Join(queryConditions, ","))
		escapedQuery := url.QueryEscape(queryString)
		log.DefaultLogger.Debug("Generated LogQL query string", "queryString", escapedQuery)

		timeRange := query.TimeRange
		startTime := timeRange.From.UnixNano()
		endTime := timeRange.To.UnixNano()

		if !strings.HasPrefix(d.path, "http://") && !strings.HasPrefix(d.path, "https://") {
			d.path = "http://" + d.path
		}

		lokiPath := d.path
		url := fmt.Sprintf("%s/loki/api/v1/query_range?query=%s&start=%d&end=%d", lokiPath, escapedQuery, startTime, endTime)
		httpReq, err := http.NewRequest("GET", url, nil)

		log.DefaultLogger.Debug("Request URL", "url", url)

		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := d.httpClient.Do(httpReq)
		if err != nil {
			return nil, fmt.Errorf("failed to send request to Loki: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := ioutil.ReadAll(resp.Body)
			log.DefaultLogger.Error("Unexpected status code from Loki", "status", resp.StatusCode, "body", string(body))
			return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
		}

		body, err := ioutil.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}
		log.DefaultLogger.Debug("Raw Loki response", "response", string(body))

		var lokiResp LokiResponse
		if err := json.Unmarshal(body, &lokiResp); err != nil {
			return nil, fmt.Errorf("failed to unmarshal response: %w", err)
		}

		fileLogs := make(map[string][]string)
		for _, result := range lokiResp.Data.Result {
			fileName := result.Stream["filename"]
			for _, value := range result.Values {
				fileLogs[fileName] = append(fileLogs[fileName], value[1])
			}
		}

		for fileName, logs := range fileLogs {
			frame := data.NewFrame(fileName)
			frame.Fields = append(frame.Fields, data.NewField("log", nil, logs))
			response.Responses[query.RefID] = backend.DataResponse{
				Frames: []*data.Frame{frame},
			}
		}
	}

	return response, nil
}

func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	log.DefaultLogger.Debug("Received request for resource", "path", req.Path)

	switch {
	case req.Path == "query":
		return d.handleDownloadLogs(req, sender)
	case req.Path == "label" || strings.HasPrefix(req.Path, "label/"):
		return d.handleLabelRequest(req, sender)
	case strings.HasPrefix(req.Path, "series"):
		return d.handleSeriesRequest(req, sender)
	default:
		log.DefaultLogger.Error("Unhandled resource path", "path", req.Path)
		response := &backend.CallResourceResponse{
			Status: http.StatusNotFound,
			Body:   []byte("Endpoint not found"),
		}
		return sender.Send(response)
	}
}

// handleDownloadLogs now uses fetchAllLogs to download all logs
func (d *Datasource) handleDownloadLogs(req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	var requestData struct {
		Queries []struct {
			QueryText string `json:"queryText"`
			TimeRange struct {
				From int64 `json:"from"`
				To   int64 `json:"to"`
			} `json:"timeRange"`
		}
	}

	if err := json.Unmarshal(req.Body, &requestData); err != nil {
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "Invalid request body"}`),
		})
	}

	if len(requestData.Queries) == 0 {
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "No queries provided"}`),
		})
	}

	query := requestData.Queries[0]
	start := query.TimeRange.From * 1_000_000
	end := query.TimeRange.To * 1_000_000

	logsByFile, err := d.fetchLogsByFile(query.QueryText, start, end)
	if err != nil {
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusInternalServerError,
			Body:   []byte(fmt.Sprintf(`{"error": "Failed to fetch logs: %s"}`, err)),
		})
	}

	zipBuffer := new(bytes.Buffer)
	zipWriter := zip.NewWriter(zipBuffer)

	for fileName, logs := range logsByFile {
		file, err := zipWriter.Create(fileName + ".log")
		if err != nil {
			return sender.Send(&backend.CallResourceResponse{
				Status: http.StatusInternalServerError,
				Body:   []byte(fmt.Sprintf(`{"error": "Failed to create zip entry for %s: %s"}`, fileName, err)),
			})
		}
		_, err = file.Write([]byte(strings.Join(logs, "\n")))
		if err != nil {
			return sender.Send(&backend.CallResourceResponse{
				Status: http.StatusInternalServerError,
				Body:   []byte(fmt.Sprintf(`{"error": "Failed to write logs to zip for %s: %s"}`, fileName, err)),
			})
		}
	}

	if err := zipWriter.Close(); err != nil {
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusInternalServerError,
			Body:   []byte(fmt.Sprintf(`{"error": "Failed to close zip writer: %s"}`, err)),
		})
	}

	return sender.Send(&backend.CallResourceResponse{
		Status: http.StatusOK,
		Body:   zipBuffer.Bytes(),
	})
}

func (d *Datasource) fetchLogsByFile(queryText string, start, end int64) (map[string][]string, error) {
	logsByFile := make(map[string][]string)
	var nextStart int64 = start

	for {
		// Forming the request URL
		url := fmt.Sprintf(
			d.path+"/loki/api/v1/query_range?query=%s&start=%d&end=%d&limit=5000&direction=forward",
			url.QueryEscape(queryText), nextStart, end,
		)

		// Log the request
		log.DefaultLogger.Info("Sending request to Loki",
			"query", queryText,
			"start", nextStart,
			"end", end,
			"url", url,
		)

		// Execute the request
		resp, err := d.httpClient.Get(url)
		if err != nil {
			log.DefaultLogger.Error("Failed to fetch logs", "error", err)
			return nil, fmt.Errorf("failed to fetch logs: %w", err)
		}
		defer resp.Body.Close()

		// Check the response status
		if resp.StatusCode != http.StatusOK {
			body, _ := ioutil.ReadAll(resp.Body)
			log.DefaultLogger.Error("Unexpected status code",
				"status_code", resp.StatusCode,
				"response_body", string(body),
			)
			return nil, fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, body)
		}

		// Read the response body
		body, err := ioutil.ReadAll(resp.Body)
		if err != nil {
			log.DefaultLogger.Error("Failed to read response body", "error", err)
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}

		// Log the response body (for diagnostics, you can comment it out after debugging)
		log.DefaultLogger.Debug("Loki response body", "body", string(body))

		// Parse the JSON response
		var lokiResp LokiResponse
		if err := json.Unmarshal(body, &lokiResp); err != nil {
			log.DefaultLogger.Error("Failed to unmarshal response", "error", err)
			return nil, fmt.Errorf("failed to unmarshal response: %w", err)
		}

		hasNewLogs := false
		for _, result := range lokiResp.Data.Result {
			fileName := result.Stream["filename"]
			for _, value := range result.Values {
				logsByFile[fileName] = append(logsByFile[fileName], value[1])
				newStart, _ := strconv.ParseInt(value[0], 10, 64)

				if newStart >= nextStart {
					nextStart = newStart + 1
					hasNewLogs = true
				}
			}
		}

		// Log the number of lines in the response
		log.DefaultLogger.Info("Processed response",
			"result_count", len(lokiResp.Data.Result),
			"next_start", nextStart,
		)

		// Condition for loop termination
		if !hasNewLogs || len(lokiResp.Data.Result) == 0 {
			log.DefaultLogger.Info("No new logs or result empty, stopping", "hasNewLogs", hasNewLogs)
			break
		}
	}

	// Log the total number of rows processed
	log.DefaultLogger.Info("Fetch completed", "total_files", len(logsByFile))
	return logsByFile, nil
}

func (d *Datasource) handleLabelRequest(req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	log.DefaultLogger.Info("handleLabelRequest called with path: %s", req.Path)

	parts := strings.Split(strings.Trim(req.Path, "/"), "/")
	baseURL := strings.TrimSuffix(d.path, "/")

	// Parse the req.URL string as a URL to get the query parameters
	parsedURL, err := url.Parse(req.URL)
	if err != nil {
		log.DefaultLogger.Warn("Failed to parse req.URL", "error", err)
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "Invalid URL in request"}`),
		})
	}

	values := parsedURL.Query()

	startStr := values.Get("start")
	endStr := values.Get("end")

	timeParams := ""
	if startStr != "" && endStr != "" {
		timeParams = fmt.Sprintf("&start=%s&end=%s", startStr, endStr)
	}

	var urlStr string
	if len(parts) == 1 && parts[0] == "label" {
		urlStr = fmt.Sprintf("%s/loki/api/v1/labels?%s", baseURL, strings.TrimPrefix(timeParams, "&"))
	} else if len(parts) == 2 && parts[0] == "label" {
		labelName := parts[1]
		urlStr = fmt.Sprintf("%s/loki/api/v1/label/%s/values?%s", baseURL, url.QueryEscape(labelName), strings.TrimPrefix(timeParams, "&"))
	} else {
		return fmt.Errorf("unsupported resource path: %s", req.Path)
	}

	log.DefaultLogger.Debug("Request to Loki labels API", "url", urlStr)

	resp, err := d.httpClient.Get(urlStr)
	if err != nil {
		return fmt.Errorf("error making request to Loki: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("error reading response body: %w", err)
	}

	return sender.Send(&backend.CallResourceResponse{
		Status: resp.StatusCode,
		Body:   body,
	})
}

func (d *Datasource) handleSeriesRequest(req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	log.DefaultLogger.Debug("Handling series request", "path", req.Path)

	// Parse query parameters from URL
	parsedURL, err := url.Parse(req.URL)
	if err != nil {
		log.DefaultLogger.Error("Failed to parse request URL", "error", err)
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "Invalid request URL"}`),
		})
	}
	query := parsedURL.RawQuery

	// Generate URL for Loki
	seriesURL := fmt.Sprintf("%s/loki/api/v1/series?%s", strings.TrimSuffix(d.path, "/"), query)
	log.DefaultLogger.Debug("Series request URL", "url", seriesURL)

	// Perform a request to Loki
	resp, err := d.httpClient.Get(seriesURL)
	if err != nil {
		log.DefaultLogger.Error("Failed to fetch series from Loki", "error", err)
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusInternalServerError,
			Body:   []byte(`{"error": "Failed to fetch series from Loki"}`),
		})
	}
	defer resp.Body.Close()

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		log.DefaultLogger.Error("Failed to read series response body", "error", err)
		return sender.Send(&backend.CallResourceResponse{
			Status: http.StatusInternalServerError,
			Body:   []byte(`{"error": "Failed to read series response body"}`),
		})
	}

	if resp.StatusCode != http.StatusOK {
		log.DefaultLogger.Error("Unexpected status code from Loki", "status", resp.StatusCode, "body", string(body))
		return sender.Send(&backend.CallResourceResponse{
			Status: resp.StatusCode,
			Body:   body,
		})
	}

	log.DefaultLogger.Debug("Successfully fetched series", "body", string(body))

	return sender.Send(&backend.CallResourceResponse{
		Status: http.StatusOK,
		Body:   body,
	})
}

func (d *Datasource) CheckHealth(ctx context.Context, req *backend.CheckHealthRequest) (*backend.CheckHealthResult, error) {
	if d.path == "" {
		return &backend.CheckHealthResult{
			Status:  backend.HealthStatusError,
			Message: "Loki URL is not configured",
		}, nil
	}

	return &backend.CheckHealthResult{
		Status:  backend.HealthStatusOk,
		Message: "Data source is working",
	}, nil
}
