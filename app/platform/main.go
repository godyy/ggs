package main

import (
	"github.com/godyy/ggs/app/platform/internal/app"
	_ "github.com/godyy/ggs/app/platform/internal/handlers"
	"github.com/godyy/ggskit/utils"
)

func main() {
	if err := app.Start(); err != nil {
		panic(err)
	}
	utils.ListenShutdown()
	app.Stop()
}
