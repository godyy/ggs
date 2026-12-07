package server

import (
	"github.com/godyy/ggs/app/game/internal/app"
	"github.com/godyy/ggs/app/game/internal/handler"
	"github.com/godyy/ggs/app/game/internal/systems"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/actors"
	pbs2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/s2s"
)

func handleGetServerName(ctx *actor.Context, req *pbs2s.GetServerNameReq) (*pbs2s.GetServerNameResp, error) {
	server := actor.CtxActor[*actors.Server](ctx)
	return &pbs2s.GetServerNameResp{
		ServerName: systems.Server.GetServerName(server),
	}, nil
}

// handleReloadGDConf 从指定版本热加载 gdconf 配置.
// version 为空时重载当前版本; 回滚即指定旧版本.
func handleReloadGDConf(ctx *actor.Context, req *pbs2s.ReloadGDConfReq) (*pbs2s.ReloadGDConfResp, error) {
	resp := &pbs2s.ReloadGDConfResp{Success: true}

	if !req.All && len(req.Tables) == 0 {
		resp.Success = false
		resp.Err = "no tables"
		return resp, nil
	}

	var tables []string
	if !req.All {
		tables = req.Tables
	}
	version, err := app.LoadGDConf(req.Version, tables...)
	if err != nil {
		resp.Success = false
		resp.Err = err.Error()
		handler.Logger().Errorf("reload gdconf, %v", err)
		return resp, nil
	}

	resp.Version = version
	handler.Logger().Infof("reload gdconf version %s, tables %v", version, tables)
	return resp, nil
}

func handlePlayerOnline(ctx *actor.Context, req *pbs2s.PlayerOnlineNtf) bool {
	systems.Player.AddOnlinePlayer(ctx.FromActorUID().ID)
	return true
}

func handlePlayerOffline(ctx *actor.Context, req *pbs2s.PlayerOfflineNtf) bool {
	systems.Player.DelOnlinePlayer(ctx.FromActorUID().ID)
	return true
}
