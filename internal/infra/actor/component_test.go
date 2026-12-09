package actor

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// fakeServerHost 内存版 逻辑服->物理服 映射, 用于测试 resolveHost.
type fakeServerHost struct {
	hosts map[int64]int64
	err   error
}

func (f *fakeServerHost) ServerHost(ctx context.Context, logicalServerID int64) (int64, bool, error) {
	if f.err != nil {
		return 0, false, f.err
	}
	hostID, ok := f.hosts[logicalServerID]
	return hostID, ok, nil
}

// TestResolveHost_NilResolverIdentity 未配置解析器时按恒等映射.
func TestResolveHost_NilResolverIdentity(t *testing.T) {
	hostID, ok, err := resolveHost(nil, 101)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(101), hostID)
}

// TestResolveHost_Mapped 命中映射时返回物理服ID(多个逻辑服可映射到同一物理服).
func TestResolveHost_Mapped(t *testing.T) {
	r := &fakeServerHost{hosts: map[int64]int64{101: 1, 102: 1}}

	hostID, ok, err := resolveHost(r, 101)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(1), hostID)

	hostID, ok, err = resolveHost(r, 102)
	assert.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, int64(1), hostID)
}

// TestResolveHost_NotMapped 无映射时 ok=false.
func TestResolveHost_NotMapped(t *testing.T) {
	r := &fakeServerHost{hosts: map[int64]int64{}}
	hostID, ok, err := resolveHost(r, 999)
	assert.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, int64(0), hostID)
}

// TestResolveHost_Error 解析出错时透传错误.
func TestResolveHost_Error(t *testing.T) {
	r := &fakeServerHost{err: errors.New("boom")}
	_, ok, err := resolveHost(r, 101)
	assert.Error(t, err)
	assert.False(t, ok)
}
