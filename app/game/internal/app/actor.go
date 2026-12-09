package app

import (
	"context"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/game/internal/handler"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggs/internal/infra/actor/persist"
	pbs2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/s2s"
	"github.com/godyy/ggs/internal/infra/actor/service"
	"github.com/godyy/ggs/internal/infra/monitor"
	gactorMetrics "github.com/godyy/ggskit/infra/actor/metrics"
	"github.com/godyy/ggskit/infra/cluster"
	pkgerrors "github.com/pkg/errors"
	"go.uber.org/zap"
)

// ActorService 返回 Actor 服务.
func ActorService() *actor.Service {
	return appInst.actorService
}

func (a *appImpl) startActor() error {
	selfNodeID := selfNode("").GetNodeId()

	if a.env.IsWorker() {
		var err error
		a.migrationStore, err = actor.NewMigrationStore(a.redisClient, a.config.Migration.SnapshotTTL)
		if err != nil {
			return pkgerrors.WithMessage(err, "new migration store")
		}
	}

	// 创建注册表与稳定归属存储。
	var err error
	a.actorRegistry, err = actor.CreateRegistry(&actor.RegistryConfig{
		RedisCli: a.redisClient,
	})
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor registry")
	}
	a.actorServerStore, err = actor.CreateServerStore(&actor.ServerStoreConfig{
		RedisCli: a.redisClient,
	})
	if err != nil {
		return pkgerrors.WithMessage(err, "new actor server store")
	}

	// 启用指标采集时初始化采集器, 复用共享注册表暴露 /metrics.
	var (
		requestObserver actor.RequestObserver
		panicObserver   actor.PanicObserver
	)
	if a.config.EnableMetrics {
		registry := a.metricsRegistry
		a.actorMetrics, err = gactorMetrics.New(&gactorMetrics.Config{
			Registry: registry,
			// 统一命名空间, 与请求指标 ggs_actor_request_* 保持一致.
			Namespace: monitor.MetricsNamespace,
			CategoryLabeler: func(category gactor.ActorCategory) string {
				return actor.Category(category).String()
			},
		})
		if err != nil {
			return pkgerrors.WithMessage(err, "new actor metrics")
		}

		// 请求指标采集器, 按请求类别(req/rpc)与消息类型统计请求量与处理耗时.
		requestMetrics, reqErr := monitor.NewRequestMetrics(registry)
		if reqErr != nil {
			return pkgerrors.WithMessage(reqErr, "new request metrics")
		}
		requestObserver = requestMetrics.Observe

		// 业务层 recover 拦截 panic 后, 框架层不再上报, 由此处补报 panic 事件,
		// 复用 ggskit 既有的 ggs_actor_action_total{action="panic"} 指标.
		panicObserver = func(category gactor.ActorCategory) {
			a.actorMetrics.MonitorActorAmount(gactor.MonitorActorPanic, category, 1)
		}
	}

	// 初始化 Actor；Player 会通过 ServerStore 取得其所属区服。
	actor.Init(&actor.InitConfig{
		Persist:              &persist.InitConfig{BD: a.mongobd},
		DB:                   a.env.DB(),
		AsyncSaveCallback:    a.actorAsyncSaveCallback,
		MigrationStore:       a.migrationStore,
		ServerStore:          a.actorServerStore,
		RequestObserver:      requestObserver,
		PanicObserver:        panicObserver,
		SlowRequestThreshold: a.config.Actor.SlowRequestThreshold,
	})
	a.actorRouter = actor.NewRouter(actor.RouterConfig{
		ServerStore: a.actorServerStore,
		ServerHost:  a.serverMap,
	})
	a.actorRouter.SetNodes([]*cluster.Node{
		selfNode(""),
	}, true)

	serviceCfg := &service.ServiceConfig{
		NodeId:         selfNodeID,
		Handler:        a,
		RequestHandler: handler.Handle,
	}
	if a.env.IsWorker() {
		serviceCfg.ClientCategory = actor.CategoryPlayer.ActorCategory()
		serviceCfg.Migration = a.migrationConfig()
		a.actorService, err = service.NewClientService(serviceCfg)
	} else {
		a.actorService, err = service.NewInternalService(serviceCfg)
	}

	if err != nil {
		return pkgerrors.WithMessage(err, "new actor service")
	}
	a.actorCodec = actor.NewCodec()

	// 启动actor服务
	if err := a.actorService.Start(); err != nil {
		return err
	}

	if !a.env.IsWorker() {
		// 固定节点只启动全局 Actor.
		if err := a.startGlobalActors(); err != nil {
			return err
		}
	}

	return nil
}

// migrationConfig 构造 worker 使用的 gactor 迁移并发限制。
func (a *appImpl) migrationConfig() gactor.MigrationConfig {
	cfg := a.config.Migration
	return gactor.MigrationConfig{
		MaxConcurrentActors:   cfg.MaxConcurrentActors,
		MaxConcurrentForwards: cfg.MaxConcurrentForwards,
	}
}

// startGlobalActors 启动全局Actor.
func (a *appImpl) startGlobalActors() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute*1)
	defer cancel()

	// 启动Server
	if err := a.actorService.StartActor(ctx, gactor.ActorUID{
		Category: actor.CategoryServer.ActorCategory(),
		ID:       a.env.ServerID(),
	}); err != nil {
		return pkgerrors.WithMessage(err, "start server actor")
	}

	// 启动chatmgr
	if err := a.actorService.StartActor(ctx, gactor.ActorUID{
		Category: actor.CategoryChatMgr.ActorCategory(),
		ID:       a.env.ServerID(),
	}); err != nil {
		return pkgerrors.WithMessage(err, "start chat mgr actor")
	}
	return nil
}

func (a *appImpl) stopActor() error {
	return a.actorService.Stop()
}

func (a *appImpl) actorAsyncSaveCallback(uid gactor.ActorUID, err error) {
	if castErr := a.actorService.Cast(uid, &pbs2s.ActorSaveResultNtf{
		Success: err == nil,
	}); castErr != nil {
		logger.Get().ErrorFields("cast persist result to actor",
			zap.String("category", actor.Category(uid.Category).String()),
			zap.Int64("id", uid.ID),
			zap.NamedError("error", castErr),
		)
	}
}

// GetActorRegistry 获取 Actor 注册表.
func (a *appImpl) GetActorRegistry() gactor.ActorRegistry {
	return a.actorRegistry
}

// GetActorRouter 获取 Actor 路由.
func (a *appImpl) GetActorRouter() gactor.ActorRouter {
	return a.actorRouter
}

// GetNetAgent 获取网络代理.
func (a *appImpl) GetNetAgent() gactor.NetAgent {
	return a
}

// GetPacketCodec 获取数据包编解码器.
func (a *appImpl) GetPacketCodec() gactor.PacketCodec {
	return a.actorCodec
}

// GetTimeSystem 获取时间系统.
func (a *appImpl) GetTimeSystem() gactor.TimeSystem {
	return gactor.DefTimeSystem
}

// GetMonitor 获取监控器.
func (a *appImpl) GetMonitor() gactor.ServiceMonitor {
	// 未启用指标采集时返回 nil, 避免无意义的上报开销.
	if a.actorMetrics == nil {
		return nil
	}
	return a.actorMetrics
}

// Send2Node 发送字节数据 b 到 nodeId 指定的节点.
func (a *appImpl) Send2Node(nodeId string, b []byte) error {
	return a.cluster.Send2Node(nodeId, b)
}
