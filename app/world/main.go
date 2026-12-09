package main

import (
	"github.com/godyy/ggs/app/world/internal/app"
	"github.com/godyy/ggskit/utils"

	_ "github.com/godyy/ggs/app/world/internal"
)

func main() {
	if err := app.Start(); err != nil {
		panic(err)
	}
	utils.ListenShutdown()
	app.Stop()
}
