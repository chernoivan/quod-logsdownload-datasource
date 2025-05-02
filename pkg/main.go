//go:build arm64
// +build arm64

package main

import (
	"os"

	"github.com/grafana/grafana-plugin-sdk-go/backend/datasource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/quod/logs-download/pkg/plugin"
)

func main() {
	// Запуск плагина Data Source
	if err := datasource.Manage("quod-logsdownload-datasource", plugin.NewDatasource, datasource.ManageOpts{}); err != nil {
		log.DefaultLogger.Error(err.Error())
		os.Exit(1)
	}
}
