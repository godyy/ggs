package env

import (
	"fmt"

	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggskit/base/env"
)

func (e *Env) applyFlags() {
	sid, ok := env.GetFlagValue[int64]("server-id")
	if !ok || sid <= 0 {
		panic("env: env-server-id is required and must > 0")
	}
	// 世界服务为全局单例, 节点名与 WorldChatMgr Actor ID 均由固定逻辑服ID推导,
	// 与 game 侧寻址(WorldChatMgr 固定节点)必须一致, 否则路由失败.
	if sid != consts.WorldServerID {
		panic(fmt.Sprintf("env: world server id must be %d, got %d", consts.WorldServerID, sid))
	}
	e.serverId = sid

	if ver, ok := env.GetFlagValue[string]("gdconf-version"); ok && ver != "" {
		e.gdconfVer = ver
	}
}

func init() {
	env.AddFlag("server-id", consts.WorldServerID, "world server id (must equal consts.WorldServerID)")
	env.AddFlag("gdconf-version", "dev", "gdconf config version")
}
