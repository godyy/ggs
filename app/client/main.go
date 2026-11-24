package main

import (
	"github.com/godyy/ggs/app/client/internal/conf"
	"github.com/godyy/ggs/app/client/internal/mode"
	_ "github.com/godyy/ggs/app/client/internal/mode/client"
	_ "github.com/godyy/ggs/app/client/internal/mode/robot"
	"github.com/godyy/ggs/internal/base/logger"
	"github.com/godyy/ggskit/base/flags"
	baselogger "github.com/godyy/ggskit/base/logger"
	"github.com/godyy/ggskit/utils"
	"github.com/godyy/glog"
)

func main() {
	// 解析 flags
	flags.Parse()

	// 初始化 logger
	logger.Init(&logger.Config{
		Config: baselogger.Config{
			Level:       glog.DebugLevel,
			Caller:      true,
			Development: true,
			EnableStd:   true,
		},
		FrameworkLevel: glog.DebugLevel,
	})

	mode := mode.CreateMode(conf.Mode)
	mode.Start()
	flags.Reset()
	utils.ListenShutdown()
	mode.Stop()
}
