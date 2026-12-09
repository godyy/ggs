package handlers

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/godyy/gactor"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
)

// transferRecorder 记录各步骤调用顺序.
type transferRecorder struct {
	steps []string
}

func (r *transferRecorder) add(step string) {
	r.steps = append(r.steps, step)
}

type fakeCharacterStore struct {
	character  *mongomodels.Character
	getErr     error
	updated    bool
	updateErr  error
	updateArgs []int64
	rec        *transferRecorder
}

func (f *fakeCharacterStore) GetCharacter(ctx context.Context, characterID int64) (*mongomodels.Character, error) {
	f.rec.add("get")
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.character, nil
}

func (f *fakeCharacterStore) UpdateCharacterServerID(ctx context.Context, characterID, fromServerID, toServerID int64) (bool, error) {
	f.rec.add("update")
	f.updateArgs = []int64{characterID, fromServerID, toServerID}
	return f.updated, f.updateErr
}

type fakePlayerData struct {
	copied bool
	err    error
	args   []int64
	rec    *transferRecorder
}

func (f *fakePlayerData) CopyPlayer(ctx context.Context, fromServerID, toServerID, playerID int64) error {
	f.rec.add("copy")
	f.copied = true
	f.args = []int64{fromServerID, toServerID, playerID}
	return f.err
}

type fakePlayerServerStore struct {
	serverID int64
	err      error
	rec      *transferRecorder
}

func (f *fakePlayerServerStore) SetActorServer(uid gactor.ActorUID, serverID int64) error {
	f.rec.add("set")
	f.serverID = serverID
	return f.err
}

type fakeLocationLookup struct {
	location gactor.ActorLocation
	err      error
	rec      *transferRecorder
}

func (f *fakeLocationLookup) GetActorLocation(uid gactor.ActorUID) (gactor.ActorLocation, error) {
	f.rec.add("locate")
	return f.location, f.err
}

type fakeAccountStore struct {
	uid string
	err error
}

func (f *fakeAccountStore) GetAccountByID(ctx context.Context, accountID int64) (*mongomodels.Account, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &mongomodels.Account{ID: accountID, UID: f.uid}, nil
}

type fakeLoginLock struct {
	acquireErr error
	uid        string
	acquired   bool
	released   bool
}

func (f *fakeLoginLock) Acquire(ctx context.Context, uid string) (func(), error) {
	if f.acquireErr != nil {
		return nil, f.acquireErr
	}
	f.acquired = true
	f.uid = uid
	return func() { f.released = true }, nil
}

// newTestTransfer 组装带 fakes 的转服器.
func newTestTransfer(t *testing.T, character *mongomodels.Character, location gactor.ActorLocation, locErr error) (*characterTransfer, *transferRecorder, *fakeCharacterStore, *fakePlayerData, *fakePlayerServerStore, *fakeLoginLock) {
	t.Helper()
	rec := &transferRecorder{}
	characters := &fakeCharacterStore{character: character, updated: true, rec: rec}
	playerData := &fakePlayerData{rec: rec}
	serverStore := &fakePlayerServerStore{rec: rec}
	locations := &fakeLocationLookup{location: location, err: locErr, rec: rec}
	accounts := &fakeAccountStore{uid: "uid-1"}
	loginLock := &fakeLoginLock{}
	transfer := newCharacterTransfer(characters, playerData, serverStore, locations, accounts, loginLock)
	return transfer, rec, characters, playerData, serverStore, loginLock
}

func TestCharacterTransferValidation(t *testing.T) {
	tests := []struct {
		name                  string
		characterID, from, to int64
	}{
		{name: "character id invalid", characterID: 0, from: 1, to: 2},
		{name: "from server invalid", characterID: 10, from: 0, to: 2},
		{name: "to server invalid", characterID: 10, from: 1, to: 0},
		{name: "same server", characterID: 10, from: 1, to: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transfer, rec, _, playerData, _, _ := newTestTransfer(t, &mongomodels.Character{ID: tt.characterID, ServerID: tt.from}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
			if err := transfer.transfer(context.Background(), tt.characterID, tt.from, tt.to); err == nil {
				t.Fatal("expected an error")
			}
			if len(rec.steps) != 0 || playerData.copied {
				t.Fatalf("validation failure must not touch dependencies: %v", rec.steps)
			}
		})
	}
}

func TestCharacterTransferGetError(t *testing.T) {
	wantErr := errors.New("mongo down")
	transfer, _, characters, playerData, _, _ := newTestTransfer(t, nil, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	characters.getErr = wantErr
	if err := transfer.transfer(context.Background(), 10, 1, 2); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v; want %v", err, wantErr)
	}
	if playerData.copied {
		t.Fatal("must not copy player data when character load fails")
	}
}

func TestCharacterTransferServerMismatch(t *testing.T) {
	transfer, _, _, playerData, _, _ := newTestTransfer(t, &mongomodels.Character{ID: 10, ServerID: 3}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	err := transfer.transfer(context.Background(), 10, 1, 2)
	if !errors.Is(err, ErrCharacterServerMismatch) {
		t.Fatalf("error = %v; want %v", err, ErrCharacterServerMismatch)
	}
	if playerData.copied {
		t.Fatal("must not copy player data on server mismatch")
	}
}

func TestCharacterTransferOnline(t *testing.T) {
	// 有效运行时位置(无过期时间)视为在线: 持锁后校验离线应拒绝.
	transfer, _, _, playerData, serverStore, loginLock := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1},
		gactor.ActorLocation{NodeId: "game-worker/w1", ExpireAt: 0}, nil)
	err := transfer.transfer(context.Background(), 10, 1, 2)
	if !errors.Is(err, ErrCharacterOnline) {
		t.Fatalf("error = %v; want %v", err, ErrCharacterOnline)
	}
	if playerData.copied || serverStore.serverID != 0 {
		t.Fatal("must not transfer an online character")
	}
	// 在线角色也要先持锁(与登录握手互斥)并在返回时释放.
	if !loginLock.acquired || !loginLock.released {
		t.Fatalf("login lock acquired = %v, released = %v; want true, true", loginLock.acquired, loginLock.released)
	}
}

func TestCharacterTransferLoginLockError(t *testing.T) {
	// 获取登录锁失败(如超时)时必须中止, 不得复制数据或变更归属.
	wantErr := errors.New("lock timeout")
	transfer, rec, _, playerData, serverStore, loginLock := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	loginLock.acquireErr = wantErr
	err := transfer.transfer(context.Background(), 10, 1, 2)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v; want %v", err, wantErr)
	}
	if got, want := rec.steps, []string{"get"}; !equalSteps(got, want) {
		t.Fatalf("steps = %v; want %v", got, want)
	}
	if playerData.copied || serverStore.serverID != 0 {
		t.Fatal("must not copy data or set actor server when lock fails")
	}
}

func TestCharacterTransferLocationError(t *testing.T) {
	wantErr := errors.New("redis down")
	transfer, _, _, playerData, _, _ := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1}, gactor.ActorLocation{}, wantErr)
	err := transfer.transfer(context.Background(), 10, 1, 2)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v; want %v", err, wantErr)
	}
	if playerData.copied {
		t.Fatal("must not copy player data when location lookup fails")
	}
}

func TestCharacterTransferSuccess(t *testing.T) {
	transfer, rec, _, playerData, serverStore, loginLock := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1},
		gactor.ActorLocation{NodeId: "game-worker/w1", ExpireAt: time.Now().Unix() - 1}, nil)
	if err := transfer.transfer(context.Background(), 10, 1, 2); err != nil {
		t.Fatalf("transfer failed: %v", err)
	}
	if got, want := rec.steps, []string{"get", "locate", "copy", "set", "update"}; !equalSteps(got, want) {
		t.Fatalf("steps = %v; want %v", got, want)
	}
	if want := []int64{1, 2, 10}; !equalInt64s(playerData.args, want) {
		t.Fatalf("copy args = %v; want %v", playerData.args, want)
	}
	if serverStore.serverID != 2 {
		t.Fatalf("actor server = %d; want 2", serverStore.serverID)
	}
	// 转服全程持登录锁, 结束后释放.
	if !loginLock.acquired || loginLock.uid != "uid-1" || !loginLock.released {
		t.Fatalf("login lock acquired = %v, uid = %q, released = %v; want true, uid-1, true", loginLock.acquired, loginLock.uid, loginLock.released)
	}
}

func TestCharacterTransferIdempotent(t *testing.T) {
	// 已归属目标逻辑服: 仅校正稳定归属, 不复制、不更新角色.
	transfer, rec, characters, playerData, serverStore, loginLock := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 2}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	if err := transfer.transfer(context.Background(), 10, 1, 2); err != nil {
		t.Fatalf("transfer failed: %v", err)
	}
	if got, want := rec.steps, []string{"get", "set"}; !equalSteps(got, want) {
		t.Fatalf("steps = %v; want %v", got, want)
	}
	if playerData.copied || len(characters.updateArgs) != 0 {
		t.Fatal("idempotent transfer must not copy data or update character")
	}
	if serverStore.serverID != 2 {
		t.Fatalf("actor server = %d; want 2", serverStore.serverID)
	}
	// 幂等路径无需复制数据, 不应获取登录锁.
	if loginLock.acquired {
		t.Fatal("idempotent transfer must not acquire login lock")
	}
}

func TestCharacterTransferCopyError(t *testing.T) {
	wantErr := errors.New("copy failed")
	transfer, rec, _, playerData, serverStore, _ := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	playerData.err = wantErr
	if err := transfer.transfer(context.Background(), 10, 1, 2); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v; want %v", err, wantErr)
	}
	if got, want := rec.steps, []string{"get", "locate", "copy"}; !equalSteps(got, want) {
		t.Fatalf("steps = %v; want %v", got, want)
	}
	if serverStore.serverID != 0 {
		t.Fatal("must not set actor server when copy fails")
	}
}

func TestCharacterTransferUpdateNotMatched(t *testing.T) {
	// 数据已复制、归属已转移, 但角色归属被并发变更 -> 返回错误.
	transfer, rec, characters, _, _, _ := newTestTransfer(t,
		&mongomodels.Character{ID: 10, ServerID: 1}, gactor.ActorLocation{}, gactor.ErrActorNotExists)
	characters.updated = false
	err := transfer.transfer(context.Background(), 10, 1, 2)
	if !errors.Is(err, ErrCharacterServerMismatch) {
		t.Fatalf("error = %v; want %v", err, ErrCharacterServerMismatch)
	}
	if got, want := rec.steps, []string{"get", "locate", "copy", "set", "update"}; !equalSteps(got, want) {
		t.Fatalf("steps = %v; want %v", got, want)
	}
}

func equalSteps(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalInt64s(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
