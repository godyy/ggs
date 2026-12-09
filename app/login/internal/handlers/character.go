package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/login/httpproto"
	"github.com/godyy/ggs/app/login/internal/app"
	"github.com/godyy/ggs/app/login/internal/base/consts"
	"github.com/godyy/ggs/app/login/internal/base/errs"
	"github.com/godyy/ggs/app/login/internal/infra/repo"
	"github.com/godyy/ggs/app/login/internal/utils/ginutils"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/infra/actor"
	mongomodels "github.com/godyy/ggs/internal/infra/mongo/models"
	"github.com/godyy/ggs/internal/models"
	"github.com/godyy/ggs/internal/utils"
	cginutils "github.com/godyy/ggs/internal/utils/ginutils"
	authjwt "github.com/godyy/ggskit/base/auth/jwt"
	"github.com/godyy/ggskit/base/db/redis"
	"github.com/godyy/ggskit/utils/ctxutils"
	pkgerrors "github.com/pkg/errors"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type characterHandler struct {
	onceLoadSignKey sync.Once
	signKey         any
}

func init() {
	reigsterHandler(&characterHandler{})
}

// groupPath 返回路由组路径.
func (h *characterHandler) groupPath() string {
	return "/character"
}

// setupRoutes 配置路由.
func (h *characterHandler) setupRoutes(root *gin.RouterGroup, version string) {
	group := root.Group(h.groupPath())
	{
		group.GET("/list", cginutils.WrapHandlerQueryJson(h.handleCharacterList))
		group.POST("/create", cginutils.WrapHandlerJsonJson(h.handleCharacterCreate))
		group.POST("/login", cginutils.WrapHandlerJsonJson(h.handleCharacterLogin))
	}
}

func (h *characterHandler) handleCharacterList(c *gin.Context, req *httpproto.GetCharacterListReq, resp *httpproto.GetCharacterListResp) error {
	// 获取账号信息
	accountInfo := ginutils.GetAccountInfo(c)

	// 查询角色列表
	ctx := c.Request.Context()
	characters, err := repo.Character.GetAllCharactersByAccountID(ctx, accountInfo.AccountID)
	if err != nil {
		return errs.InernalErrorWithErr(err)
	}

	resp.CharacterList = make([]httpproto.CharacterInfo, len(characters))
	for i, character := range characters {
		resp.CharacterList[i] = httpproto.CharacterInfo{
			ID:       character.ID,
			Name:     character.Name,
			ServerID: character.ServerID,
		}
	}

	return nil
}

// handleCharacterCreate 创建角色处理器.
func (h *characterHandler) handleCharacterCreate(c *gin.Context, req *httpproto.CreateCharacterReq, resp *httpproto.CreateCharacterResp) error {
	// 检查服务器是否有效
	if err := h.checkServerAvailable(req.ServerID); err != nil {
		return err
	}

	// 获取账号信息
	accountInfo := ginutils.GetAccountInfo(c)

	// 分布式加锁
	dlock, err := h.lockAccountCharacters(accountInfo.AccountID)
	if err != nil {
		logger.Get().Errorf("handler [CreateCharacter], lock failed, %v", err)
		return errs.ErrCodeInternalError
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), consts.DefaultTimeout)
		defer cancel()
		if err := dlock.Unlock(ctx); err != nil {
			logger.Get().Errorf("handler [CreateCharacter], unlock failed, %v", err)
		}
	}()

	// 检查创建限制条件
	if err := h.checkCreateCharacter(c, req); err != nil {
		return err
	}

	// 刷新分布式锁
	if err := h.refreshAccountCharactersLock(dlock); err != nil {
		logger.Get().Errorf("handler [CreateCharacter], refresh lock after check, %v", err)
		return errs.ErrCodeInternalError
	}

	// 创建角色
	if err := h.createCharacter(c, req, resp); err != nil {
		return err
	}

	logger.Get().Infof("handler [CreateCharacter], create character success, accountID: %d, characterID: %d, serverID: %d", accountInfo.AccountID, resp.CharacterID, req.ServerID)

	return nil
}

// handleCharacterLogin 角色登录处理器.
func (h *characterHandler) handleCharacterLogin(c *gin.Context, req *httpproto.CharacterLoginReq, resp *httpproto.CharacterLoginResp) error {
	account := ginutils.GetAccountInfo(c)

	// 分布式加锁: 与 agent 登录握手 / platform 离线转服共用同一把 per-UID 锁.
	// 避免转服期间签发基于旧归属(ServerID/HostId)的 token.
	lock, err := h.lockLogin(account.User.UID)
	if err != nil {
		logger.Get().Errorf("handler [CharacterLogin], lock failed, %v", err)
		return errs.ErrCodeInternalError
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), consts.DefaultTimeout)
		defer cancel()
		if err := lock.Unlock(ctx); err != nil {
			logger.Get().Errorf("handler [CharacterLogin], unlock failed, %v", err)
		}
	}()

	// 获取角色
	character, err := h.getCharacter(req.CharacterID)
	if err != nil {
		return err
	}

	// 检查角色是否有效
	if character.AccountID != account.AccountID {
		return errs.ErrCodeCharacterNotExist
	}

	// todo 检查服务器状态.

	// todo 其它检查

	// 解析角色的物理服归属(逻辑服->物理服 映射), 供网关选点使用.
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	hostID, ok, err := app.ServerMap().ServerHost(ctx, character.ServerID)
	cancel()
	if err != nil {
		logger.Get().Errorf("handler [CharacterLogin], resolve server host failed, %v", err)
		return errs.ErrCodeInternalError
	}
	if !ok {
		logger.Get().Errorf("handler [CharacterLogin], server host not mapped, serverID: %d", character.ServerID)
		return errs.ErrCodeServerUnavailable
	}

	// 生成登录网关令牌
	tokenInfo := &models.TokenInfo{
		UID:         account.User.UID,
		AccountID:   account.AccountID,
		CharacterID: req.CharacterID,
		ServerID:    character.ServerID,
		HostId:      hostID,
	}
	token, err := h.genLoginAgentToken(tokenInfo)
	if err != nil {
		logger.Get().Errorf("handler [CharacterLogin], gen login agent token failed, %v", err)
		return errs.ErrCodeInternalError
	}
	resp.Token = token

	logger.Get().Infof("handler [CharacterLogin], login character success, accountID: %d, characterID: %d, serverID: %d", account.AccountID, req.CharacterID, character.ServerID)

	return nil
}

// checkServerAvailable 检查服务器是否可用.
func (h *characterHandler) checkServerAvailable(serverID int64) error {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	server, err := repo.Server.GetServer(ctx, serverID)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return errs.ErrCodeServerUnavailable
		}
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "query server"))
	}

	// todo
	_ = server
	return nil
}

// lockLogin 分布式锁定账号登录.
// 与 agent 登录握手 / platform 离线转服共用同一把 per-UID 锁(utils.LoginLockKey).
func (h *characterHandler) lockLogin(uid string) (*redis.DLock, error) {
	lock := redis.NewDLock(app.RedisClient(), utils.LoginLockKey(uid), "", &redis.DLockOpts{
		Expiry:     10 * time.Second,
		RetryDelay: 500 * time.Millisecond,
	})

	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	if err := lock.Lock(ctx); err != nil {
		return nil, err
	}

	return lock, nil
}

// lockAccountCharacters 分布式锁定账号下的角色.
func (h *characterHandler) lockAccountCharacters(accountId int64) (*redis.DLock, error) {
	lock := redis.NewDLock(app.RedisClient(), fmt.Sprintf("account_characters_lock:%d", accountId), "", &redis.DLockOpts{
		Expiry:     10 * time.Second,
		RetryDelay: 200 * time.Millisecond,
	})

	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	if err := lock.Lock(ctx); err != nil {
		return nil, err
	}

	return lock, nil
}

// refreshAccountCharactersLock 刷新账号角色分布式锁
func (h *characterHandler) refreshAccountCharactersLock(lock *redis.DLock) error {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	if err := lock.Refresh(ctx); err != nil {
		return err
	}
	return nil
}

// checkCreateCharacter 检查创建角色条件
func (h *characterHandler) checkCreateCharacter(c *gin.Context, req *httpproto.CreateCharacterReq) error {
	accountInfo := ginutils.GetAccountInfo(c)

	// 检查角色数量
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout*2)
	defer cancel()
	total, err := repo.Character.GetCharacterCountByAccountID(ctx, accountInfo.AccountID)
	if err != nil {
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "get character count of account"))
	}
	if total >= consts.MaxCharacterCountPerAccount {
		return errs.ErrCodeCharacterCountLimited
	}
	serverCount, err := repo.Character.GetCharacterCountByAccounIDServerID(ctx, accountInfo.AccountID, req.ServerID)
	if err != nil {
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "get character count of account server"))
	}
	if serverCount >= consts.MaxCharacterCountPerServer {
		return errs.ErrCodeServerCharacterCountLimited
	}

	return nil
}

// createCharacter 创建角色逻辑.
func (h *characterHandler) createCharacter(c *gin.Context, req *httpproto.CreateCharacterReq, resp *httpproto.CreateCharacterResp) error {
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)

	accountInfo := ginutils.GetAccountInfo(c)

	// 生成角色ID
	ctx, cancel = ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	characterID, err := repo.IDGenerator.GenCharacterID(ctx)
	if err != nil {
		cancel()
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "gen character id"))
	}
	cancel()

	// 创建角色
	ctx, cancel = ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	character := &mongomodels.Character{
		ID:        characterID,
		AccountID: accountInfo.AccountID,
		ServerID:  req.ServerID,
	}
	err = repo.Character.CreateCharacter(ctx, character)
	if err != nil {
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "create character"))
	}

	// 设置角色服务器.
	if err := app.ActorServerStore().SetActorServer(gactor.ActorUID{
		Category: actor.CategoryPlayer.ActorCategory(),
		ID:       characterID,
	}, req.ServerID); err != nil {
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "set actor server"))
	}

	resp.CharacterID = characterID
	return nil
}

// getCharacter 获取角色.
func (h *characterHandler) getCharacter(characterId int64) (*mongomodels.Character, error) {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	character, err := repo.Character.GetCharacter(ctx, characterId)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, errs.ErrCodeCharacterNotExist
		}
		return nil, errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "get character"))
	}
	return character, nil
}

// checkCharacterAvailable 检查角色是否有效.
func (h *characterHandler) checkCharacterAvailable(accountId int64, characterId int64) error {
	ctx, cancel := ctxutils.WithTimeout(context.Background(), consts.DefaultTimeout)
	defer cancel()
	character, err := repo.Character.GetCharacter(ctx, characterId)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return errs.ErrCodeCharacterNotExist
		}
		return errs.InernalErrorWithErr(pkgerrors.WithMessage(err, "get character"))
	}
	if character.AccountID != accountId {
		return errs.ErrCodeCharacterNotExist
	}
	return nil
}

// genLoginAgentToken 生成登录agent所需的token.
func (h *characterHandler) genLoginAgentToken(tokenInfo *models.TokenInfo) (string, error) {
	sub, err := json.Marshal(tokenInfo)
	if err != nil {
		return "", err
	}

	token, err := authjwt.SignToken(h.getSignKey(), app.Env().Stage(), string(sub), time.Minute*5, time.Now())
	if err != nil {
		return "", err
	}

	return token, nil
}

// getSignKey 获取签名key.
// 利用once支持并发获取.
func (h *characterHandler) getSignKey() any {
	h.onceLoadSignKey.Do(func() {
		priKey, err := authjwt.LoadPrivKey(app.Config().SignKeyPath)
		if err != nil {
			logger.Get().Errorf("load sign key, %v", err)
			return
		}
		h.signKey = priKey
	})

	return h.signKey
}
