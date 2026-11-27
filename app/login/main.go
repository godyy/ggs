package main

import (
	"github.com/godyy/ggs/app/login/internal/app"
	_ "github.com/godyy/ggs/app/login/internal/handlers"
	"github.com/godyy/ggskit/utils"
)

func main() {
	if err := app.Start(); err != nil {
		panic(err)
	}
	utils.ListenShutdown()
	app.Stop()
}
