package httpproto

type CharacterTransferReq struct {
	CharacterID  int64 `json:"character_id"`   // 角色ID
	FromServerID int64 `json:"from_server_id"` // 源逻辑服ID
	ToServerID   int64 `json:"to_server_id"`   // 目标逻辑服ID
}

type CharacterTransferResp struct{}
