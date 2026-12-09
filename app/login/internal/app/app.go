package app

import (
	"context"

	"github.com/godyy/ggs/app/login/internal/base/config"
	"github.com/godyy/ggs/app/login/internal/infra/repo"
	applifecycle "github.com/godyy/ggs/internal/base/lifecycle"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/servermap"
	"github.com/godyy/ggskit/base/db/mongo"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/base/env"
	_ "github.com/godyy/ggskit/base/env"
	"github.com/godyy/ggskit/base/flags"
	app "github.com/godyy/ggskit/infra/app"
	pkgerrors "github.com/pkg/errors"
)

var (
	cfg         *config.Config       // 配置
	redisClient redis.Client         // redis 客户端
	mongoClient *mongo.Client        // mongo 客户端
	serverMap   *servermap.ServerMap // 逻辑服->物理服 映射解析器

	appOrch *app.App // 启动/停机编排器.
)

// Start 启动应用, 启动流程任一步骤失败立即返回错误.
func Start() error {
	// 解析flag
	flags.Parse()
	defer flags.Reset()

	// 加载配置.
	c, err := config.Load(configPath())
	if err != nil {
		return pkgerrors.WithMessage(err, "load config")
	}
	cfg = c

	// 初始化日志工具.
	logger.Init(cfg.Log)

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
		app.Task{Name: "redis", Run: startRedis},
		app.Task{Name: "mongo", Run: startMongo},
		app.Task{Name: "repo", Run: initRepo},
		app.Task{Name: "server-map", Run: startServerMap},
		app.Task{Name: "actor", Run: startActor},
		app.Task{Name: "http", Run: startHttp},
	)
}

// Stop 停机, 按序执行停机流程, 单步失败仅通告不中断.
func Stop() {
	appOrch.Stop(
		app.Task{Name: "before-stop", Run: func() error {
			return applifecycle.Run(applifecycle.BeforeStop, applifecycle.ContinueAll)
		}},
		app.Task{Name: "http", Run: stopHttp},
		app.Task{Name: "mongo", Run: closeMongo},
		app.Task{Name: "redis", Run: closeRedis},
	)
}

// startRedis 初始化 redis 客户端.
func startRedis() error {
	c, err := redis.NewClient(cfg.DB.Redis)
	if err != nil {
		return pkgerrors.WithMessage(err, "new redis client")
	}
	redisClient = c
	return nil
}

// startMongo 初始化 mongo 客户端.
func startMongo() error {
	c, err := mongo.Connect(cfg.DB.Mongo)
	if err != nil {
		return pkgerrors.WithMessage(err, "connect mongo")
	}
	mongoClient = c
	return nil
}

// initRepo 初始化 repo.
func initRepo() error {
	repo.Init(mongoClient)
	return nil
}

// startServerMap 构造 逻辑服->物理服 映射解析器.
func startServerMap() error {
	m, err := servermap.NewServerMap(repo.Server, servermap.NewRedisVersionStore(redisClient))
	if err != nil {
		return pkgerrors.WithMessage(err, "new server map")
	}
	serverMap = m
	return nil
}

// closeMongo 关闭 mongo 客户端.
func closeMongo() error {
	if mongoClient == nil {
		return nil
	}
	if err := mongoClient.Disconnect(context.Background()); err != nil {
		return pkgerrors.WithMessage(err, "disconnect mongo")
	}
	return nil
}

// closeRedis 关闭 redis 客户端.
func closeRedis() error {
	if redisClient == nil {
		return nil
	}
	if err := redisClient.Close(); err != nil {
		return pkgerrors.WithMessage(err, "close redis")
	}
	return nil
}

// Config 返回配置.
func Config() *config.Config {
	return cfg
}

// Env 返回环境变量管理器.
func Env() env.Env {
	return env.Get()
}

// RedisClient 返回 redis 客户端.
func RedisClient() redis.Client {
	return redisClient
}

// ServerMap 返回 逻辑服->物理服 映射解析器.
func ServerMap() *servermap.ServerMap {
	return serverMap
}
