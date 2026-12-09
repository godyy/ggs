package utils

import "github.com/godyy/ggs/internal/base/consts"

// LoginLockKey 组装 per-UID 登录锁 key.
// agent 登录握手 / login 签发 token / platform 离线转服 共用同一把锁, 三者互斥.
func LoginLockKey(uid string) string {
	return consts.LoginLockKeyPrefix + uid
}
