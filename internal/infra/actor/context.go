package actor

import (
	"context"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggskit/base/protocol"
	"github.com/godyy/ggskit/infra/actor"
	"google.golang.org/protobuf/proto"
)

type CtxK[V any] = actor.CtxK[V]

func NewCtxK[V any](s string) CtxK[V] {
	return actor.NewCtxK[V](s)
}

func CtxKSet[V any](ctx *Context, k CtxK[V], v V) {
	actor.CtxKSet(ctx, k, v)
}

func CtxKGet[V any](ctx *Context, k CtxK[V]) (V, bool) {
	return actor.CtxKGet(ctx, k)
}

func CtxKMust[V any](ctx *Context, k CtxK[V]) V {
	return actor.CtxKMust(ctx, k)
}

func CtxActor[Actor actor.ActorBehavior](ctx *Context) Actor {
	return actor.CtxActor[Actor](ctx)
}

func CtxActorModule[M actor.Module](ctx *Context, autocreate bool) (m M) {
	return actor.CtxActorModule[M](ctx, autocreate)
}

// contextSugarUtil 全局上下文语法糖工具.
var contextSugarUtil *actor.ContextSugarUtil

// ctxKeyMsg 用于上下文中消息的key.
var ctxKeyMsg = NewCtxK[proto.Message]("req_msg")

// ContextSugared 上下文语法糖封装.
type ContextSugared struct {
	*Context
}

// SugarContext 给上下文加糖.
func SugarContext(ctx *Context) ContextSugared {
	return ContextSugared{Context: ctx}
}

// CtxLog 获取上下文对应的带链路追踪ID日志实例.
func CtxLog(ctx *Context) logger.Logger {
	return SugarContext(ctx).Log()
}

// SetMsg 设置上下文中的消息.
func (ctx ContextSugared) SetMsg(msg proto.Message) {
	CtxKSet(ctx.Context, ctxKeyMsg, msg)
}

// GetMsg 获取上下文中的消息.
func (ctx ContextSugared) GetMsg() proto.Message {
	msg, _ := CtxKGet(ctx.Context, ctxKeyMsg)
	return msg
}

// Log 获取上下文对应的带链路追踪ID日志实例.
// 直接复用 Actor 行为上聚合的 logger, 其 traceId 与上下文保持一致.
func (ctx ContextSugared) Log() logger.Logger {
	return ActorLog(ctx.Context.Actor())
}

// Decode
func (ctx ContextSugared) Decode() (protocol.PID, proto.Message, error) {
	return contextSugarUtil.Decode(ctx.Context)
}

// Reply
func (ctx ContextSugared) Reply(msg proto.Message) error {
	err := contextSugarUtil.Reply(ctx.Context, msg)
	// 回复即视为请求处理完成, 在此采集请求指标(请求量与处理耗时).
	observeRequest(ctx.Context)
	return err
}

// RPCWithDeadline
func (ctx ContextSugared) RPCWithDeadline(to ActorUID, args proto.Message, deadline time.Time) (proto.Message, error) {
	return contextSugarUtil.RPCWithDeadline(ctx.Context, to, args, deadline)
}

// RPCWithTimeout
func (ctx ContextSugared) RPCWithTimeout(to ActorUID, args proto.Message, timeout time.Duration) (proto.Message, error) {
	return contextSugarUtil.RPCWithTimeout(ctx.Context, to, args, timeout)
}

// RPC
func (ctx ContextSugared) RPC(to ActorUID, args proto.Message) (proto.Message, error) {
	return contextSugarUtil.RPC(ctx.Context, to, args)
}

// RPCWithContext
func (ctx ContextSugared) RPCWithContext(cctx context.Context, to ActorUID, args proto.Message) (proto.Message, error) {
	return contextSugarUtil.RPCWithContext(ctx.Context, cctx, to, args)
}

// AsyncRPCWithDeadline
func (ctx ContextSugared) AsyncRPCWithDeadline(to ActorUID, args proto.Message, cb ContextAsyncRPCFunc, cbctx any, deadline time.Time) error {
	return contextSugarUtil.AsyncRPCWithDeadline(ctx.Context, to, args, cb, cbctx, deadline)
}

// AsyncRPCWithTimeout
func (ctx ContextSugared) AsyncRPCWithTimeout(to ActorUID, args proto.Message, cb ContextAsyncRPCFunc, cbctx any, timeout time.Duration) error {
	return contextSugarUtil.AsyncRPCWithTimeout(ctx.Context, to, args, cb, cbctx, timeout)
}

// AsyncRPC
func (ctx ContextSugared) AsyncRPC(to ActorUID, args proto.Message, cb ContextAsyncRPCFunc, cbctx any) error {
	return contextSugarUtil.AsyncRPC(ctx.Context, to, args, cb, cbctx)
}

// AsyncRPCWithContext
func (ctx ContextSugared) AsyncRPCWithContext(cctx context.Context, to ActorUID, args proto.Message, cb ContextAsyncRPCFunc, cbctx any) error {
	return contextSugarUtil.AsyncRPCWithContext(ctx.Context, cctx, to, args, cb, cbctx)
}

// AsyncCall 基于上下文发起异步调用, 回调恢复时还原链路追踪ID.
func (ctx ContextSugared) AsyncCall(f ContextFunc, cbctx any, timeout time.Duration) (ActorAsyncCaller, error) {
	return contextSugarUtil.AsyncCall(ctx.Context, f, cbctx, timeout)
}

// Cast
func (ctx ContextSugared) Cast(to ActorUID, msg proto.Message) error {
	return contextSugarUtil.Cast(ctx.Context, to, msg)
}

// NewContextSuspender 创建上下文挂起器.
func NewContextSuspender(ctx *Context) *ContextSuspender {
	return gactor.NewContextSuspender(ctx)
}
