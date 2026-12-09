package handlers

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/godyy/ggs/app/platform/internal/app"
	"github.com/godyy/ggs/app/platform/internal/infra/repo"
	"github.com/godyy/ggs/app/platform/internal/models/httpproto"
	"github.com/godyy/ggs/internal/base/consts"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggs/internal/utils"
	"github.com/godyy/ggs/internal/utils/ginutils"
	"github.com/godyy/ggskit/base/db/redis"
	pkgerrors "github.com/pkg/errors"
)

const (
	// transferLoginLockExpiry 转服登录锁过期时间.
	transferLoginLockExpiry = 10 * time.Second
	// transferLoginLockRetryDelay 转服登录锁获取失败后的重试间隔.
	transferLoginLockRetryDelay = 500 * time.Millisecond
)

var transferLoginLockOpts = &redis.DLockOpts{
	Expiry:     transferLoginLockExpiry,
	RetryDelay: transferLoginLockRetryDelay,
}

type characterHandler struct{}

func init() {
	reigsterHandler(&characterHandler{})
}

// groupPath 返回路由组路径.
func (s *characterHandler) groupPath() string {
	return "/character"
}

// setupRoutes 配置路由.
func (s *characterHandler) setupRoutes(root *gin.RouterGroup, version string) {
	group := root.Group(s.groupPath())
	{
		group.POST("/transfer", ginutils.WrapHandlerJsonJson(s.handleCharacterTransfer))
	}
}

// handleCharacterTransfer 将离线角色从一个逻辑服转服到另一个逻辑服.
func (s *characterHandler) handleCharacterTransfer(c *gin.Context, req *httpproto.CharacterTransferReq, resp *httpproto.CharacterTransferResp) error {
	transfer := newCharacterTransfer(
		repo.Character,
		repo.Player,
		app.ActorServerStore(),
		app.ActorRegistry(),
		repo.Account,
		newRedisLoginLock(app.RedisClient()),
	)
	if err := transfer.transfer(c, req.CharacterID, req.FromServerID, req.ToServerID); err != nil {
		return pkgerrors.WithMessage(err, "transfer character")
	}
	return nil
}

// redisLoginLock 基于 Redis 的 per-UID 登录锁.
// 与 agent 登录握手 / login 签发 token 共用同一把锁(utils.LoginLockKey), 三者互斥.
type redisLoginLock struct {
	cli  redis.Client
	opts *redis.DLockOpts
}

func newRedisLoginLock(cli redis.Client) *redisLoginLock {
	return &redisLoginLock{cli: cli, opts: transferLoginLockOpts}
}

// Acquire 获取登录锁, 并在持锁期间后台续租, 返回释放函数.
func (l *redisLoginLock) Acquire(ctx context.Context, uid string) (func(), error) {
	lock := redis.NewDLock(l.cli, utils.LoginLockKey(uid), "", l.opts)

	lctx, cancel := context.WithTimeout(ctx, consts.DefaultTimeout)
	defer cancel()
	if err := lock.Lock(lctx); err != nil {
		return nil, pkgerrors.WithMessage(err, "lock login")
	}

	// 后台续租: 避免跨库复制耗时超过锁过期时间导致登录锁提前失效.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(l.opts.Expiry / 3)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				rctx, rcancel := context.WithTimeout(context.Background(), consts.DefaultTimeout)
				if err := lock.Refresh(rctx); err != nil {
					logger.Get().Warnf("refresh transfer login lock failed, uid: %s, %v", uid, err)
				}
				rcancel()
			}
		}
	}()

	return func() {
		close(stop)
		<-done
		uctx, ucancel := context.WithTimeout(context.Background(), consts.DefaultTimeout)
		defer ucancel()
		if err := lock.Unlock(uctx); err != nil {
			logger.Get().Warnf("unlock transfer login lock failed, uid: %s, %v", uid, err)
		}
	}, nil
}
