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
