package main

import (
	"github.com/godyy/ggs/app/game/internal/app"
	"github.com/godyy/ggskit/utils"

	_ "github.com/godyy/ggs/app/game/internal"
)

func main() {
	if err := app.Start(); err != nil {
		panic(err)
	}
	utils.ListenShutdown()
	app.Stop()
}
