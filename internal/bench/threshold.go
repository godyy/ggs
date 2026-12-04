package bench

import (
	"encoding/json"
	"fmt"
	"os"

	pkgerrors "github.com/pkg/errors"
)

// Thresholds 压测门禁阈值. 各项 <=0 表示不校验该项.
type Thresholds struct {
	// 绝对门禁.
	MaxP99LatencyMs float64 `json:"maxP99LatencyMs"` // P99延迟上限(毫秒)
	MaxFailRate     float64 `json:"maxFailRate"`     // 失败率上限
	MinQPS          float64 `json:"minQPS"`          // QPS下限

	// 相对基线门禁(需要基线报告).
	MaxP99RegressionRatio float64 `json:"maxP99RegressionRatio"` // P99相对基线最大涨幅
	MaxQPSDropRatio       float64 `json:"maxQPSDropRatio"`       // QPS相对基线最大跌幅
}

// LoadThresholds 从文件读取阈值配置.
func LoadThresholds(path string) (*Thresholds, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, pkgerrors.WithMessagef(err, "read thresholds file %s", path)
	}
	var t Thresholds
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, pkgerrors.WithMessagef(err, "unmarshal thresholds file %s", path)
	}
	return &t, nil
}

// Violation 一条门禁违规.
type Violation struct {
	Metric string // 指标名
	Want   string // 期望
	Got    string // 实际
}

// Check 校验当前报告是否满足门禁, base 为基线报告(可为 nil).
// 返回所有违规项, 为空表示通过.
func (t *Thresholds) Check(cur, base *Report) []Violation {
	var vs []Violation
	s := cur.Summary

	// 绝对门禁.
	if t.MaxP99LatencyMs > 0 && s.P99Ms > t.MaxP99LatencyMs {
		vs = append(vs, Violation{
			Metric: "p99LatencyMs",
			Want:   fmt.Sprintf("<= %s", formatFloat(t.MaxP99LatencyMs, 2)),
			Got:    formatFloat(s.P99Ms, 2),
		})
	}
	if t.MaxFailRate > 0 {
		if rate := s.FailRate(); rate > t.MaxFailRate {
			vs = append(vs, Violation{
				Metric: "failRate",
				Want:   fmt.Sprintf("<= %s", formatFloat(t.MaxFailRate, 4)),
				Got:    formatFloat(rate, 4),
			})
		}
	}
	if t.MinQPS > 0 && s.QPS < t.MinQPS {
		vs = append(vs, Violation{
			Metric: "qps",
			Want:   fmt.Sprintf(">= %s", formatFloat(t.MinQPS, 1)),
			Got:    formatFloat(s.QPS, 1),
		})
	}

	// 相对基线门禁.
	if base != nil {
		if t.MaxP99RegressionRatio > 0 && base.Summary.P99Ms > 0 {
			ratio := (s.P99Ms - base.Summary.P99Ms) / base.Summary.P99Ms
			if ratio > t.MaxP99RegressionRatio {
				vs = append(vs, Violation{
					Metric: "p99LatencyRegression",
					Want:   fmt.Sprintf("<= %s%%", formatFloat(t.MaxP99RegressionRatio*100, 1)),
					Got:    fmt.Sprintf("%s%%", formatFloat(ratio*100, 1)),
				})
			}
		}
		if t.MaxQPSDropRatio > 0 && base.Summary.QPS > 0 {
			ratio := (base.Summary.QPS - s.QPS) / base.Summary.QPS
			if ratio > t.MaxQPSDropRatio {
				vs = append(vs, Violation{
					Metric: "qpsDrop",
					Want:   fmt.Sprintf("<= %s%%", formatFloat(t.MaxQPSDropRatio*100, 1)),
					Got:    fmt.Sprintf("%s%%", formatFloat(ratio*100, 1)),
				})
			}
		}
	}

	return vs
}
