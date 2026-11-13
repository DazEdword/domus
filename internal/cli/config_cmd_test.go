package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func xdgConfigFile(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "akalule", "config.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	return path
}

func TestConfigInitCreatesDocumentedDefaults(t *testing.T) {
	path := xdgConfigFile(t)

	out, err := run(t, "", "config", "init")
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Wrote "+path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "env: dev")
	assert.Contains(t, string(data), "# Fallback environment for checkouts")
	require.NoError(t, config.NewStore().Validate(path))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm(), "user config must not be world-readable")
}

func TestConfigInitNeverClobbers(t *testing.T) {
	path := xdgConfigFile(t)
	require.NoError(t, os.WriteFile(path, []byte("theme: dark\n"), 0o600))

	out, err := run(t, "", "config", "init")
	require.NoError(t, err) // existing file is a clean no-op, not an error
	assert.Contains(t, out, "already exists")

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "theme: dark\n", string(data), "init must not touch an existing file")

	// --force is the declared escape hatch and says so out loud.
	out, err = run(t, "", "config", "init", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "WARN: Overwriting")
	data, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "env: dev")
}

func TestConfigHelpListsEverySchemaKey(t *testing.T) {
	out, err := run(t, "", "config", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "USER CONFIG FILE KEYS")
	assert.Contains(t, out, "precedence is flag > environment variable > file")

	// The reflection contract: whatever fields the struct grows, the help
	// already documents them. This test can never go stale.
	for _, typ := range []reflect.Type{reflect.TypeOf(config.Config{})} {
		for i := 0; i < typ.NumField(); i++ {
			key := strings.ToLower(typ.Field(i).Name)
			if tag := typ.Field(i).Tag.Get("yaml"); tag != "" {
				key = strings.Split(tag, ",")[0]
			}
			assert.Contains(t, out, "  "+key, "help must document the %q key", key)
		}
	}
}

func TestConfigEditRunsEditorAndValidates(t *testing.T) {
	path := xdgConfigFile(t)
	t.Setenv("VISUAL", "")

	editor := filepath.Join(t.TempDir(), "editor.sh")
	require.NoError(t, os.WriteFile(editor,
		[]byte("#!/bin/sh\nprintf 'theme: dark\\n' > \"$1\"\n"), 0o755))
	t.Setenv("EDITOR", editor)

	// Missing file: edit bootstraps defaults first, then opens the editor.
	out, err := run(t, "", "config", "edit")
	require.NoError(t, err)
	assert.Contains(t, out, "Created "+path)
	assert.Contains(t, out, "OK: Saved "+path)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "theme: dark")

	// An unknown key saved from the editor fails loudly.
	bad := filepath.Join(t.TempDir(), "bad-editor.sh")
	require.NoError(t, os.WriteFile(bad,
		[]byte("#!/bin/sh\nprintf 'nonsense: 1\\n' > \"$1\"\n"), 0o755))
	t.Setenv("EDITOR", bad)

	_, err = run(t, "", "config", "edit")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is invalid")
}

func TestConfigRemoveAsksFirst(t *testing.T) {
	path := xdgConfigFile(t)
	_, err := run(t, "", "config", "init")
	require.NoError(t, err)

	out, err := run(t, "n\n", "config", "remove")
	require.NoError(t, err)
	assert.Contains(t, out, "WARN: Aborted.")
	assert.FileExists(t, path)

	out, err = run(t, "y\n", "config", "remove")
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Removed "+path)
	assert.NoFileExists(t, path)

	// A second removal has nothing to do — note, not error, no prompt.
	out, err = run(t, "", "config", "remove", "-y")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to remove")
}

// TestInitCreatesUserConfigFirst pins the phase-4 contract: the very first
// act of `akalule init` is creating the CLI config — before the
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
