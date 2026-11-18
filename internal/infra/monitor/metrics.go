package monitor

import (
	"net/http"

	"github.com/godyy/ggskit/infra/monitor/prometheus"
	prom "github.com/prometheus/client_golang/prometheus"
)

// RegisterMetricsHttp 注册 Prometheus 指标路由, 默认路径为 /metrics.
func RegisterMetricsHttp(mux *http.ServeMux, gatherer prom.Gatherer, basePath string) {
	router := NewHttpRouter(mux, basePath)
	prometheus.RegisterHandler(router, gatherer, "")
}
