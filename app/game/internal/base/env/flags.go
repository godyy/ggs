package env

import (
	"fmt"

	"github.com/godyy/ggskit/base/env"
)

func (e *Env) applyFlags() {
	sid, ok := env.GetFlagValue[int64]("server-id")
	if ok && sid > 0 {
		e.serverId = sid
		e.db = fmt.Sprintf("game_%d", sid)
	}

	roleValue, ok := env.GetFlagValue[string]("role")
	if !ok {
		panic("env: env-role is required")
	}
	role, err := parseRole(roleValue)
	if err != nil {
		panic(err)
	}
	e.role = role

	// 固定 game 节点与 worker 均归属于同一物理服, 必须携带区服ID以推导数据库与 worker 分组。
	if e.serverId <= 0 {
		panic("env: env-server-id is required and must > 0")
	}

	gdconfVer, ok := env.GetFlagValue[string]("gdconf-version")
	if ok && gdconfVer != "" {
		e.gdconfVer = gdconfVer
	}

	workerID, _ := env.GetFlagValue[string]("worker-id")
	if e.IsWorker() {
		if workerID == "" {
			panic("env: env-worker-id is required for worker")
		}
		e.workerID = workerID
		workerState, _ := env.GetFlagValue[string]("state")
		state, err := parseWorkerState(workerState)
		if err != nil {
			panic(err)
		}
		e.workerState = state
	} else if workerID != "" {
		panic("env: env-worker-id is only allowed for worker")
	}
}

func init() {
	env.AddFlag("server-id", int64(0), "server id")
	env.AddFlag("gdconf-version", "dev", "gdconf config version")
	env.AddFlag("role", "", "game role: fixed or worker")
	env.AddFlag("worker-id", "", "worker id")
	env.AddFlag("state", "standby", "worker state: standby or serving")
}
