package servermap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fakeLoader 内存版 Loader.
type fakeLoader struct {
	hosts     map[int64]int64
	loadCalls int
	err       error
}

func (f *fakeLoader) GetServerHosts(ctx context.Context) (map[int64]int64, error) {
	f.loadCalls++
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[int64]int64, len(f.hosts))
	for k, v := range f.hosts {
		out[k] = v
	}
	return out, nil
}

func (f *fakeLoader) SetServerHost(ctx context.Context, logicalID, hostID int64) error {
	if f.err != nil {
		return f.err
	}
	f.hosts[logicalID] = hostID
	return nil
}

func (f *fakeLoader) MigrateHost(ctx context.Context, fromHostID, toHostID int64) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	var affected int64
	for id, host := range f.hosts {
		// 恒等映射: hostId<=0 且 id 恰为 fromHostID 时也视为归属该物理服.
		if host == fromHostID || (host <= 0 && id == fromHostID) {
			f.hosts[id] = toHostID
			affected++
		}
	}
	return affected, nil
}

// fakeVersionStore 内存版 VersionStore.
type fakeVersionStore struct {
	version int64
	err     error
}

func (f *fakeVersionStore) Version(ctx context.Context) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.version, nil
}

func (f *fakeVersionStore) BumpVersion(ctx context.Context) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.version++
	return f.version, nil
}

func TestNewServerMap_Validation(t *testing.T) {
	_, err := NewServerMap(nil, &fakeVersionStore{})
	assert.Error(t, err)

	_, err = NewServerMap(&fakeLoader{}, nil)
	assert.Error(t, err)

	_, err = NewServerMap(&fakeLoader{}, &fakeVersionStore{})
	assert.NoError(t, err)
}

func TestServerMap_Resolve(t *testing.T) {
	ctx := context.Background()
	loader := &fakeLoader{hosts: map[int64]int64{1: 1, 2: 3}}
	sm, err := NewServerMap(loader, &fakeVersionStore{})
	assert.NoError(t, err)

	// 逻辑服 1 恒等映射到物理服 1.
	host, ok, err := sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(1), host)

	// 逻辑服 2 合服到物理服 3.
	host, ok, err = sm.ServerHost(ctx, 2)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(3), host)

	// 未登记的逻辑服.
	_, ok, err = sm.ServerHost(ctx, 99)
	assert.NoError(t, err)
	assert.False(t, ok)
}

func TestServerMap_CacheByVersion(t *testing.T) {
	ctx := context.Background()
	loader := &fakeLoader{hosts: map[int64]int64{1: 1, 2: 3}}
	version := &fakeVersionStore{}
	sm, err := NewServerMap(loader, version)
	assert.NoError(t, err)

	// 首次解析加载一次.
	_, _, err = sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.Equal(t, 1, loader.loadCalls)

	// 版本未变, 命中进程内缓存.
	host, ok, err := sm.ServerHost(ctx, 2)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(3), host)
	assert.Equal(t, 1, loader.loadCalls)

	// 其他节点变更映射并推进版本号, 本节点应重新加载.
	loader.hosts[2] = 5
	version.version = 1
	host, ok, err = sm.ServerHost(ctx, 2)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(5), host)
	assert.Equal(t, 2, loader.loadCalls)
}

func TestServerMap_SetServerHost(t *testing.T) {
	ctx := context.Background()
	loader := &fakeLoader{hosts: map[int64]int64{1: 1}}
	version := &fakeVersionStore{}
	sm, err := NewServerMap(loader, version)
	assert.NoError(t, err)

	// 预热缓存.
	_, _, err = sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.Equal(t, 1, loader.loadCalls)

	// 写入归属应落权威来源并推进版本号.
	assert.NoError(t, sm.SetServerHost(ctx, 1, 7))
	assert.Equal(t, int64(7), loader.hosts[1])
	assert.Equal(t, int64(1), version.version)

	// 本地缓存失效, 重新加载得到新归属.
	host, ok, err := sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(7), host)
	assert.Equal(t, 2, loader.loadCalls)
}

func TestServerMap_MigrateHost(t *testing.T) {
	ctx := context.Background()
	// 逻辑服 1、2 归属物理服 1; 逻辑服 3 已归属物理服 3.
	loader := &fakeLoader{hosts: map[int64]int64{1: 1, 2: 1, 3: 3}}
	version := &fakeVersionStore{}
	sm, err := NewServerMap(loader, version)
	assert.NoError(t, err)

	// 预热缓存.
	_, _, err = sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.Equal(t, 1, loader.loadCalls)

	// 物理服 1 整体搬迁到物理服 2: 命中 2 个逻辑服并推进版本号.
	affected, err := sm.MigrateHost(ctx, 1, 2)
	assert.NoError(t, err)
	assert.Equal(t, int64(2), affected)
	assert.Equal(t, int64(1), version.version)

	// 本地缓存失效, 逻辑服 1、2 解析到物理服 2, 逻辑服 3 不变.
	host, ok, err := sm.ServerHost(ctx, 1)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(2), host)

	host, ok, err = sm.ServerHost(ctx, 3)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(3), host)
}

func TestServerMap_MigrateHost_Validation(t *testing.T) {
	ctx := context.Background()
	loader := &fakeLoader{hosts: map[int64]int64{1: 1}}
	version := &fakeVersionStore{}
	sm, err := NewServerMap(loader, version)
	assert.NoError(t, err)

	_, err = sm.MigrateHost(ctx, 0, 2)
	assert.ErrorIs(t, err, ErrInvalidServerID)
	_, err = sm.MigrateHost(ctx, 1, 0)
	assert.ErrorIs(t, err, ErrInvalidServerID)

	// 同物理服搬迁为无操作, 不推进版本号.
	affected, err := sm.MigrateHost(ctx, 1, 1)
	assert.NoError(t, err)
	assert.Equal(t, int64(0), affected)
	assert.Equal(t, int64(0), version.version)
}

func TestServerMap_InvalidID(t *testing.T) {
	ctx := context.Background()
	sm, err := NewServerMap(&fakeLoader{hosts: map[int64]int64{}}, &fakeVersionStore{})
	assert.NoError(t, err)

	_, _, err = sm.ServerHost(ctx, 0)
	assert.ErrorIs(t, err, ErrInvalidServerID)

	assert.ErrorIs(t, sm.SetServerHost(ctx, 0, 1), ErrInvalidServerID)
	assert.ErrorIs(t, sm.SetServerHost(ctx, 1, 0), ErrInvalidServerID)
}

func TestServerMap_LoaderError(t *testing.T) {
	ctx := context.Background()
	loader := &fakeLoader{hosts: map[int64]int64{1: 1}, err: errors.New("boom")}
	sm, err := NewServerMap(loader, &fakeVersionStore{})
	assert.NoError(t, err)

	_, _, err = sm.ServerHost(ctx, 1)
	assert.Error(t, err)
}
