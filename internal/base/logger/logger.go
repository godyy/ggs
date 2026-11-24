package logger

import (
	"sync"

	"github.com/godyy/ggskit/base/logger"
	"github.com/godyy/glog"
	"go.uber.org/zap"
)

type Logger = logger.Logger

// Config 日志配置.
type Config struct {
	// Config ggskit 日志基础配置, 其 Level 为 ggs 业务层日志等级.
	logger.Config

	// FrameworkLevel 底层框架(gactor/gcluster)日志等级, 未设置时默认 info.
	FrameworkLevel glog.Level
}

// _logger ggs 业务层日志实例.
var _logger Logger

// _frameworkLogger 底层框架(gactor/gcluster)日志实例.
var _frameworkLogger Logger

// once 日志初始化一次.
var once sync.Once

// Init 初始化.
// 业务层与底层框架层通过各自等级从同一个 base logger 派生, 共享底层输出, 但彼此等级独立.
func Init(cfg *Config) {
	once.Do(func() {
		// base 取两层中较低的等级, 再按层通过 IncreaseLevel 抬高到各自目标等级.
		baseCfg := cfg.Config
		if cfg.FrameworkLevel < baseCfg.Level {
			baseCfg.Level = cfg.FrameworkLevel
		}

		base := logger.CreateLogger(&baseCfg)
		_logger = base.WithOptions(zap.IncreaseLevel(cfg.Level))
		_frameworkLogger = base.WithOptions(zap.IncreaseLevel(cfg.FrameworkLevel))
		invokeAfterInitFuncs()
	})
}

// Get 获取 ggs 业务层日志实例.
func Get() Logger {
	return _logger
}

// GetFramework 获取底层框架(gactor/gcluster)日志实例.
func GetFramework() Logger {
	return _frameworkLogger
}

// AfterInitFunc 日志初始化后回调函数.
type AfterInitFunc func(logger Logger)

// afterInitFuncs 日志初始化后回调函数列表.
var afterInitFuncs []AfterInitFunc

// RegisterAfterInitFunc 注册日志初始化后回调函数.
func RegisterAfterInitFunc(f AfterInitFunc) {
	afterInitFuncs = append(afterInitFuncs, f)
}

// invokeAfterInitFuncs 日志初始化后回调.
func invokeAfterInitFuncs() {
	for _, f := range afterInitFuncs {
		f(_logger)
	}
}
