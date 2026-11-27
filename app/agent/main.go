package main

import (
	"github.com/godyy/ggs/app/agent/internal/app"
	_ "github.com/godyy/ggs/app/agent/internal/infra/agent"
	"github.com/godyy/ggskit/utils"
)

func main() {
	if err := app.Start(); err != nil {
		panic(err)
	}
	utils.ListenShutdown()
	app.Stop()
}
