//go:build mage

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	charmlog "charm.land/log/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
)

// Paths is an alias for the single project-layout source of truth; the mage
// targets must not carry their own copy of the directory contract.
type Paths = project.Paths

// Development-time output styles, auto-detected from the terminal background;
// operational tooling uses the renderer in internal/ui (domus CLI), which
// additionally honors the theme config.
var (
	uiStyles     = ui.DetectStyles()
	headerStyle  = uiStyles.Header
	infoStyle    = uiStyles.Info
	successStyle = uiStyles.Success
	warnStyle    = uiStyles.Warn
)

var logger = charmlog.New(os.Stdout)

var styledErr = colorprofile.NewWriter(os.Stderr, os.Environ())

func print(v ...any) { _, _ = fmt.Fprint(styledErr, v...) }

func println(v ...any) { _, _ = fmt.Fprintln(styledErr, v...) }

func GetPaths(root string) Paths {
	if root == "" {
		_, file, _, ok := runtime.Caller(0)
		if !ok {
			logger.Fatal("failed to resolve source location")
		}
		root = filepath.Dir(filepath.Dir(file))
	}
	return project.At(root)
}

// repoRoot is the tooling repo root (the directory holding magefiles/).
func repoRoot() string { return GetPaths("").ProjectRoot }

// staticDeployDir returns the embedded payload's mirror of the deploy/
// layout (internal/assets/static/deploy). After the instance split this is
// where the tool-owned static deploy files live: Ansible trees, entrypoint
// scripts, backup hooks. Generated files (compose, .env) exist only in
// instances, rendered from templates/ at `domus env generate` time.
func staticDeployDir() string {
	return filepath.Join(repoRoot(), "internal", "assets", "static", "deploy")
}
