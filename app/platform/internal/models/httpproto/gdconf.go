package httpproto

// GDConfVersionsReq 查询 gdconf 版本请求.
type GDConfVersionsReq struct{}

// GDConfVersionsResp 查询 gdconf 版本响应.
// gdconf 版本库命名为 gdconf_<版本>, 此处返回可用版本列表.
type GDConfVersionsResp struct {
	Versions []string `json:"versions"` // 可用 gdconf 版本(按名称升序)
}
