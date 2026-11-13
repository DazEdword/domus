package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dazedword/akalule-cloud/internal/cli"
	"github.com/dazedword/akalule-cloud/internal/ui"
)

// Injected via -ldflags at build time (see .goreleaser.yaml).
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := cli.Execute(ctx, cli.VersionInfo{Version: version, Commit: commit, Date: date})
	if err != nil {
		render := ui.New(nil, os.Stderr, nil)
		render.Error(err.Error())
		os.Exit(1)
	}
}
