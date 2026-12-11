package model

// Versioned 嵌入到需要版本迁移的模型中, 自带版本字段与 bson tag.
// 模型只需 inline 嵌入, 无需再单独声明 Version 字段.
type Versioned struct {
	Version int32 `bson:"version"`
}

// FixPlan 版本迁移计划, 每个模块持有一个包级实例.
// T 为模型指针类型, 便于 fix 函数直接操作模型.
type FixPlan[T any] struct {
	Cur   int32                  // 当前最新版本号
	Fixes map[int32]func(T) bool // key = 目标版本号(执行后 Version 变为 key)
}

// ApplyFixes 通用版本迁移循环.
// 从当前版本逐档递增到 Cur, 每档调用对应 fix;
// 返回是否发生任何变更(供调用方决定是否写回).
//
// 边界行为:
//   - Version == Cur: 循环不进, 返回 false(无需写回).
//   - 跨多版本: 逐档递增, 每档 fix 按序执行.
//   - Version > Cur(代码回滚场景): 循环不进, 不修改不覆盖, 由调用方告警.
//   - 某版本号无对应 fix: 跳过, 版本号照样递增(结构性占位版本).
func ApplyFixes[T any](v *Versioned, target T, plan FixPlan[T]) bool {
	fixed := false
	for v.Version < plan.Cur {
		v.Version++
		if f, ok := plan.Fixes[v.Version]; ok && f != nil {
			if f(target) {
				fixed = true
			}
		}
	}
	return fixed
}
