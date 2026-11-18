package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
)

func copySample(t *testing.T) string {
	t.Helper()
	repo, err := filepath.Abs("../..")
	require.NoError(t, err)
	sample, err := os.ReadFile(filepath.Join(repo, "project.sample.yaml"))
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, project.MarkerRelPath), sample, 0o644))
	return dir
}

// TestInitWithoutTerminalPrintsHandEditInstructions pins the interactive-only
// contract: piped or test-injected streams never reach the huh wizard (which
// would fail on raw-mode input) and instead print the manual setup path —
// without touching project.yaml.
func TestInitWithoutTerminalPrintsHandEditInstructions(t *testing.T) {
	dir := copySample(t)
	before, err := os.ReadFile(filepath.Join(dir, project.MarkerRelPath))
	require.NoError(t, err)

	var out bytes.Buffer
	err = ExecuteWithArgs(context.Background(), []string{"init", "--dir", dir},
		strings.NewReader("2\ncloud.test\n"), &out)
	require.NoError(t, err) // the instruction path is a soft exit, never an ERROR

	assert.Contains(t, out.String(), "interactive terminal")
	assert.Contains(t, out.String(), "by hand")
	assert.Contains(t, out.String(), "domus env generate --all")

	after, err := os.ReadFile(filepath.Join(dir, project.MarkerRelPath))
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "no-tty init must write nothing")
}

// TestInitOutsideCheckoutStillGatesOnTerminal proves the gate runs before
// path resolution could seed defaults: even with nothing to onboard, a
// scripted caller gets instructions, not a half-started wizard.
func TestInitOutsideCheckoutStillGatesOnTerminal(t *testing.T) {
	dir := t.TempDir() // no project.yaml anywhere

	var out bytes.Buffer
	err := ExecuteWithArgs(context.Background(), []string{"init", "--dir", dir},
		strings.NewReader(""), &out)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "interactive terminal")

	_, statErr := os.Stat(filepath.Join(dir, project.MarkerRelPath))
	assert.True(t, os.IsNotExist(statErr), "no-tty init must write nothing")
}

func TestWizardOptionsPlainRendererSelectsAccessible(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.render = ui.NewPlain(io.Discard, nil)

	opts := root.wizardOptions()
	assert.True(t, opts.Accessible)
	assert.Equal(t, forms.Palette{}, opts.Palette, "accessible mode must carry no colors")
}

func TestWizardOptionsStyledCarriesRendererPalette(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.cfg.Set("theme", "light")
	root.render = ui.NewStyledWithStyles(io.Discard, nil, ui.StylesFor("light", false))

	opts := root.wizardOptions()
	assert.False(t, opts.Accessible)
	assert.Equal(t, forms.Palette{
		Header: "#0B6E99", Info: "#0E7C9E", Success: "#1E8A45",
		Warn: "#8A6D00", Error: "#C21E2E", Dim: "#526080",
	}, opts.Palette)
}

func TestWizardOptionsAutoLeavesPaletteToForms(t *testing.T) {
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.cfg.Set("theme", "auto")
	root.render = ui.NewStyledWithStyles(io.Discard, nil, ui.StylesFor("dark", true))

	// Empty palette: forms paints from huh's live terminal-background
	// detection. The v1 COLORFGBG guess must not pre-bake this choice.
	assert.Equal(t, forms.Options{}, root.wizardOptions())
}

// TestInitCreatesUserConfigFirst pins the phase-4 contract: the very first
// act of `domus init` is creating the CLI config — before the
// interactive-terminal gate, so even a scripted no-tty run leaves the
// settings home ready for later runs.
func TestInitCreatesUserConfigFirst(t *testing.T) {
	path := xdgConfigFile(t)
	dir := t.TempDir()

	out, err := run(t, "", "init", "--dir", dir)
	require.NoError(t, err)
	assert.Contains(t, out, "Created CLI config: "+path)
	assert.FileExists(t, path)
	require.NoError(t, config.NewStore().Validate(path))
}
