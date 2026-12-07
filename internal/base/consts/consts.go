package consts

import "time"

const (
	DefaultTimeout = 5 * time.Second

	ShutdownTimeout = 30 * time.Second
)

// GdConfDBPrefix gdconf 版本数据库前缀, 版本库命名为 gdconf_<版本>.
const GdConfDBPrefix = "gdconf_"
