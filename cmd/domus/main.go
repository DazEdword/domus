package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dazedword/domus/internal/cli"
	"github.com/dazedword/domus/internal/ui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := cli.Execute(ctx, buildVersion())
	if err != nil {
		render := ui.New(ui.Settings{}, os.Stderr, nil, ui.ColorEnvFrom(os.Getenv))
		render.Error(err.Error())
		os.Exit(1)
	}
}
