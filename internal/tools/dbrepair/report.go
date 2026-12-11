package main

import (
	"encoding/json"
	"os"
)

// Report 修复报告, 输出到 stdout(JSON), 便于管道处理.
type Report struct {
	Mode       string   `json:"mode"`
	DB         string   `json:"db"`
	Coll       string   `json:"coll"`
	Total      int      `json:"total"`       // 扫描文档总数
	Fixed      int      `json:"fixed"`       // 需要迁移的文档数(fixVersion 返回 true)
	Unchanged  int      `json:"unchanged"`   // 已是最新版本, 无需迁移
	AboveCur   int      `json:"above_cur"`   // 版本高于 Cur(代码回滚场景), 不处理
	NotInit    int      `json:"not_init"`    // 未初始化数据(player Version==0), 跳过
	Written    int      `json:"written"`     // 成功写回数(fix 模式 -apply)
	Skipped    int      `json:"skipped"`     // 冲突跳过数(条件更新匹配数为 0)
	VerifyPass int      `json:"verify_pass"` // verify 模式通过数
	VerifyFail int      `json:"verify_fail"` // verify 模式失败数
	DryRun     bool     `json:"dry_run"`     // fix 模式是否 dry-run(未带 -apply)
	Items      []Item   `json:"items,omitempty"`
	Errors     []string `json:"errors,omitempty"`
}

// Item 单条文档处理明细.
type Item struct {
	ID         int64  `json:"id"`
	OldVersion int32  `json:"old_version"`
	NewVersion int32  `json:"new_version"`
	Fixed      bool   `json:"fixed"`
	Status     string `json:"status"` // fixed / unchanged / above_cur / not_init / written / skipped
}

// newReport 构造报告.
func newReport(mode, db, coll string, dryRun bool) *Report {
	return &Report{
		Mode:   mode,
		DB:     db,
		Coll:   coll,
		DryRun: dryRun,
	}
}

// addError 记录错误, 不中断整体流程.
func (r *Report) addError(err string) {
	r.Errors = append(r.Errors, err)
}

// addItem 记录明细, 仅在明细数量较少时保留(避免报告过大).
func (r *Report) addItem(item Item) {
	// 最多保留 1000 条明细, 避免报告过大
	if len(r.Items) < 1000 {
		r.Items = append(r.Items, item)
	}
}

// output 输出 JSON 报告到 stdout.
func (r *Report) output() error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
