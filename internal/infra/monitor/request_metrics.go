package monitor

import (
	"time"

	pkgerrors "github.com/pkg/errors"
	prom "github.com/prometheus/client_golang/prometheus"
)

// MetricsNamespace 本项目 Prometheus 指标的统一命名空间, Actor 相关指标共用.
const MetricsNamespace = "ggs"

// requestDurationBuckets 请求处理耗时(秒)的分桶.
var requestDurationBuckets = []float64{0.0001, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

// RequestMetrics 采集 Actor 请求的请求量与处理耗时.
// 按请求类别(req/rpc)与消息类型名细分, 便于分类过滤与按消息类型统计.
type RequestMetrics struct {
	requestTotal    *prom.CounterVec
	requestDuration *prom.HistogramVec
}

// NewRequestMetrics 创建请求指标采集器并注册到 registry.
func NewRequestMetrics(registry prom.Registerer) (*RequestMetrics, error) {
	m := &RequestMetrics{
		requestTotal: prom.NewCounterVec(prom.CounterOpts{
			Namespace: MetricsNamespace,
			Name:      "actor_request_total",
			Help:      "Actor 请求累计次数, 按请求类别与消息类型细分.",
		}, []string{"category", "message"}),
		requestDuration: prom.NewHistogramVec(prom.HistogramOpts{
			Namespace: MetricsNamespace,
			Name:      "actor_request_duration_seconds",
			Help:      "Actor 请求处理耗时(秒), 按请求类别与消息类型细分.",
			Buckets:   requestDurationBuckets,
		}, []string{"category", "message"}),
	}

	collectors := []prom.Collector{m.requestTotal, m.requestDuration}
	for _, collector := range collectors {
		if err := registry.Register(collector); err != nil {
			return nil, pkgerrors.WithMessage(err, "register request metrics")
		}
	}

	return m, nil
}

// Observe 记录一次请求; category 为请求类别(req/rpc), message 为消息类型名.
func (m *RequestMetrics) Observe(category, message string, duration time.Duration) {
	m.requestTotal.WithLabelValues(category, message).Inc()
	m.requestDuration.WithLabelValues(category, message).Observe(duration.Seconds())
}
