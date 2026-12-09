// Package servermap 提供「逻辑服(logicalServerId) -> 物理服(hostId)」映射解析.
//
// Mongo 为权威来源; Redis 仅保存映射版本号, 版本变化时刷新进程内缓存,
// 既避免每次解析都读 Mongo, 又能在映射变更(如合服)后快速全局生效.
package servermap

import (
	"context"
	"errors"
	"strconv"
	"sync"

	redisd "github.com/godyy/ggskit/base/db/redis"
	pkgerrors "github.com/pkg/errors"
	goredis "github.com/redis/go-redis/v9"
)

// serverMapVersionKey 映射版本号在 Redis 中的 key.
const serverMapVersionKey = "servermap:version"

var (
	// ErrInvalidServerID 服务器ID非法.
	ErrInvalidServerID = errors.New("server id must be greater than 0")
)

// Loader 从权威来源加载并提供映射.
type Loader interface {
	// GetServerHosts 全量加载 逻辑服->物理服 映射.
	GetServerHosts(ctx context.Context) (map[int64]int64, error)
	// SetServerHost 更新逻辑服的物理服归属.
	SetServerHost(ctx context.Context, logicalID, hostID int64) error
	// MigrateHost 将物理服 fromHostID 上的全部逻辑服批量改归属到 toHostID, 返回受影响数量.
	MigrateHost(ctx context.Context, fromHostID, toHostID int64) (int64, error)
}

// VersionStore 保存映射版本号, 用于驱动进程内缓存失效.
type VersionStore interface {
	// Version 返回当前版本号, 不存在时返回 0.
	Version(ctx context.Context) (int64, error)
	// BumpVersion 递增版本号并返回新值.
	BumpVersion(ctx context.Context) (int64, error)
}

// ServerMap 逻辑服->物理服 映射解析器.
type ServerMap struct {
	loader  Loader       // 权威来源
	version VersionStore // 版本号存储

	mu     sync.RWMutex
	ver    int64           // 当前缓存对应的版本号
	hosts  map[int64]int64 // 进程内缓存的映射
	loaded bool            // 是否已加载
}

// NewServerMap 创建映射解析器.
func NewServerMap(loader Loader, version VersionStore) (*ServerMap, error) {
	if loader == nil {
		return nil, errors.New("loader is required")
	}
	if version == nil {
		return nil, errors.New("version store is required")
	}
	return &ServerMap{loader: loader, version: version}, nil
}

// ServerHost 返回逻辑服对应的物理服ID, 第二个返回值表示映射是否存在.
func (m *ServerMap) ServerHost(ctx context.Context, logicalID int64) (int64, bool, error) {
	if logicalID <= 0 {
		return 0, false, pkgerrors.WithMessagef(ErrInvalidServerID, "server host: invalid logical server id %d", logicalID)
	}

	if err := m.ensureFresh(ctx); err != nil {
		return 0, false, err
	}

	m.mu.RLock()
	hostID, ok := m.hosts[logicalID]
	m.mu.RUnlock()
	return hostID, ok, nil
}

// SetServerHost 更新逻辑服归属: 写入权威来源并推进版本号, 使各节点缓存失效.
func (m *ServerMap) SetServerHost(ctx context.Context, logicalID, hostID int64) error {
	if logicalID <= 0 {
		return pkgerrors.WithMessagef(ErrInvalidServerID, "set server host: invalid logical server id %d", logicalID)
	}
	if hostID <= 0 {
		return pkgerrors.WithMessagef(ErrInvalidServerID, "set server host: invalid host id %d", hostID)
	}

	if err := m.loader.SetServerHost(ctx, logicalID, hostID); err != nil {
		return pkgerrors.WithMessage(err, "set server host")
	}

	if _, err := m.version.BumpVersion(ctx); err != nil {
		return pkgerrors.WithMessage(err, "bump server map version")
	}

	// 本进程即时失效, 下次读取按新版本重新加载.
	m.invalidate()
	return nil
}

// MigrateHost 将物理服 fromHostID 上的全部逻辑服批量改归属到 toHostID, 返回受影响数量.
// 写入权威来源后推进版本号, 使各节点缓存失效.
func (m *ServerMap) MigrateHost(ctx context.Context, fromHostID, toHostID int64) (int64, error) {
	if fromHostID <= 0 {
		return 0, pkgerrors.WithMessagef(ErrInvalidServerID, "migrate host: invalid from host id %d", fromHostID)
	}
	if toHostID <= 0 {
		return 0, pkgerrors.WithMessagef(ErrInvalidServerID, "migrate host: invalid to host id %d", toHostID)
	}
	if fromHostID == toHostID {
		return 0, nil
	}

	affected, err := m.loader.MigrateHost(ctx, fromHostID, toHostID)
	if err != nil {
		return 0, pkgerrors.WithMessage(err, "migrate host")
	}
	if affected == 0 {
		return 0, nil
	}

	if _, err := m.version.BumpVersion(ctx); err != nil {
		return 0, pkgerrors.WithMessage(err, "bump server map version")
	}

	// 本进程即时失效, 下次读取按新版本重新加载.
	m.invalidate()
	return affected, nil
}

// ensureFresh 依据权威版本号判断缓存是否新鲜, 不新鲜则重新加载.
func (m *ServerMap) ensureFresh(ctx context.Context) error {
	version, err := m.version.Version(ctx)
	if err != nil {
		return pkgerrors.WithMessage(err, "get server map version")
	}

	m.mu.RLock()
	fresh := m.loaded && m.ver == version
	m.mu.RUnlock()
	if fresh {
		return nil
	}

	return m.reload(ctx, version)
}

// reload 从权威来源全量加载映射并更新缓存.
func (m *ServerMap) reload(ctx context.Context, version int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 双检: 等待锁期间可能已被其他 goroutine 刷新.
	if m.loaded && m.ver == version {
		return nil
	}

	hosts, err := m.loader.GetServerHosts(ctx)
	if err != nil {
		return pkgerrors.WithMessage(err, "load server hosts")
	}

	m.hosts = hosts
	m.ver = version
	m.loaded = true
	return nil
}

// invalidate 清除进程内缓存.
func (m *ServerMap) invalidate() {
	m.mu.Lock()
	m.hosts = nil
	m.loaded = false
	m.mu.Unlock()
}

// RedisVersionStore 基于 Redis 的映射版本存储.
type RedisVersionStore struct {
	cli redisd.Client // redis 客户端
	key string        // 版本号 key
}

// NewRedisVersionStore 创建基于 Redis 的版本存储.
func NewRedisVersionStore(cli redisd.Client) *RedisVersionStore {
	return &RedisVersionStore{cli: cli, key: serverMapVersionKey}
}

// Version 返回当前版本号, key 不存在时返回 0.
func (s *RedisVersionStore) Version(ctx context.Context) (int64, error) {
	raw, err := s.cli.Get(ctx, s.key).Result()
	if errors.Is(err, goredis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	version, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, pkgerrors.WithMessagef(err, "parse server map version %q", raw)
	}
	return version, nil
}

// BumpVersion 递增版本号并返回新值.
func (s *RedisVersionStore) BumpVersion(ctx context.Context) (int64, error) {
	return s.cli.Incr(ctx, s.key).Result()
}
