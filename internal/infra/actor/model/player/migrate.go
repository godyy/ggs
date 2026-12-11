package player

import "github.com/godyy/ggs/internal/infra/actor/model"

// 玩家数据结构版本号, 每次结构变更加一档.
// 初始版本对齐 consts.VersionInit=1.
const (
	PlayerVersionInit = 1 // 初始版本号
	// PlayerVersionXxx = 2 // 示例: 某次结构变更, 新增时取消注释并实现 fixPlayerXxx

	PlayerVersionCur = PlayerVersionInit // 当前最新版本号
)

// playerFixPlan 玩家数据版本迁移计划.
// 新增版本时, 在 Fixes 中追加对应 fix 函数.
var playerFixPlan = model.FixPlan[*Model]{
	Cur:   PlayerVersionCur,
	Fixes: map[int32]func(*Model) bool{},
}

// FixVersion 执行玩家数据版本迁移, 返回是否发生变更(用于决定是否写回).
func (p *Model) FixVersion() bool {
	return model.ApplyFixes(&p.Versioned, p, playerFixPlan)
}

// 以下为各版本的具体修复函数, 新增版本时在此追加.
// 每个 fix 函数要求: 幂等、空跑返回 false、不依赖外部 IO.
//
// func fixPlayerXxx(p *Model) bool {
// 	// 迁移逻辑
// 	return true // 返回 true 表示发生了变更
// }
