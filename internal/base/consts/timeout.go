package consts

import "time"

// 通用默认时长常量.
const (
	// DefaultTimeout 默认操作超时(DB / RPC 等通用场景).
	DefaultTimeout = 5 * time.Second

	// ShutdownTimeout HTTP 服务优雅停机超时.
	ShutdownTimeout = 30 * time.Second
)
