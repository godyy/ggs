package actor

import (
	"time"

	"github.com/godyy/gactor"
	"google.golang.org/protobuf/proto"
)

// RequestObserver 请求观察者, 用于采集请求指标.
// category 为请求类别(req/rpc), message 为请求消息类型名, duration 为处理耗时.
type RequestObserver func(category, message string, duration time.Duration)

// requestObserver 全局请求观察者; 由 Init 注入, 为 nil 时不采集.
var requestObserver RequestObserver

// ctxKReqObserved 标记请求是否已采集指标, 避免重复采集.
var ctxKReqObserved = NewCtxK[struct{}]("req_observed")

// observeRequest 采集一次请求的请求量与处理耗时.
//
// 采集时机为请求回复时, 而非 Handler 返回时: HandlerChain 支持异步 RPC / 异步调用,
// 即便 Handler 返回, Context 也未必处理完成; 回复才是请求处理完成的可靠信号.
// 处理耗时自请求创建时间(RequestTime)起算, 覆盖包含异步等待在内的完整处理耗时.
// 未设置观察者、Cast 请求或已采集过的请求不采集.
func observeRequest(ctx *Context) {
	if requestObserver == nil {
		return
	}

	// Cast 请求无回复语义, 不计入.
	if ctx.RequestType() == gactor.RequestTypeCast {
		return
	}

	// 同一请求仅采集一次.
	if _, ok := CtxKGet(ctx, ctxKReqObserved); ok {
		return
	}
	CtxKSet(ctx, ctxKReqObserved, struct{}{})

	// 以请求消息(而非回复消息)的类型名作为统计维度.
	msg := SugarContext(ctx).GetMsg()
	if msg == nil {
		return
	}

	requestObserver(ctx.RequestType().String(), string(proto.MessageName(msg)), time.Since(ctx.RequestTime()))
}
