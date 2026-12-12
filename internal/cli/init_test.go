package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/project"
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
	assert.Contains(t, out.String(), "domus onboard")
	assert.Contains(t, out.String(), "domus status")
	assert.Contains(t, out.String(), "domuscloud.cc/docs", "the handoff always leaves a trail to the guides")
	assert.NotContains(t, out.String(), "domus env generate --all",
		"init hands off to the checklist owners, it does not derive one")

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

// TestUserConfigIsCLISelfManagement pins the root-level contract: consuming
// verbs ensure their settings home before running, so init never executes a
// config step of its own — and the commands that manage or report on the
// file (`config`, `status`, `onboard`) must still observe its true absence.
func TestUserConfigIsCLISelfManagement(t *testing.T) {
	path := testConfigFile(t)
	dir := t.TempDir()

	out, err := run(t, "", "--config", path, "init", "--dir", dir)
	require.NoError(t, err)
	assert.Contains(t, out, "Created CLI config: "+path)
	assert.FileExists(t, path)
	require.NoError(t, config.NewStore().Validate(path))

	fresh := testConfigFile(t)
	out, err = run(t, "", "--config", fresh, "config", "remove", "-y")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to remove")
	assert.NoFileExists(t, fresh, "config verbs must not seed the file they manage")
}
