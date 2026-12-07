package gdconfutils

import "github.com/godyy/ggs/internal/base/consts"

// DBName 由 gdconf 版本号组装版本数据库名称, 库名 = 前缀 + 版本.
func DBName(version string) string {
	return consts.GdConfDBPrefix + version
}
