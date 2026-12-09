package app

import (
	"context"
	"net/http"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/game/internal/base/config"
	"github.com/godyy/ggs/app/game/internal/base/env"
	applifecycle "github.com/godyy/ggs/internal/base/lifecycle"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/gdconf"
	"github.com/godyy/ggs/internal/infra/actor"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	mongorepo "github.com/godyy/ggs/internal/infra/mongo/repo"
	imongobd "github.com/godyy/ggs/internal/infra/mongobd"
	"github.com/godyy/ggs/internal/infra/servermap"
	"github.com/godyy/ggs/internal/infra/systems"
	"github.com/godyy/ggs/internal/utils/gdconfutils"
	"github.com/godyy/ggskit/base/db/mongo"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/base/flags"
	gactorMetrics "github.com/godyy/ggskit/infra/actor/metrics"
	app "github.com/godyy/ggskit/infra/app"
	"github.com/godyy/ggskit/infra/cluster"
	"github.com/godyy/ggskit/infra/mongobd"
	ggprom "github.com/godyy/ggskit/infra/monitor/prometheus"
	pkgerrors "github.com/pkg/errors"
	prom "github.com/prometheus/client_golang/prometheus"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readconcern"
	"go.uber.org/zap"
)

type appImpl struct {
	config *config.Config // 配置

	env *env.Env // 环境变量管理器.

	redisClient redis.Client  // redis 客户端.
	mongoClient *mongo.Client // mongo 客户端.
	mongobd     *imongobd.BD  // mongo 后台.

	cluster *cluster.Service // cluster.

	serverMap *servermap.ServerMap // 逻辑服->物理服 映射解析器.

	actorCodec       *actor.Codec           // actor编解码
	actorRegistry    gactor.ActorRegistry   // actor 注册表
	actorServerStore *actor.ServerStore     // actor 所属服务器存储
	actorRouter      *actor.Router          // actor 节点路由
	actorService     *actor.Service         // actor 服务
	actorMetrics     *gactorMetrics.Metrics // actor 指标采集器
	metricsRegistry  *prom.Registry         // Prometheus 指标注册表(Actor 与 mongobd 共用)
	migrationStore   *actor.MigrationStore  // worker 状态与会话快照存储
	readinessStop    chan struct{}          // 关闭 worker 存活续期协程
	workerInstanceID string                 // 当前 worker 进程实例 ID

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
	// fixed 节点与区服 1:1, 注入进程级全局字段 serverId;
	// worker 可承载多个区服的 Actor, serverId 非进程常量, 改由 Actor 日志级注入(见 internal/infra/actor).
	var logFields []zap.Field
	if !appInst.env.IsWorker() {
		logFields = append(logFields, zap.Int64("serverId", appInst.env.ServerID()))
	}
	logger.Init(cfg.Log, logFields...)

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
		app.Task{Name: "server-map", Run: appInst.startServerMap},
		app.Task{Name: "metrics", Run: appInst.startMetrics},
		app.Task{Name: "mongobd", Run: appInst.startMongoBD},
		app.Task{Name: "gdconf", Run: appInst.loadGdconf},
		app.Task{Name: "systems", Run: appInst.startSystems},
		app.Task{Name: "actor", Run: appInst.startActor},
		app.Task{Name: "cluster", Run: appInst.startCluster},
		app.Task{Name: "worker-readiness", Run: appInst.startWorkerReadiness},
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
		app.Task{Name: "worker-readiness", Run: appInst.stopWorkerReadiness},
		app.Task{Name: "actor", Run: appInst.stopActor},
		app.Task{Name: "systems", Run: appInst.stopSystems},
		app.Task{Name: "mongobd", Run: appInst.stopMongoBD},
		app.Task{Name: "mongo", Run: appInst.closeMongo},
		app.Task{Name: "redis", Run: appInst.closeRedis},
		app.Task{Name: "cluster", Run: appInst.stopCluster},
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

// startMongo 初始化 mongo 客户端.
func (a *appImpl) startMongo() error {
	c, err := mongo.Connect(a.config.DB.Mongo)
	if err != nil {
		return pkgerrors.WithMessage(err, "connect mongo")
	}
	a.mongoClient = c
	return nil
}

// startServerMap 构造 逻辑服->物理服 映射解析器(权威来源为平台库的服务器集合).
func (a *appImpl) startServerMap() error {
	serverRepo := mongorepo.NewServer(a.mongoClient.Database(mongomodels.DBPlatform))
	m, err := servermap.NewServerMap(serverRepo, servermap.NewRedisVersionStore(a.redisClient))
	if err != nil {
		return pkgerrors.WithMessage(err, "new server map")
	}
	a.serverMap = m
	return nil
}

// startMetrics 创建 Prometheus 指标注册表, 供 Actor 与 mongobd 共用.
func (a *appImpl) startMetrics() error {
	if a.config.EnableMetrics {
		a.metricsRegistry = ggprom.NewRegistry()
	}
	return nil
}

// startMongoBD 启动 mongo 后台.
func (a *appImpl) startMongoBD() error {
	cfg := imongobd.Config{
		BDConfig: mongobd.BDConfig{
			Client:         a.mongoClient,
			Wokers:         runtime.NumCPU(),
			MaxWorkerOps:   1000,
			DefExecTimeout: time.Second * 5,
			Logger:         logger.Get(),
		},
		OpChanSize:  10000,
		OpConsumers: 2,
	}
	// 启用指标时复用共享注册表, 采集后台队列深度.
	if a.metricsRegistry != nil {
		cfg.Metrics = &imongobd.MetricsConfig{Registry: a.metricsRegistry}
	}

	bd, err := imongobd.New(cfg)
	if err != nil {
		return pkgerrors.WithMessage(err, "new mongobd")
	}
	a.mongobd = bd
	return nil
}

// currentGDConfVer 当前生效的 gdconf 版本.
// gdconf 版本库名由 gdconfutils.DBName(version) 拼装, 更新与回滚统一为热加载.
var currentGDConfVer atomic.Value // string

// GDConfVersion 返回当前生效的 gdconf 版本.
func GDConfVersion() string {
	if v := currentGDConfVer.Load(); v != nil {
		return v.(string)
	}
	return Env().GDconfVersion()
}

// LoadGDConf 从指定版本热加载 gdconf 配置, 返回生效的版本.
// version 为空时使用当前版本; tables 为空时加载全部表, 否则仅加载指定表.
func LoadGDConf(version string, tables ...string) (string, error) {
	if version == "" {
		version = GDConfVersion()
	}
	db := MongoClient().Database(gdconfutils.DBName(version), options.Database().SetReadConcern(readconcern.Majority()))

	if len(tables) == 0 {
		if err := gdconf.Load(db); err != nil {
			return "", pkgerrors.WithMessagef(err, "load gdconf version %s", version)
		}
	} else if err := gdconf.LoadTable(db, tables...); err != nil {
		return "", pkgerrors.WithMessagef(err, "load gdconf table of version %s", version)
	}

	currentGDConfVer.Store(version)
	return version, nil
}

// loadGdconf 加载导表配置.
func (a *appImpl) loadGdconf() error {
	_, err := LoadGDConf(Env().GDconfVersion())
	return err
}

// startSystems 启动系统模块.
func (a *appImpl) startSystems() error {
	systems.Start()
	return nil
}

// stopSystems 停止系统模块.
func (a *appImpl) stopSystems() error {
	systems.Stop()
	return nil
}

// stopMongoBD 停止 mongo 后台.
func (a *appImpl) stopMongoBD() error {
	a.mongobd.Stop()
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
	return appInst.config
}

// Env 返回环境变量管理器.
func Env() *env.Env {
	return appInst.env
}

// MongoClient 返回 mongo 客户端.
func MongoClient() *mongo.Client {
	return appInst.mongoClient
}

// MongoBD 返回 mongo 后台.
func MongoBD() *imongobd.BD {
	return appInst.mongobd
}
