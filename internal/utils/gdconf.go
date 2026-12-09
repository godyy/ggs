package utils

import "github.com/godyy/ggs/internal/base/consts"

// GdConfDBName 由 gdconf 版本号组装版本数据库名称, 库名 = 前缀 + 版本.
func GdConfDBName(version string) string {
	return consts.GdConfDBPrefix + version
}
