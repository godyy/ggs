package actors

import (
	"fmt"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/infra/actor"
)

var (
	defineList []gactor.ActorDefine
	defineMap  = map[actor.Category]gactor.ActorDefine{}
)

// registerDefine 注册Actor定义.
func registerDefine(define gactor.ActorDefine) {
	if actor.Category(define.Category()).String() == "" {
		panic(fmt.Sprintf("category %d not exists", define.Category()))
	}

	if _, ok := defineMap[actor.Category(define.Category())]; ok {
		panic(fmt.Sprintf("category %d already registered: %v", define.Category(), define))
	}

	defineList = append(defineList, define)
	defineMap[actor.Category(define.Category())] = define
}

// GetDefineList 获取Actor定义列表.
func GetDefineList() []gactor.ActorDefine {
	return defineList
}

// mailboxParams 单个 Actor 类别的信箱参数.
type mailboxParams struct {
	// PriMessageBoxSize 优先信箱容量.
	PriMessageBoxSize int
	// MessageBoxSize 普通信箱容量.
	MessageBoxSize int
	// MailboxWaterLevel 普通信箱积压触发水位线比例(占容量), 位于 (0,1]; 0 用 gactor 默认值.
	MailboxWaterLevel float64
	// MailboxResetWaterLevel 普通信箱积压复位水位线比例(占容量), 必须小于触发线; 0 用 gactor 默认值.
	MailboxResetWaterLevel float64
}

// mailboxParamsByCategory 集中维护各 Actor 类别的信箱参数, 便于统一调参与运维.
// 注意: player 容量较小(10), 触发线过高会漏报、过低会放大噪声, 调整需结合压测.
var mailboxParamsByCategory = map[actor.Category]mailboxParams{
	actor.CategoryPlayer: {
		PriMessageBoxSize:      10,
		MessageBoxSize:         10,
		MailboxWaterLevel:      0.5,
		MailboxResetWaterLevel: 0.25,
	},
	actor.CategoryServer: {
		PriMessageBoxSize:      1000,
		MessageBoxSize:         1000,
		MailboxWaterLevel:      0.5,
		MailboxResetWaterLevel: 0.25,
	},
	actor.CategoryChatMgr: {
		PriMessageBoxSize:      5000,
		MessageBoxSize:         5000,
		MailboxWaterLevel:      0.5,
		MailboxResetWaterLevel: 0.25,
	},
	// 世界聊天管理为全局单例, 汇聚全部参与服的注册/注销与消息, 信箱容量与 ChatMgr 对齐.
	actor.CategoryWorldChatMgr: {
		PriMessageBoxSize:      5000,
		MessageBoxSize:         5000,
		MailboxWaterLevel:      0.5,
		MailboxResetWaterLevel: 0.25,
	},
}

// getMailboxParams 获取指定类别的信箱参数; 未配置视为接线错误, 启动期直接 panic.
func getMailboxParams(category actor.Category) mailboxParams {
	params, ok := mailboxParamsByCategory[category]
	if !ok {
		panic(fmt.Sprintf("mailbox params not configured for category %s", category))
	}
	return params
}
