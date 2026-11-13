//go:build mage

package main

import (
	"os"
	"path/filepath"
	"runtime"

	charmlog "github.com/charmbracelet/log"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/ui"
)

// Paths is an alias for the single project-layout source of truth; the mage
// targets must not carry their own copy of the directory contract.
type Paths = project.Paths

// Development-time output styles, auto-detected from the terminal background;
// operational tooling uses the renderer in internal/ui (akalule CLI), which
// additionally honors the theme config.
var (
	uiStyles     = ui.DetectStyles()
	headerStyle  = uiStyles.Header
	infoStyle    = uiStyles.Info
	successStyle = uiStyles.Success
	warnStyle    = uiStyles.Warn
)

var logger = charmlog.New(os.Stdout)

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
