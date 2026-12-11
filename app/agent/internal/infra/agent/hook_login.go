package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/godyy/gactor"
	"github.com/godyy/ggs/app/agent/internal"
	"github.com/godyy/ggs/app/agent/internal/app"
	"github.com/godyy/ggs/app/agent/internal/base/log"
	"github.com/godyy/ggs/internal/base/consts"
	pbc2s "github.com/godyy/ggs/internal/infra/actor/protocol/pb/c2s"
	pbcommon "github.com/godyy/ggs/internal/infra/actor/protocol/pb/common"
	"github.com/godyy/ggs/internal/models"
	"github.com/godyy/ggs/internal/utils"
	authjwt "github.com/godyy/ggskit/base/auth/jwt"
	codecc2s "github.com/godyy/ggskit/base/codec/c2s"
	"github.com/godyy/ggskit/base/db/redis"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

const (
	loginLockExpiry     = 10 * time.Second
	loginLockRetryDelay = 500 * time.Millisecond
)

var loginLockOpts = &redis.DLockOpts{
	Expiry:     loginLockExpiry,
	RetryDelay: loginLockRetryDelay,
}

// getLoginLock 获取登录锁.
func getLoginLock(uid string) *redis.DLock {
	return redis.NewDLock(app.RedisClient(), utils.LoginLockKey(uid), "", loginLockOpts)
}

// handleLoginReq 处理登录请求.
func handleLoginReq(a *Agent, p []byte, msg proto.Message) {
	var (
		playerId  int64
		serverId  int64
		sessionId uint32
		seq       = codecc2s.HeadGetSeq(p)
	)

	req := msg.(*pbc2s.LoginReq)

	// 校验协议版本, 不匹配则拒绝登录并断开.
	if req.ProtocolVersion != consts.ProtocolVersion {
		a.infoFields("protocol version mismatch",
			zap.Uint32("clientVersion", req.ProtocolVersion),
			zap.Uint32("serverVersion", consts.ProtocolVersion))
		a.sendRespMessage(seq, &pbcommon.Error{Code: pbcommon.ErrCode_ECProtocolVersionMismatch})
		a.Stop(pbc2s.DisconnectPush_ProtocolVersionMismatch)
		return
	}

	// 解析token
	lt, errcode := parseLoginToken(a, req.Token)
	if errcode != pbcommon.ErrCode_ECSuccess {
		a.sendRespMessage(seq, &pbcommon.Error{Code: errcode})
		a.Stop(pbc2s.DisconnectPush_Unknown)
		return
	}
	tokenInfo := lt.info
	playerId = tokenInfo.CharacterID
	serverId = tokenInfo.ServerID
	// 物理服ID: 由登录服务按映射解析并写入 token; 旧 token 缺省时退回逻辑服ID(恒等映射).
	hostId := tokenInfo.HostId
	if hostId <= 0 {
		hostId = serverId
	}

	// 创建 context.
	ctx, cancel := context.WithTimeout(context.Background(), loginLockExpiry)
	defer cancel()

	// token 防重放: 同一 jti 只能使用一次.
	// jtiConsumed 标记 token 是否已成功消费(建立 Player 连接); 中途失败则释放 jti 允许重试.
	jtiConsumed := false
	if app.Config().Security.EnableJtiReplayProtection && lt.jti != "" {
		ok, err := consumeJti(ctx, lt.jti, lt.exp)
		if err != nil {
			// Redis 异常时降级放行, 不阻塞登录.
			a.errorFields("consume jti failed, degrade to allow", log.FldUid(tokenInfo.UID), log.FldError(err))
		} else if !ok {
			a.infoFields("token replay detected", log.FldUid(tokenInfo.UID), zap.String("jti", lt.jti))
			a.sendRespMessage(seq, &pbcommon.Error{Code: pbcommon.ErrCode_ECInvalidToken})
			a.Stop(pbc2s.DisconnectPush_Unknown)
			return
		}
		defer func() {
			if !jtiConsumed {
				releaseJti(context.Background(), lt.jti)
			}
		}()
	}

	// 获取登录锁.
	lock := getLoginLock(tokenInfo.UID)

	// 登录锁加锁.
	if err := lock.Lock(ctx); err != nil {
		// 加锁超时.
		a.errorFields("login lock timeout", log.FldUid(tokenInfo.UID))
		a.Stop(pbc2s.DisconnectPush_LoginTimeout)
		return
	}
	defer func() {
		lock.Unlock(ctx)
	}()

	// 停止当前的anothor
	if anothor := internal.GetAgent(playerId); anothor != nil {
		internal.DelAgent(anothor)
		anothor.Stop(pbc2s.DisconnectPush_AnotherLogin)
	}

	// 获取玩家 Actor 位置信息, 并按需更新节点信息.
	playerLocation, err := getPlayerLocation(playerId)
	if err != nil && !errors.Is(err, gactor.ErrActorNotExists) {
		a.errorFields("get player location failed", log.FldUid(tokenInfo.UID), log.FldPlayerId(playerId), log.FldError(err))
		a.Stop(pbc2s.DisconnectPush_SystemError)
		return
	}
	if errors.Is(err, gactor.ErrActorNotExists) || !checkLocation(playerLocation) {
		// 选择节点(按物理服).
		nodeID, err := pickReadyWorker(hostId, playerId)
		if err != nil {
			a.errorFields("pick player worker failed", log.FldUid(tokenInfo.UID), log.FldServerId(serverId), log.FldHostId(hostId), log.FldPlayerId(playerId), log.FldError(err))
			a.Stop(pbc2s.DisconnectPush_SystemError)
			return
		}

		a.infoFields("pick player worker", log.FldUid(tokenInfo.UID), log.FldServerId(serverId), log.FldHostId(hostId), log.FldPlayerId(playerId), log.FldNodeId(nodeID))

		// 更新节点信息.
		if err := updatePlayerLocation(playerId, nodeID); err != nil {
			a.errorFields("update player location failed", log.FldUid(tokenInfo.UID), log.FldPlayerId(playerId), log.FldError(err))
			a.Stop(pbc2s.DisconnectPush_SystemError)
			return
		}
	}

	// 连接 player Actor
	sessionId = genSessionId()
	if err := connect2Player(playerId, sessionId); err != nil {
		a.errorFields("connect player actor failed", log.FldUid(tokenInfo.UID), log.FldPlayerId(playerId), log.FldError(err))
		a.Stop(pbc2s.DisconnectPush_SystemError)
		return
	}

	// 已建立 Player 连接, token 视为已消费, 不再释放 jti.
	jtiConsumed = true

	// 更新 agent
	a.playerId = playerId
	a.sessionId = sessionId
	internal.AddAgent(a)

	// 编码并发送登录游戏请求.
	if err := a.forwardReq2Player(seq, &pbc2s.LoginCharacterReq{
		Uid:       tokenInfo.UID,
		AccountId: tokenInfo.AccountID,
	}); err != nil {
		a.errorFields("forward login game request failed", log.FldUid(tokenInfo.UID), log.FldPlayerId(playerId), log.FldError(err))
		internal.DelAgent(a)
		a.Stop(pbc2s.DisconnectPush_SystemError)
		return
	}
}

// loginToken 登录令牌解析结果.
type loginToken struct {
	info *models.TokenInfo // 令牌信息
	jti  string            // JWT ID, 用于防重放
	exp  int64             // 过期时间(unix 秒)
}

// parseLoginToken 解析登录令牌.
func parseLoginToken(a *Agent, token string) (*loginToken, pbcommon.ErrCode) {
	lt, err := doParseLoginToken(tokenKey, app.Env().Stage(), token)
	if err != nil {
		a.infoFields("parse token failed", zap.String("token", token), zap.NamedError("error", err))
		return nil, pbcommon.ErrCode_ECInvalidToken
	}
	return lt, pbcommon.ErrCode_ECSuccess
}

// doParseLoginToken 执行令牌解析的核心逻辑, 不依赖 Agent 与 app 包.
// 提取为纯函数便于单元测试与 fuzz 测试.
// tokenKey: JWT 验签公钥; stage: 环境标识, 用于校验 issuer; token: 待解析的 JWT.
func doParseLoginToken(tokenKey any, stage string, token string) (*loginToken, error) {
	// 解析 token (签名校验由 ParseToken 内部完成).
	claims, err := authjwt.ParseToken(tokenKey, token)
	if err != nil {
		return nil, err
	}

	// 验证 issuer 必须与当前环境一致.
	if !claims.VerifyIssuer(stage, true) {
		return nil, errors.New("invalid issuer")
	}

	// 解析 subject 为 TokenInfo.
	ti := &models.TokenInfo{}
	sub, _ := authjwt.GetSub(claims)
	if err := json.Unmarshal([]byte(sub), ti); err != nil {
		return nil, err
	}

	// 提取 jti 与 exp, 用于防重放.
	lt := &loginToken{info: ti}
	if jti, ok := claims["jti"].(string); ok {
		lt.jti = jti
	}
	if exp, ok := claims["exp"].(float64); ok {
		lt.exp = int64(exp)
	}

	return lt, nil
}

// consumeJti 以 SETNX 方式标记 jti 已使用, 防止 token 重放.
// 返回 true 表示首次消费成功, false 表示已被使用(重放).
// TTL 取 token 剩余有效期, 到期自动清理.
func consumeJti(ctx context.Context, jti string, exp int64) (bool, error) {
	ttl := time.Until(time.Unix(exp, 0))
	if ttl <= 0 {
		// token 已过期, 无需防重放(签名校验已拒绝过期 token, 这里兜底).
		return true, nil
	}
	key := consts.TokenJtiKeyPrefix + jti
	res := app.RedisClient().SetNX(ctx, key, "1", ttl)
	if err := res.Err(); err != nil {
		return false, err
	}
	return res.Val(), nil
}

// releaseJti 释放已标记的 jti, 登录失败时调用以允许重试.
func releaseJti(ctx context.Context, jti string) {
	if jti == "" {
		return
	}
	key := consts.TokenJtiKeyPrefix + jti
	app.RedisClient().Del(ctx, key)
}

// handleLoginGameResp 处理登录游戏响应.
func handleLoginGameResp(a *Agent, p []byte, msg proto.Message) {
	seq := codecc2s.HeadGetSeq(p)
	resp := msg.(*pbc2s.LoginCharacterResp)
	_ = resp

	// 发送登录响应.
	if err := a.sendRespMessage(seq, &pbc2s.LoginResp{
		Character: resp,
	}); err != nil {
		a.errorFields("send login response failed", log.FldError(err))
		a.Stop(pbc2s.DisconnectPush_SystemError)
		return
	}
}
