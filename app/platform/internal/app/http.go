package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/godyy/ggs/app/platform/internal"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/logger"
	pkgerrors "github.com/pkg/errors"
)

func (a *appImpl) startHttp() error {
	// 创建gin引擎
	engine := gin.New()

	// 配置路由
	if internal.SetupRoutes == nil {
		return errors.New("internal.SetupRoutes is nil")
	}
	internal.SetupRoutes(engine.Group("/api"))

	// 创建http服务
	appInst.httpServer = &http.Server{
		Addr:    fmt.Sprintf(":%d", a.cfg.Port),
		Handler: engine,
	}

	// 启动http服务
	go func() {
		logger.Get().Infof("http server listening at :%d", a.cfg.Port)
		if err := appInst.httpServer.ListenAndServe(); errors.Is(err, http.ErrServerClosed) {
			logger.Get().Info("http server closed.")
		} else {
			logger.Get().Errorf("http server closed with error: %v", err)
		}
	}()
	return nil
}

func (a *appImpl) stopHttp() error {
	if a.httpServer != nil {
		// 创建上下文用于优雅关闭
		ctx, cancel := context.WithTimeout(context.Background(), consts.ShutdownTimeout)
		defer cancel()

		// 优雅关闭服务器
		if err := a.httpServer.Shutdown(ctx); err != nil {
			return pkgerrors.WithMessage(err, "shutdown http server")
		}
	}
	return nil
}
