// Package bench 定义压测报告的通用结构.
// 由 client 机器人生成报告, 由 tools/benchcheck 读取并与基线/阈值比对.
package bench

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"

	pkgerrors "github.com/pkg/errors"
)

// Meta 压测元信息.
type Meta struct {
	StartedAt  time.Time `json:"startedAt"`            // 压测开始时间
	FinishedAt time.Time `json:"finishedAt"`           // 压测结束时间
	ServerID   int64     `json:"serverId"`             // 目标区服ID
	Robots     int       `json:"robots"`               // 机器人数量
	Interval   string    `json:"interval"`             // 单机器人发请求间隔
	Duration   string    `json:"duration"`             // 压测时长
	Message    string    `json:"message"`              // 压测请求消息名
	Stages     []string  `json:"stages,omitempty"`     // 阶梯计划
	GlobalRate float64   `json:"globalRate,omitempty"` // 全局目标速率(QPS), 0 表示未启用
}

// Summary 压测汇总指标.
type Summary struct {
	Total       int64   `json:"total"`       // 总请求数
	Success     int64   `json:"success"`     // 成功数
	Fail        int64   `json:"fail"`        // 失败数
	Timeout     int64   `json:"timeout"`     // 超时数
	SuccessRate float64 `json:"successRate"` // 成功率
	QPS         float64 `json:"qps"`         // 平均QPS(基于成功数)
	ElapsedMs   float64 `json:"elapsedMs"`   // 压测耗时(毫秒)

	MinMs float64 `json:"minLatencyMs"` // 最小延迟(毫秒)
	AvgMs float64 `json:"avgLatencyMs"` // 平均延迟(毫秒)
	P50Ms float64 `json:"p50LatencyMs"` // P50延迟(毫秒)
	P95Ms float64 `json:"p95LatencyMs"` // P95延迟(毫秒)
	P99Ms float64 `json:"p99LatencyMs"` // P99延迟(毫秒)
	MaxMs float64 `json:"maxLatencyMs"` // 最大延迟(毫秒)
}

// SeriesRow 时序采样行, 用于观察各阶段/时间段的变化.
type SeriesRow struct {
	Label       string  `json:"label"`        // 采样标签(stage-N / 空表示周期采样)
	ElapsedMs   float64 `json:"elapsedMs"`    // 相对开始时间(毫秒)
	Concurrency int32   `json:"concurrency"`  // 当时的并发机器人数量
	Total       int64   `json:"total"`        // 累计总请求数
	Success     int64   `json:"success"`      // 累计成功数
	Fail        int64   `json:"fail"`         // 累计失败数
	Timeout     int64   `json:"timeout"`      // 累计超时数
	QPS         float64 `json:"qps"`          // 平均QPS
	P50Ms       float64 `json:"p50LatencyMs"` // P50延迟(毫秒)
	P95Ms       float64 `json:"p95LatencyMs"` // P95延迟(毫秒)
	P99Ms       float64 `json:"p99LatencyMs"` // P99延迟(毫秒)
}

// Report 压测报告.
type Report struct {
	Meta    Meta        `json:"meta"`
	Summary Summary     `json:"summary"`
	Series  []SeriesRow `json:"series,omitempty"`
}

// SaveJSON 将报告以 JSON 格式写入文件.
func SaveJSON(path string, r *Report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return pkgerrors.WithMessage(err, "marshal report")
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return pkgerrors.WithMessagef(err, "write report file %s", path)
	}
	return nil
}

// LoadJSON 从文件读取 JSON 报告.
func LoadJSON(path string) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "read report file %s", path)
	}
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, pkgerrors.WithMessagef(err, "unmarshal report file %s", path)
	}
	return &r, nil
}

// WriteCSV 将报告的时序数据写入 CSV 文件.
func WriteCSV(path string, rows []SeriesRow) error {
	f, err := os.Create(path)
	if err != nil {
		return pkgerrors.WithMessagef(err, "create csv file %s", path)
	}
	defer f.Close()

	w := csv.NewWriter(f)
	defer w.Flush()

	header := []string{
		"label", "elapsedMs", "concurrency", "total", "success", "fail", "timeout",
		"qps", "p50LatencyMs", "p95LatencyMs", "p99LatencyMs",
	}
	if err := w.Write(header); err != nil {
		return pkgerrors.WithMessage(err, "write csv header")
	}

	for _, row := range rows {
		rec := []string{
			row.Label,
			formatFloat(row.ElapsedMs, 0),
			strconv.Itoa(int(row.Concurrency)),
			strconv.FormatInt(row.Total, 10),
			strconv.FormatInt(row.Success, 10),
			strconv.FormatInt(row.Fail, 10),
			strconv.FormatInt(row.Timeout, 10),
			formatFloat(row.QPS, 1),
			formatFloat(row.P50Ms, 2),
			formatFloat(row.P95Ms, 2),
			formatFloat(row.P99Ms, 2),
		}
		if err := w.Write(rec); err != nil {
			return pkgerrors.WithMessage(err, "write csv row")
		}
	}
	return nil
}

// formatFloat 按指定小数位格式化浮点数.
func formatFloat(v float64, precision int) string {
	return strconv.FormatFloat(v, 'f', precision, 64)
}

// FailRate 返回失败率(失败+超时)/总数, 无请求时返回 0.
func (s Summary) FailRate() float64 {
	if s.Total <= 0 {
		return 0
	}
	return float64(s.Fail+s.Timeout) / float64(s.Total)
}

// String 便于日志展示的简要描述.
func (s Summary) String() string {
	return fmt.Sprintf("total=%d success=%d fail=%d timeout=%d qps=%.1f p50=%.2fms p95=%.2fms p99=%.2fms",
		s.Total, s.Success, s.Fail, s.Timeout, s.QPS, s.P50Ms, s.P95Ms, s.P99Ms)
}
