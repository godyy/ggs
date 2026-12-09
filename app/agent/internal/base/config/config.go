package config

import (
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggskit/base/config"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/infra/cluster"
	pkgerrors "github.com/pkg/errors"
)

// Config 配置.
type Config struct {
	// Port 服务端口.
	Port int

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
	}

	// TokenKeyPath 令牌密钥文件路径.
	TokenKeyPath string

	// HttpPort HTTP端口.
	HttpPort int

	// EnablePProf 是否启用pprof.
	EnablePProf bool

	// Security 安全相关配置.
	Security struct {
		// EnableJtiReplayProtection 是否启用登录令牌 jti 防重放.
		// 开启后, 同一登录 token 只能使用一次, 重放会被拒绝.
		EnableJtiReplayProtection bool
	}

	// Conn 连接相关配置.
	Conn struct {
		// MaxConnections 全局最大连接数, <=0 表示不限制.
		MaxConnections int

		// MaxConnsPerIP 单 IP 最大连接数, <=0 表示不限制.
		MaxConnsPerIP int
	}

	// MsgRateLimit 单连接消息频率限制(令牌桶).
	MsgRateLimit struct {
		// Enable 是否启用.
		Enable bool

		// Rate 每秒允许的消息数.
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
