package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/internal/infra/actor"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	pkgerrors "github.com/pkg/errors"
)

var (
	// ErrCharacterOnline 角色在线, 不允许转服.
	ErrCharacterOnline = errors.New("character is online")
	// ErrCharacterServerMismatch 角色归属与请求的源逻辑服不一致.
	ErrCharacterServerMismatch = errors.New("character server id mismatch")
)

// playerActorUID 组装玩家 Actor 唯一ID.
func playerActorUID(characterID int64) gactor.ActorUID {
	return gactor.ActorUID{
		Category: actor.CategoryPlayer.ActorCategory(),
		ID:       characterID,
	}
}

// characterTransferStore 角色归属读写.
type characterTransferStore interface {
	// GetCharacter 读取角色.
	GetCharacter(ctx context.Context, characterID int64) (*mongomodels.Character, error)
	// UpdateCharacterServerID 条件更新角色归属, 仅当当前归属为 fromServerID 时更新为 toServerID, 返回是否更新.
	UpdateCharacterServerID(ctx context.Context, characterID, fromServerID, toServerID int64) (bool, error)
}

// playerDataCopier 玩家数据跨库复制.
type playerDataCopier interface {
	// CopyPlayer 将玩家数据从源逻辑服库复制到目标逻辑服库.
	CopyPlayer(ctx context.Context, fromServerID, toServerID, playerID int64) error
}

// playerServerStore 玩家稳定归属存储.
type playerServerStore interface {
	// SetActorServer 设置玩家稳定归属的逻辑服.
	SetActorServer(uid gactor.ActorUID, serverID int64) error
}

// actorLocationLookup 玩家运行时位置查询.
type actorLocationLookup interface {
	// GetActorLocation 获取 Actor 位置, 未注册时返回 gactor.ErrActorNotExists.
	GetActorLocation(uid gactor.ActorUID) (gactor.ActorLocation, error)
}

// accountStore 账号信息读取.
type accountStore interface {
	// GetAccountByID 根据账号ID读取账号, 用于解析登录锁 key 所需的 UID.
	GetAccountByID(ctx context.Context, accountID int64) (*mongomodels.Account, error)
}

// loginLock 登录互斥锁.
// 与 agent 登录握手 / login 签发 token 共用同一把 per-UID 锁, 保证转服期间角色归属不被并发登录变更.
type loginLock interface {
	// Acquire 获取指定账号(UID)的登录锁, 返回释放函数.
	Acquire(ctx context.Context, uid string) (release func(), err error)
}

// characterTransfer 角色离线转服编排.
// 离线转服 = 登录锁互斥 + 玩家数据跨库复制 + 稳定归属转移 + 角色归属更新, 不依赖 gactor 逐 Actor 迁移.
type characterTransfer struct {
	characters  characterTransferStore
	playerData  playerDataCopier
	serverStore playerServerStore
	locations   actorLocationLookup
	accounts    accountStore
	loginLock   loginLock
}

func newCharacterTransfer(characters characterTransferStore, playerData playerDataCopier, serverStore playerServerStore, locations actorLocationLookup, accounts accountStore, loginLock loginLock) *characterTransfer {
	return &characterTransfer{
		characters:  characters,
		playerData:  playerData,
		serverStore: serverStore,
		locations:   locations,
		accounts:    accounts,
		loginLock:   loginLock,
	}
}

// transfer 执行角色离线转服.
// 步骤: 校验 -> 读取角色 -> 获取登录锁 -> 校验离线 -> 复制玩家数据 -> 转移稳定归属 -> 更新角色归属.
// 幂等: 角色已归属目标逻辑服时, 仅校正稳定归属后返回.
func (t *characterTransfer) transfer(ctx context.Context, characterID, fromServerID, toServerID int64) error {
	if characterID <= 0 {
		return errors.New("character id must be greater than 0")
	}
	if fromServerID <= 0 || toServerID <= 0 {
		return errors.New("server id must be greater than 0")
	}
	if fromServerID == toServerID {
		return errors.New("from server id and to server id must be different")
	}

	character, err := t.characters.GetCharacter(ctx, characterID)
	if err != nil {
		return pkgerrors.WithMessage(err, "get character")
	}

	// 幂等: 已归属目标逻辑服, 仅校正稳定归属.
	if character.ServerID == toServerID {
		if err := t.serverStore.SetActorServer(playerActorUID(characterID), toServerID); err != nil {
			return pkgerrors.WithMessage(err, "set actor server")
		}
		return nil
	}
	if character.ServerID != fromServerID {
		return pkgerrors.WithMessagef(ErrCharacterServerMismatch, "character %d belongs to server %d", characterID, character.ServerID)
	}

	// 解析账号UID, 获取登录锁: 与登录握手 / token 签发互斥, 避免转服期间玩家并发上线导致数据错位.
	account, err := t.accounts.GetAccountByID(ctx, character.AccountID)
	if err != nil {
		return pkgerrors.WithMessage(err, "get account")
	}
	release, err := t.loginLock.Acquire(ctx, account.UID)
	if err != nil {
		return pkgerrors.WithMessage(err, "acquire login lock")
	}
	defer release()

	// 持锁后校验离线: 与登录握手 / token 签发互斥, 覆盖「读取角色 ~ 加锁」之间玩家上线的窗口;
	// 持锁期间玩家无法上线, 保证后续复制 / 归属变更不被并发登录打断.
	if err := t.ensureOffline(characterID); err != nil {
		return err
	}

	// 1. 复制玩家数据到目标逻辑服库(幂等 upsert).
	if err := t.playerData.CopyPlayer(ctx, fromServerID, toServerID, characterID); err != nil {
		return pkgerrors.WithMessage(err, "copy player data")
	}

	// 2. 转移玩家稳定归属(此后 game 侧按目标逻辑服库加载数据).
	if err := t.serverStore.SetActorServer(playerActorUID(characterID), toServerID); err != nil {
		return pkgerrors.WithMessage(err, "set actor server")
	}

	// 3. 更新角色归属(乐观: 仅当仍为源逻辑服时更新, 否则视为并发变更).
	updated, err := t.characters.UpdateCharacterServerID(ctx, characterID, fromServerID, toServerID)
	if err != nil {
		return pkgerrors.WithMessage(err, "update character server id")
	}
	if !updated {
		return pkgerrors.WithMessagef(ErrCharacterServerMismatch, "character %d server id changed concurrently", characterID)
	}

	return nil
}

// ensureOffline 校验角色当前离线(无有效运行时位置).
func (t *characterTransfer) ensureOffline(characterID int64) error {
	location, err := t.locations.GetActorLocation(playerActorUID(characterID))
	if err != nil {
		if errors.Is(err, gactor.ErrActorNotExists) {
			return nil
		}
		return pkgerrors.WithMessage(err, "get actor location")
	}
	if location.NodeId != "" && (location.ExpireAt <= 0 || location.ExpireAt > time.Now().Unix()) {
		return ErrCharacterOnline
	}
	return nil
}
