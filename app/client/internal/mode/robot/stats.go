package robot

import (
	"sort"
	"sync"
	"time"

	"github.com/godyy/ggs/app/client/internal/mode/internal/session"
	pkgerrors "github.com/pkg/errors"
)

// maxLatencySamples 延迟采样上限, 超出后仅累计计数.
const maxLatencySamples = 1 << 20

// snapshot 统计快照.
type snapshot struct {
	total       int64         // 总请求数
	success     int64         // 成功数
	fail        int64         // 失败数
	timeout     int64         // 超时数
	successRate float64       // 成功率
	qps         float64       // 平均QPS(基于成功数)
	elapsed     time.Duration // 距开始时间
	min         time.Duration // 成功请求最小延迟
	avg         time.Duration // 成功请求平均延迟
	p50         time.Duration // 成功请求延迟中位数
	p95         time.Duration // 成功请求延迟P95
	p99         time.Duration // 成功请求延迟P99
	max         time.Duration // 成功请求最大延迟
}

// stats 汇总所有机器人的请求结果与延迟, 实现 session.Observer.
type stats struct {
	mtx       sync.Mutex
	startAt   time.Time
	total     int64
	success   int64
	fail      int64
	timeout   int64
	sum       time.Duration   // 成功请求延迟总和, 用于计算均值
	min       time.Duration   // 成功请求最小延迟
	max       time.Duration   // 成功请求最大延迟
	latencies []time.Duration // 成功请求的延迟采样
}

func newStats() *stats {
	return &stats{startAt: time.Now()}
}

// OnReqResult 实现 session.Observer.
func (s *stats) OnReqResult(rtt time.Duration, err error) {
	s.mtx.Lock()
	defer s.mtx.Unlock()

	s.total++
	switch {
	case err == nil:
		s.success++
		s.sum += rtt
		// 维护最小/最大延迟.
		if s.success == 1 || rtt < s.min {
			s.min = rtt
		}
		if rtt > s.max {
			s.max = rtt
		}
		if len(s.latencies) < maxLatencySamples {
			s.latencies = append(s.latencies, rtt)
		}
	case pkgerrors.Is(err, session.ErrTimeout):
		s.timeout++
	default:
		s.fail++
	}
}

// snapshot 生成当前统计快照, 含延迟分位数.
func (s *stats) snapshot() snapshot {
	s.mtx.Lock()
	defer s.mtx.Unlock()

	snap := snapshot{
		total:   s.total,
		success: s.success,
		fail:    s.fail,
		timeout: s.timeout,
		min:     s.min,
		max:     s.max,
	}
	if s.total > 0 {
		snap.successRate = float64(s.success) / float64(s.total)
	}
	if s.success > 0 {
		snap.avg = s.sum / time.Duration(s.success)
	}
	snap.elapsed = time.Since(s.startAt)
	if elapsed := snap.elapsed.Seconds(); elapsed > 0 {
		snap.qps = float64(s.success) / elapsed
	}
	if len(s.latencies) > 0 {
		sorted := make([]time.Duration, len(s.latencies))
		copy(sorted, s.latencies)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		snap.p50 = percentile(sorted, 0.50)
		snap.p95 = percentile(sorted, 0.95)
		snap.p99 = percentile(sorted, 0.99)
	}
	return snap
}

// percentile 返回已排序样本的指定分位数.
func percentile(sorted []time.Duration, q float64) time.Duration {
	idx := int(float64(len(sorted)-1) * q)
	return sorted[idx]
}
