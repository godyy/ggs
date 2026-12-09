package handler

import (
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/handler"
	"google.golang.org/protobuf/proto"
)

var (
	s2sHandler = handler.NewS2SHandler()
)

// Handle 请求处理函数入口.
// world 仅参与服务间(S2S)通信, 不直接对接客户端.
func Handle(ctx *actor.Context) {
	s2sHandler.Handle(ctx)
}

// RegisterS2S 注册S2S请求函数
func RegisterS2S(msg proto.Message, funcs ...actor.HandlerFunc) {
	s2sHandler.RegisterFunc(msg, funcs...)
}

// Logger 获取日志实例
func Logger() logger.Logger {
	return handler.Logger()
}
