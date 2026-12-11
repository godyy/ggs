package httpproto

type ServerCreateReq struct {
	ID   int64  `json:"id"`   // 服务器ID
	Name string `json:"name"` // 服务器名称
}

// ServerInfo 服务器信息.
type ServerInfo struct {
	ID     int64  `json:"id"`      // 服务器ID(逻辑服)
	Name   string `json:"name"`    // 服务器名称
	NodeId string `json:"node_id"` // 服务器所在节点ID
	HostId int64  `json:"host_id"` // 物理服ID
}

// ServerListReq 分页获取服务器列表请求.
type ServerListReq struct {
	Page     int32 `form:"page"`      // 页码, 从1开始
	PageSize int32 `form:"page_size"` // 每页数量
}

// ServerListResp 分页获取服务器列表响应.
type ServerListResp struct {
	Total    int64        `json:"total"`     // 服务器总数
	Page     int32        `json:"page"`      // 当前页码
	PageSize int32        `json:"page_size"` // 每页数量
	Servers  []ServerInfo `json:"servers"`   // 当前页服务器列表
}

type ServerSetHostReq struct {
	ID     int64 `json:"id"`      // 逻辑服ID
	HostId int64 `json:"host_id"` // 物理服ID
}

type ServerMigrateHostReq struct {
	FromHostId int64 `json:"from_host_id"` // 源物理服ID
	ToHostId   int64 `json:"to_host_id"`   // 目标物理服ID
}

type ServerMigrateHostResp struct {
	Affected int64 `json:"affected"` // 受影响(改归属)的逻辑服数量
}

type ServerReloadGDConfReq struct {
	AllServers bool     `json:"all_servers"` // 是否重载所有服务器配置
	ServerIds  []int64  `json:"server_ids"`  // 服务器ID列表
	Version    string   `json:"version"`     // 目标gdconf版本, 为空时重载当前版本
	All        bool     `json:"all"`         // 是否加载所有配置
	Tables     []string `json:"tables"`      // 要加载的配置表
}

type ServerReloadFailed struct {
	ServerId int64  `json:"server_id"` // 服务器ID
	Error    string `json:"error"`     // 错误信息
}

type ServerReloadGDConfResp struct {
	Success      bool                 `json:"success"`       // 是否成功
	ServerFailed []ServerReloadFailed `json:"server_failed"` // 失败的服务器ID列表
}
