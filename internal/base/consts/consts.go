package consts

import "time"

const (
	DefaultTimeout = 5 * time.Second

	ShutdownTimeout = 30 * time.Second
)

// 世界(全局)服务相关常量.
const (
	// WorldServerID 世界服务的固定逻辑服ID.
	// 世界服务为全局单例, 其节点名与 WorldChatMgr Actor ID 均由此推导(见 internal/infra/actor/component.go).
	WorldServerID int64 = 1

	// WorldChatRoomID 世界聊天室保留ID.
	// 客户端以此ID识别世界聊天频道; 取远离 game 侧房间ID(CHAT 群聊室从1递增)的保留值, 避免冲突.
	WorldChatRoomID int64 = 1 << 32

	// WorldDBName 世界服务私有 MongoDB 库名(承载世界聊天室等全局数据).
	WorldDBName = "world"
)

// GdConfDBPrefix gdconf 版本数据库前缀, 版本库命名为 gdconf_<版本>.
const GdConfDBPrefix = "gdconf_"

// 登录锁相关常量.
const (
	// LoginLockKeyPrefix 登录锁 key 前缀.
	// agent 登录握手 / login 签发 token / platform 离线转服 共用同一把 per-UID 锁, 三者互斥.
	// key 组装见 internal/utils.LoginLockKey.
	LoginLockKeyPrefix = "agent_login_lock:"

	// TokenJtiKeyPrefix 登录令牌 jti 防重放 key 前缀.
	// agent 校验登录 token 时, 以 jti 为 key 写入 Redis(SETNX + TTL), 同一 token 只能使用一次.
	TokenJtiKeyPrefix = "token_jti:"
)

// 聊天防刷相关常量.
const (
	// ChatMsgMaxLen 单条聊天消息最大长度(字符数), 超限拒绝发送.
	ChatMsgMaxLen = 200

	// ChatMinInterval 两次发言最小间隔(秒), 防止刷屏.
	ChatMinInterval = 1

	// ChatRoomNameMaxRune 聊天室名称最大长度(字符数).
	ChatRoomNameMaxRune = 20
)

// 服务端权威校验相关常量.
const (
	// PlayerNameMinRune / PlayerNameMaxRune 玩家名称长度范围(字符数).
	PlayerNameMinRune = 1
	PlayerNameMaxRune = 20

	// ItemUseNumMax 单次使用道具的最大数量, 防止客户端传入异常大值.
	ItemUseNumMax int64 = 1000000
)
