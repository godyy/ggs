package app

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/monitor"
	"github.com/godyy/ggskit/infra/monitor/probe"
	pkgerrors "github.com/pkg/errors"
)

func (a *appImpl) startHttp() error {
	port := a.config.HttpPort
	if port <= 0 {
		return nil
	}

	mux := http.NewServeMux()
	a.registerHttpProbe(mux)
	a.registerMigrationHTTP(mux)
	if a.config.EnableMetrics {
		// 注册 Prometheus 指标路由.
		monitor.RegisterMetricsHttp(mux, a.actorMetrics.Registry(), "")
	}
	if a.config.EnablePProf {
		monitor.RegisterPProfHttp(mux, "")
	}

	a.httpServer = &http.Server{
		Addr:    ":" + strconv.Itoa(port),
		Handler: mux,
	}

	go func() {
		logger.Get().Infof("http server listening at :%d", port)
		if err := a.httpServer.ListenAndServe(); errors.Is(err, http.ErrServerClosed) {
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

func (a *appImpl) registerHttpProbe(mux *http.ServeMux) {
	monitor.InitProbeHttp(mux, "/probe",
		probe.WithReadinessPolicy(probe.Cached),
		probe.WithReadinessCacheTTL(5*time.Second),
		probe.WithReadinessTimeout(5*time.Second),
		probe.WithReadinessChecker("mongo", func(ctx context.Context) error {
			return a.mongoClient.Ping(ctx, nil)
		}),
		probe.WithReadinessChecker("redis", func(ctx context.Context) error {
			return a.redisClient.Ping(ctx).Err()
		}),
	)

	probe.SetReady(true)
}
