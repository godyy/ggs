package handler

import (
	"reflect"
	"runtime/debug"

	iactor "github.com/godyy/ggs/internal/infra/actor"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/c2s"
	"github.com/godyy/ggs/internal/infra/actor/protocol/registry/s2s"
	"github.com/godyy/ggskit/infra/actor"
	pkgerrors "github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

// C2SHandler C2S消息处理器.
type C2SHandler struct {
	m actor.HandlerMap
}

func NewC2SHandler() *C2SHandler {
	return &C2SHandler{
		m: make(actor.HandlerMap),
	}
}

func (h *C2SHandler) RegisterFunc(msg proto.Message, funcs ...iactor.HandlerFunc) bool {
	pid, ok := c2s.Registry.GetPid(msg)
	if !ok {
		panic(pkgerrors.Errorf("c2s message not registered: %s", reflect.TypeOf(msg)))
	}
	return h.m.Register(pid, funcs...)
}

func (h *C2SHandler) Handle(ctx *iactor.Context) {
	ctxSugared := iactor.SugarContext(ctx)

	// 解码负载数据
	pid, msg, err := ctxSugared.Decode()
	if err != nil {
		ctx.ReplyDecodeError()
		ctx.Abort()
		return
	}
	ctxSugared.SetMsg(msg)

	// todo 熔断逻辑

	// 获取处理函数
	f := h.m[pid]
	if f == nil {
		ctxSugared.Reply(&pbcommon.Error{
			Code: pbcommon.ErrCode_ECInternalError,
		})
		ctx.Abort()
		return
	}

	// 调用处理函数
	defer recoverHandler(ctx)
	f(ctx)
}

// S2SHandler S2S消息处理器.
type S2SHandler struct {
	m actor.HandlerMap
}

func NewS2SHandler() *S2SHandler {
	return &S2SHandler{
		m: make(actor.HandlerMap),
	}
}

func (h *S2SHandler) RegisterFunc(msg proto.Message, funcs ...iactor.HandlerFunc) bool {
	pid, ok := s2s.Registry.GetPid(msg)
	if !ok {
		panic(pkgerrors.Errorf("s2s message not registered: %s", reflect.TypeOf(msg)))
	}
	return h.m.Register(pid, funcs...)
}

func (h *S2SHandler) Handle(ctx *iactor.Context) {
	ctxSugared := iactor.SugarContext(ctx)

	// 解码负载数据
	pid, msg, err := ctxSugared.Decode()
	if err != nil {
		ctx.ReplyDecodeError()
		ctx.Abort()
		return
	}
	ctxSugared.SetMsg(msg)

	// todo 熔断逻辑

	// 获取处理函数
	f := h.m[pid]
	if f == nil {
		ctxSugared.Reply(&pbcommon.Error{
			Code: pbcommon.ErrCode_ECInternalError,
		})
		ctx.Abort()
		return
	}

	// 调用处理函数
	defer recoverHandler(ctx)
	f(ctx)
}

// recoverHandler 业务 handler panic 兜底.
// 捕获 panic 后记录带堆栈与 trace_id 的日志, 并回复内部错误,
// 避免 panic 被框架静默吞掉后客户端一直等到 RPC 超时.
// Reply 内部有已回复标记, 已回复过的请求不会被重复回复.
func recoverHandler(ctx *iactor.Context) {
	r := recover()
	if r == nil {
		return
	}

	iactor.CtxLog(ctx).ErrorFields("handler panic recovered",
		zap.Any("panic", r),
		zap.ByteString("stack", debug.Stack()),
	)

	// Cast 无回复语义, Reply 为空操作; Req/RPC 回复内部错误码.
	iactor.SugarContext(ctx).Reply(&pbcommon.Error{Code: pbcommon.ErrCode_ECInternalError})
	ctx.Abort()

	// 业务层已拦截 panic, 框架层不会再上报, 由业务层补报 panic 事件.
	iactor.ReportPanic(ctx.Actor().Category())
}
