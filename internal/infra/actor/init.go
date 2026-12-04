package actor

import (
	"errors"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/infra/actor/persist"
	"github.com/godyy/ggskit/infra/actor"
)

// PanicObserver panic 观察者, 用于上报业务 handler 的 panic 事件.
// category 为发生 panic 的 Actor 分类.
type PanicObserver func(category gactor.ActorCategory)

// InitConfig 初始化配置.
type InitConfig struct {
	Persist              *persist.InitConfig // 持久化配置
	DB                   string              // 数据库名
	AsyncSaveCallback    AsyncSaveCallback   // 异步存储回调
	ActorSaveDelay       time.Duration       // actor 保存延迟
	MigrationStore       *MigrationStore     // 迁移快照存储
	ServerStore          *ServerStore        // Player 稳定区服归属存储
	RequestObserver      RequestObserver     // 请求指标观察者, 为 nil 时不采集
	PanicObserver        PanicObserver       // panic 观察者, 为 nil 时不采集
	SlowRequestThreshold time.Duration       // 慢请求日志阈值, <=0 时不记录
}

var (
	initialized          bool              // 是否初始化
	db                   string            // 数据库名
	asyncSaveCallback    AsyncSaveCallback // 异步存储回调
	actorSaveDelay       time.Duration     // actor 保存延迟
	migrationStore       *MigrationStore   // 迁移快照存储
	serverStore          *ServerStore      // Player 稳定区服归属存储
	panicObserver        PanicObserver     // panic 观察者, 为 nil 时不采集
	slowRequestThreshold time.Duration     // 慢请求日志阈值, <=0 时不记录
)

// Init 初始化.
func Init(cfg *InitConfig) {
	if initialized {
		return
	}
	persist.Init(cfg.Persist)
	db = cfg.DB
	asyncSaveCallback = cfg.AsyncSaveCallback
	actorSaveDelay = cfg.ActorSaveDelay
	migrationStore = cfg.MigrationStore
	serverStore = cfg.ServerStore
	requestObserver = cfg.RequestObserver
	panicObserver = cfg.PanicObserver
	slowRequestThreshold = cfg.SlowRequestThreshold
	actorSugarUtil = actor.NewActorSugarUtil(ProtoRegistry)
	contextSugarUtil = actor.NewContextSugarUtil(ProtoRegistry)
	initialized = true
}

// ReportPanic 上报一次业务 handler panic.
// 业务层 recover 拦截 panic 后, 框架层的 panic 上报不再触发, 故由业务层补报.
func ReportPanic(category gactor.ActorCategory) {
	if panicObserver != nil {
		panicObserver(category)
	}
}

// GetMigrationStore 获取迁移快照存储.
func GetMigrationStore() *MigrationStore {
	return migrationStore
}

// GetActorServerID 获取 Actor 的稳定区服归属。
func GetActorServerID(uid gactor.ActorUID) (int64, bool, error) {
	if serverStore == nil {
		return 0, false, errors.New("actor server store is not initialized")
	}
	return serverStore.GetActorServer(uid)
}

// checkState 检查状态.
func checkState() {
	if !initialized {
		panic("not initialized")
	}
}
