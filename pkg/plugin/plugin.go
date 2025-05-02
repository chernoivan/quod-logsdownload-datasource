package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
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
	// Создаем объект response типа QueryDataResponse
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

		// Далее разбиваем строку queryText на части
		parsedQuery := make(map[string]string)
		queryParts := strings.Split(queryText[1:len(queryText)-1], ",")
		for _, part := range queryParts {
			kv := strings.SplitN(part, "=", 2)
			if len(kv) == 2 {
				key := strings.TrimSpace(kv[0])
				value := strings.Trim(kv[1], "\"")
				parsedQuery[key] = value
			} else {
				log.DefaultLogger.Warn("Invalid query part", "part", part)
			}
		}

		queryConditions := []string{}
		for key, value := range parsedQuery {
			queryConditions = append(queryConditions, fmt.Sprintf("%s=\"%s\"", key, value))
		}
		queryString := fmt.Sprintf("{%s}", strings.Join(queryConditions, ","))
		log.DefaultLogger.Debug("Generated LogQL query string", "queryString", queryString)

		timeRange := query.TimeRange
		startTime := timeRange.From.UnixNano()
		endTime := timeRange.To.UnixNano()

		if !strings.HasPrefix(d.path, "http://") && !strings.HasPrefix(d.path, "https://") {
			d.path = "http://" + d.path
		}

		lokiPath := "http://192.168.3.5:3100" // Update this with your Loki path

		url := fmt.Sprintf("%s/loki/api/v1/query_range?query=%s&start=%d&end=%d", lokiPath, queryString, startTime, endTime)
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

		frame := data.NewFrame("logs")
		logs := []string{}
		filenames := []string{}

		for _, result := range lokiResp.Data.Result {
			for _, value := range result.Values {
				fileName := result.Stream["filename"]
				logs = append(logs, fileName+": "+value[1])
				filenames = append(filenames, fileName)
			}
		}

		frame.Fields = append(frame.Fields,
			data.NewField("filename", nil, filenames),
			data.NewField("log", nil, logs),
		)

		response.Responses[query.RefID] = backend.DataResponse{
			Frames: []*data.Frame{frame},
		}
	}

	return response, nil
}

// fetchAllLogs загружает все логи без лимита
func (d *Datasource) fetchAllLogs(queryText string, start, end int64) ([]string, error) {
	var allLogs []string
	var nextStart int64 = start

	for {
		url := fmt.Sprintf(
			"http://192.168.3.5:3100/loki/api/v1/query_range?query=%s&start=%d&end=%d&limit=5000",
			queryText, nextStart, end,
		)
		resp, err := d.httpClient.Get(url)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch logs: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := ioutil.ReadAll(resp.Body)
			return nil, fmt.Errorf("unexpected status code: %d, body: %s", resp.StatusCode, body)
		}

		body, err := ioutil.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to read response body: %w", err)
		}

		var lokiResp LokiResponse
		if err := json.Unmarshal(body, &lokiResp); err != nil {
			return nil, fmt.Errorf("failed to unmarshal response: %w", err)
		}

		// Добавляем строки логов в общий массив
		hasNewLogs := false
		for _, result := range lokiResp.Data.Result {
			for _, value := range result.Values {
				allLogs = append(allLogs, value[1])
				newStart, _ := strconv.ParseInt(value[0], 10, 64)

				// Убедитесь, что nextStart обновляется
				if newStart > nextStart {
					nextStart = newStart
					hasNewLogs = true
				}
			}
		}

		// Если данных больше нет или нет новых логов, выходим из цикла
		if !hasNewLogs || len(lokiResp.Data.Result) == 0 {
			break
		}
	}

	return allLogs, nil
}

func (d *Datasource) CallResource(ctx context.Context, req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	log.DefaultLogger.Debug("Received request for resource", "path", req.Path)

	if req.Path == "query" {
		return d.handleDownloadLogs(req, sender)
	}

	log.DefaultLogger.Error("Unhandled resource path", "path", req.Path)
	response := &backend.CallResourceResponse{
		Status: http.StatusNotFound,
		Body:   []byte("Endpoint not found"),
	}
	return sender.Send(response)
}

// handleDownloadLogs теперь использует fetchAllLogs для скачивания всех логов
func (d *Datasource) handleDownloadLogs(req *backend.CallResourceRequest, sender backend.CallResourceResponseSender) error {
	var requestData struct {
		Queries []struct {
			RefID     string `json:"refId"`
			QueryText string `json:"queryText"`
			TimeRange struct {
				From int64 `json:"from"`
				To   int64 `json:"to"`
			} `json:"timeRange"`
		} `json:"queries"`
	}

	log.DefaultLogger.Debug("Received body", "body", string(req.Body))

	// Разбираем тело запроса
	if err := json.Unmarshal(req.Body, &requestData); err != nil {
		log.DefaultLogger.Error("Failed to parse request body", "error", err)
		response := &backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "Invalid request body"}`),
		}
		return sender.Send(response)
	}

	if len(requestData.Queries) == 0 || requestData.Queries[0].QueryText == "" {
		log.DefaultLogger.Error("QueryText is empty")
		response := &backend.CallResourceResponse{
			Status: http.StatusBadRequest,
			Body:   []byte(`{"error": "queryText cannot be empty"}`),
		}
		return sender.Send(response)
	}

	queryText := requestData.Queries[0].QueryText
	start := requestData.Queries[0].TimeRange.From * 1000000
	end := requestData.Queries[0].TimeRange.To * 1000000

	logs, err := d.fetchAllLogs(queryText, start, end)
	if err != nil {
		log.DefaultLogger.Error("Failed to fetch logs", "error", err)
		response := &backend.CallResourceResponse{
			Status: http.StatusInternalServerError,
			Body:   []byte(fmt.Sprintf(`{"error": "Failed to fetch logs: %s"}`, err)),
		}
		return sender.Send(response)
	}

	logContent := strings.Join(logs, "\n")
	response := &backend.CallResourceResponse{
		Status: http.StatusOK,
		Body:   []byte(fmt.Sprintf(`{"logs": %q}`, logContent)),
	}
	return sender.Send(response)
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
