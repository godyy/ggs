package app

import (
	"net"
	"net/http"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/agent/internal"
	"github.com/godyy/ggs/app/agent/internal/base/config"
	"github.com/godyy/ggs/app/agent/internal/base/env"
	"github.com/godyy/ggs/app/agent/internal/infra/router"
	icrypto "github.com/godyy/ggs/internal/base/crypto"
	applifecycle "github.com/godyy/ggs/internal/base/lifecycle"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/actor"
	"github.com/godyy/ggskit/base/crypto"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/base/flags"
	app "github.com/godyy/ggskit/infra/app"
	"github.com/godyy/ggskit/infra/cluster"
	"github.com/godyy/ggskit/infra/noderouter"
	pkgerrors "github.com/pkg/errors"
	"go.uber.org/zap"
)

type appImpl struct {
	config *config.Config // 配置

	env *env.Env // 环境变量管理器

	redisClient redis.Client // redis 客户端

	// 对接 c 端
	listener    net.Listener
	connLimiter *connLimiter // 连接限流器

	// cluster.
	cluster *cluster.Service

	// nodeSelector.
	nodeSelector *router.NodeSelector

	// actor.
	actorRegistry *actor.Registry
	actorClient   *actor.Client

	// crypto.
	secretDecryptor crypto.Decryptor

	httpServer *http.Server // http 服务
}

var (
	appInst *appImpl // 应用实例.
	appOrch *app.App // 启动/停机编排器.
)

// Start 启动应用, 启动流程任一步骤失败立即返回错误.
func Start() error {
	appInst = &appImpl{}

	// 解析flag
	flags.Parse()
	defer flags.Reset()

	// 加载配置表
	cfg, err := config.Load(configPath())
	if err != nil {
		return pkgerrors.WithMessage(err, "load config")
	}
	appInst.config = cfg

	// 初始化环境变量.
	appInst.env = env.NewEnv()
	appInst.env.Init()

	// 初始化日志工具.
	// agent 与区服一一对应, 注入进程级全局字段 serverId.
	logger.Init(cfg.Log, zap.Int64("serverId", appInst.env.ServerID()))

	// 构造启动/停机编排器.
	orchestrator, err := app.New(app.Config{Logger: logger.Get()})
	if err != nil {
		return pkgerrors.WithMessage(err, "new orchestrator")
	}
	appOrch = orchestrator

	// 启动流程: 按序执行, 任一步骤失败立即中断.
	return orchestrator.Start(
		app.Task{Name: "before-start", Run: func() error {
			return applifecycle.Run(applifecycle.BeforeStart, applifecycle.FailFast)
		}},
		app.Task{Name: "redis", Run: appInst.startRedis},
		app.Task{Name: "crypto", Run: appInst.initCrypto},
		app.Task{Name: "actor", Run: appInst.startActor},
		app.Task{Name: "node-selector", Run: appInst.initNodeSelector},
		app.Task{Name: "cluster", Run: appInst.startCluster},
		app.Task{Name: "listen", Run: appInst.startListen},
		app.Task{Name: "http", Run: appInst.startHttp},
	)
}

// Stop 停机, 按序执行停机流程, 单步失败仅通告不中断.
func Stop() {
	appOrch.Stop(
		app.Task{Name: "before-stop", Run: func() error {
			return applifecycle.Run(applifecycle.BeforeStop, applifecycle.ContinueAll)
		}},
		app.Task{Name: "http", Run: appInst.stopHttp},
		app.Task{Name: "listen", Run: appInst.stopListen},
		app.Task{Name: "agents", Run: appInst.stopAllAgents},
		app.Task{Name: "actor", Run: appInst.stopActor},
		app.Task{Name: "cluster", Run: appInst.stopCluster},
		app.Task{Name: "redis", Run: appInst.closeRedis},
	)
}

// startRedis 初始化 redis 客户端.
func (a *appImpl) startRedis() error {
	c, err := redis.NewClient(a.config.DB.Redis)
	if err != nil {
		return pkgerrors.WithMessage(err, "new redis client")
	}
	a.redisClient = c
	return nil
}

// closeRedis 关闭 redis 客户端.
func (a *appImpl) closeRedis() error {
	if a.redisClient == nil {
		return nil
	}
	if err := a.redisClient.Close(); err != nil {
		return pkgerrors.WithMessage(err, "close redis")
	}
	return nil
}

// initCrypto 初始化加密工具.
func (a *appImpl) initCrypto() error {
	if secretDecryptor, err := icrypto.CreateRSADecryptor(); err != nil {
		return pkgerrors.WithMessage(err, "create secret decryptor")
	} else {
		a.secretDecryptor = secretDecryptor
	}
	return nil
}

// initNodeSelector 初始化节点路由选择器.
func (a *appImpl) initNodeSelector() error {
	a.nodeSelector = router.NewNodeSelector(noderouter.NewRendezvousSelector())
	return nil
}

// stopAllAgents 停止所有 agent.
func (a *appImpl) stopAllAgents() error {
	internal.StopAllAgents()
	return nil
}

// Config 获取配置.
func Config() *config.Config {
	return appInst.config
}

// Env 获取环境变量.
func Env() *env.Env {
	return appInst.env
}

// NodeSelector 获取节点路由选择器.
func NodeSelector() *router.NodeSelector {
	return appInst.nodeSelector
}

// ActorRegistry 获取 Actor 注册表.
func ActorRegistry() gactor.ActorRegistry {
	return appInst.actorRegistry
}

// ActorClient 获取 Actor 客户端.
func ActorClient() *actor.Client {
	return appInst.actorClient
}

// RedisClient 获取 redis 客户端.
func RedisClient() redis.Client {
	return appInst.redisClient
}
