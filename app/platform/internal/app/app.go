package app

import (
	"context"
	"net/http"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/platform/internal/base/config"
	"github.com/godyy/ggs/app/platform/internal/base/env"
	"github.com/godyy/ggs/app/platform/internal/infra/repo"
	applifecycle "github.com/godyy/ggs/internal/base/lifecycle"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/actor"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	"github.com/godyy/ggs/internal/infra/servermap"
	"github.com/godyy/ggskit/base/db/mongo"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/base/flags"
	app "github.com/godyy/ggskit/infra/app"
	"github.com/godyy/ggskit/infra/cluster"
	pkgerrors "github.com/pkg/errors"
)

type appImpl struct {
	cfg *config.Config // 配置
	env *env.Env       // 环境变量管理器.

	redisClient redis.Client  // redis 客户端
	mongoClient *mongo.Client // mongo 客户端

	actorRegistry    gactor.ActorRegistry
	actorRouter      *actor.Router
	actorService     *actor.Service
	actorCodec       *actor.Codec
	actorServerStore *actor.ServerStore

	cluster *cluster.Service // cluster.

	serverMap *servermap.ServerMap // 逻辑服->物理服 映射解析器.

	httpServer *http.Server // http 服务
}

var (
	appInst *appImpl // 应用实例.
	appOrch *app.App // 启动/停机编排器.
)

// Start 启动, 启动流程任一步骤失败立即返回错误.
func Start() error {
	appInst = &appImpl{}

	// 解析flag
	flags.Parse()
	defer flags.Reset()

	// 加载配置.
	cfg, err := config.Load(configPath())
	if err != nil {
		return pkgerrors.WithMessage(err, "load config")
	}
	appInst.cfg = cfg

	// 初始化环境变量.
	appInst.env = env.NewEnv()
	appInst.env.Init()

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
		app.Task{Name: "redis", Run: appInst.startRedis},
		app.Task{Name: "mongo", Run: appInst.startMongo},
		app.Task{Name: "mongo-indexes", Run: appInst.ensureMongoIndexes},
		app.Task{Name: "repo", Run: appInst.initRepo},
		app.Task{Name: "server-map", Run: appInst.startServerMap},
		app.Task{Name: "actor", Run: appInst.startActor},
		app.Task{Name: "cluster", Run: appInst.startCluster},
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
		app.Task{Name: "actor", Run: appInst.stopActor},
		app.Task{Name: "mongo", Run: appInst.closeMongo},
		app.Task{Name: "redis", Run: appInst.closeRedis},
		app.Task{Name: "cluster", Run: appInst.stopCluster},
	)
}

// startRedis 初始化 redis 客户端.
func (a *appImpl) startRedis() error {
	c, err := redis.NewClient(a.cfg.DB.Redis)
	if err != nil {
		return pkgerrors.WithMessage(err, "new redis client")
	}
	a.redisClient = c
	return nil
}

// startMongo 初始化 mongo 客户端.
func (a *appImpl) startMongo() error {
	c, err := mongo.Connect(a.cfg.DB.Mongo)
	if err != nil {
		return pkgerrors.WithMessage(err, "connect mongo")
	}
	a.mongoClient = c
	return nil
}

// ensureMongoIndexes 确保 mongo 索引存在.
func (a *appImpl) ensureMongoIndexes() error {
	return mongomodels.EnsureIndexes(context.Background(), a.mongoClient, mongomodels.DBPlatform,
		mongomodels.CollAccount, mongomodels.CollCharacter, mongomodels.CollServer, mongomodels.CollIDGenerator)
}

// initRepo 初始化 repo.
func (a *appImpl) initRepo() error {
	repo.Init(a.mongoClient)
	return nil
}

// startServerMap 构造 逻辑服->物理服 映射解析器.
func (a *appImpl) startServerMap() error {
	m, err := servermap.NewServerMap(repo.Server, servermap.NewRedisVersionStore(a.redisClient))
	if err != nil {
		return pkgerrors.WithMessage(err, "new server map")
	}
	a.serverMap = m
	return nil
}

// closeMongo 关闭 mongo 客户端.
func (a *appImpl) closeMongo() error {
	if a.mongoClient == nil {
		return nil
	}
	if err := a.mongoClient.Disconnect(context.Background()); err != nil {
		return pkgerrors.WithMessage(err, "disconnect mongo")
	}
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

// Config 返回配置.
func Config() *config.Config {
	return appInst.cfg
}

// Env 返回环境变量.
func Env() *env.Env {
	return appInst.env
}

// MongoClient 返回 mongo 客户端.
func MongoClient() *mongo.Client {
	return appInst.mongoClient
}

// RedisClient 返回 redis 客户端.
func RedisClient() redis.Client {
	return appInst.redisClient
}

// ServerMap 返回 逻辑服->物理服 映射解析器.
func ServerMap() *servermap.ServerMap {
	return appInst.serverMap
}
