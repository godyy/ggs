package mongobd

import (
	"github.com/godyy/ggs/internal/infra/monitor"
	pkgerrors "github.com/pkg/errors"
	prom "github.com/prometheus/client_golang/prometheus"
)

// MetricsConfig mongobd 指标采集配置.
type MetricsConfig struct {
	// Registry 指标注册表; 必填, 与 Actor 指标共用同一注册表暴露 /metrics.
	Registry *prom.Registry
}

// registerMetrics 向注册表注册 mongobd 后台队列深度指标.
// 队列深度通过 GaugeFunc 在每次抓取时读取 channel 长度, 无需后台采样协程.
func registerMetrics(registry *prom.Registry, bd *BD) error {
	var (
		// worker 待执行队列: 积压说明 Mongo 执行慢.
		queueLength = prom.NewGaugeFunc(prom.GaugeOpts{
			Namespace: monitor.MetricsNamespace,
			Name:      "mongobd_queue_length",
			Help:      "待执行的 mongobd 操作符总数(所有 worker 队列之和).",
		}, func() float64 {
			return float64(bd.core.QueueStats().Total)
		})
		queueCapacity = prom.NewGaugeFunc(prom.GaugeOpts{
			Namespace: monitor.MetricsNamespace,
			Name:      "mongobd_queue_capacity",
			Help:      "mongobd 待执行操作符队列总容量.",
		}, func() float64 {
			return float64(bd.core.QueueStats().Capacity)
		})
		// 回调队列: 积压说明回调消费慢.
		callbackLength = prom.NewGaugeFunc(prom.GaugeOpts{
			Namespace: monitor.MetricsNamespace,
			Name:      "mongobd_callback_queue_length",
			Help:      "已执行完、等待回调消费的 mongobd 操作符数.",
		}, func() float64 {
			return float64(len(bd.done))
		})
		callbackCapacity = prom.NewGaugeFunc(prom.GaugeOpts{
			Namespace: monitor.MetricsNamespace,
			Name:      "mongobd_callback_queue_capacity",
			Help:      "mongobd 回调队列容量.",
		}, func() float64 {
			return float64(cap(bd.done))
		})
	)

	collectors := []prom.Collector{queueLength, queueCapacity, callbackLength, callbackCapacity}
	for _, collector := range collectors {
		if err := registry.Register(collector); err != nil {
			return pkgerrors.WithMessage(err, "register mongobd metrics")
		}
	}
	return nil
}
