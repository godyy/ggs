package consts

// 登录 / 令牌相关常量.
const (
	// LoginLockKeyPrefix 登录锁 key 前缀.
	// agent 登录握手 / login 签发 token / platform 离线转服 共用同一把 per-UID 锁, 三者互斥.
	// key 组装见 internal/utils.LoginLockKey.
	LoginLockKeyPrefix = "agent_login_lock:"

	// TokenJtiKeyPrefix 登录令牌 jti 防重放 key 前缀.
	// agent 校验登录 token 时, 以 jti 为 key 写入 Redis(SETNX + TTL), 同一 token 只能使用一次.
	TokenJtiKeyPrefix = "token_jti:"
)
