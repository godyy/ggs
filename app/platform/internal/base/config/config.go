package config

import (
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

	// Port 服务端口.
	Port int

	// DB 数据库配置.
	DB struct {
		// Redis 配置.
		Redis *redis.Config

		// Mongo 配置.
		Mongo *mongo.Config
	}

	// RateLimit HTTP 限流配置(按 IP 维度).
	RateLimit struct {
		// Enable 是否启用.
		Enable bool

		// Rate 每秒允许的请求数.
		Rate float64

		// Burst 突发大小.
		Burst int
	}

	// Log 日志配置
	Log *logger.Config
}

// Load 从指定路径加载配置文件.
func Load(configPath string) (*Config, error) {
	cfg := &Config{}

	if err := config.LoadFile(cfg, configPath); err != nil {
		return nil, pkgerrors.WithMessage(err, "load file")
	}

	return cfg, nil
}
