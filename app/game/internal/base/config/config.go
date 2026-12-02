package config

import (
	"time"

	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggskit/base/config"
	"github.com/godyy/ggskit/base/db/mongo"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/infra/cluster"
	pkgerrors "github.com/pkg/errors"
)

// Config 配置.
type Config struct {
	// Cluster 集群配置.
	Cluster struct {
		// Port 集群端口.
		Port int

		// Core 核心配置.
		Core cluster.Config
	}

	// DB 数据库配置.
	DB struct {
		// Redis 配置.
		Redis *redis.Config

		// Mongo 配置.
		Mongo *mongo.Config
	}

	// HttpPort HTTP端口.
	HttpPort int

	// EnablePProf 是否启用pprof.
	EnablePProf bool

	// EnableMetrics 是否启用 Prometheus 指标采集与 /metrics 暴露.
	EnableMetrics bool

	// Log 日志配置
	Log *logger.Config

	// Actor Actor相关配置.
	Actor struct {
		// SaveDelay 保存延迟.
		SaveDelay time.Duration

		// SaveRetryDelay 保存重试延迟.
		SaveRetryDelay time.Duration

		// SlowRequestThreshold 慢请求日志阈值; 请求处理耗时达到该阈值时记录慢日志, <=0 时不记录.
		SlowRequestThreshold time.Duration
	}

	// Migration 仅在 worker 角色生效.
	Migration struct {
		// SnapshotTTL 会话迁移快照存活时间.
		SnapshotTTL time.Duration

		// ReadinessTTL worker 就绪记录存活时间.
		ReadinessTTL time.Duration

		// AdminToken worker 迁移管理接口令牌.
		AdminToken string

		// BuildVersion 构建版本.
		BuildVersion string

		// ProtocolVersion 协议版本.
		ProtocolVersion string

		// MaxConcurrentActors 最大并发迁移 Actor 数.
		MaxConcurrentActors int

		// MaxConcurrentForwards 最大并发转发数.
		MaxConcurrentForwards int
	}
}

// Load 从指定路径加载配置文件.
func Load(configPath string) (*Config, error) {
	cfg := &Config{}

	if err := config.LoadFile(cfg, configPath); err != nil {
		return nil, pkgerrors.WithMessage(err, "load file")
	}

	return cfg, nil
}
