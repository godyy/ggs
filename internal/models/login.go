package models

// UserInfo 用户信息
type UserInfo struct {
	UID string `json:"uid"` // 用户UID
}

// TokenInfo 令牌信息
type TokenInfo struct {
	UID         string `json:"uid"`          // 用户UID
	AccountID   int64  `json:"account_id"`   // 账号ID
	CharacterID int64  `json:"character_id"` // 角色ID
	ServerID    int64  `json:"server_id"`    // 服务器ID(逻辑服)
	HostId      int64  `json:"host_id"`      // 物理服ID(由登录服务按映射解析)
	// todo 其它
}
