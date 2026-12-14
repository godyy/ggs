package consts

import "time"

// 网络连接相关常量.
const (
	// ReadWriteTimeout 数据包读 / 写超时.
	ReadWriteTimeout = 60 * time.Second

	// HeartbeatInterval 客户端心跳发送间隔.
	HeartbeatInterval = 30 * time.Second

	// HeartbeatTimeout 心跳超时, 超过该时长未收到心跳视为连接失活.
	HeartbeatTimeout = 45 * time.Second
)
