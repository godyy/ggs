package worldchat

import (
	"github.com/godyy/ggs/app/world/internal/handler"
	"github.com/godyy/ggs/app/world/internal/systems"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/actors"
	actorhandler "github.com/godyy/ggs/internal/infra/actor/handler"
	pbs2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/s2s"
)

func init() {
	handler.RegisterS2S((*pbs2s.WorldChatRegisterReq)(nil), actorhandler.WrapRPCNoRespFunc(handleWorldChatRegister))
	handler.RegisterS2S((*pbs2s.WorldChatUnregisterNtf)(nil), actorhandler.WrapCastFunc(handleWorldChatUnregister))
	handler.RegisterS2S((*pbs2s.SendChatMsgReq)(nil), actorhandler.WrapRPCNoRespFunc(handleSendWorldChatMsg))
	handler.RegisterS2S((*pbs2s.ChatHistoryReq)(nil), actorhandler.WrapRPCFunc(handleWorldChatHistory))
}

// handleWorldChatRegister 处理参与服注册.
func handleWorldChatRegister(ctx *actor.Context, req *pbs2s.WorldChatRegisterReq) error {
	systems.WorldChat.RegisterServer(actor.CtxActor[*actors.WorldChatMgr](ctx), req.ServerId)
	return nil
}

// handleWorldChatUnregister 处理参与服注销.
func handleWorldChatUnregister(ctx *actor.Context, req *pbs2s.WorldChatUnregisterNtf) bool {
	systems.WorldChat.UnregisterServer(actor.CtxActor[*actors.WorldChatMgr](ctx), req.ServerId)
	return true
}

// handleSendWorldChatMsg 处理发送世界聊天消息.
func handleSendWorldChatMsg(ctx *actor.Context, req *pbs2s.SendChatMsgReq) error {
	return systems.WorldChat.SendWorldMsg(actor.CtxActor[*actors.WorldChatMgr](ctx), req.SenderId, req.Content)
}

// handleWorldChatHistory 处理获取世界聊天历史.
func handleWorldChatHistory(ctx *actor.Context, req *pbs2s.ChatHistoryReq) (*pbs2s.ChatHistoryResp, error) {
	return systems.WorldChat.GetHistory(actor.CtxActor[*actors.WorldChatMgr](ctx), req.LastMsgId), nil
}
