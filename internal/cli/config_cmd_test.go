// The command surface of `domus config`: what cobra owns — help assembly,
// receipt wording, argument arity, confirmation prompts, terminal gates,
// and the end-to-end wiring from flags/env to the services. The contracts
// these commands enforce (the documented file, the clobber policy,
// edit's seed-validate round trip, value parsing and merge) are pinned at
// their source in internal/config; what is asserted here is only what the
// command says and how it exits. Where a test spot-checks file contents it
// does so as wiring proof — that the command reached the real path — not
// as a second home for the store's tests.

package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func xdgConfigFile(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "domus", "config.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	return path
}

func TestConfigInitReceiptsFreshFile(t *testing.T) {
	path := xdgConfigFile(t)

	out, err := run(t, "", "config", "init")
	require.NoError(t, err)
	assert.Contains(t, out, "OK: Wrote "+path)
	assert.Contains(t, out, "domus config edit")

	// Wiring proof only: the documented-file contract is userconfig_test's.
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "env: dev")
}

func TestConfigInitRendersClobberGuidance(t *testing.T) {
	path := xdgConfigFile(t)
	require.NoError(t, os.WriteFile(path, []byte("theme: dark\n"), 0o600))

	// An existing file is a clean no-op, said out loud, never an error;
	// --force announces the loss before it happens. The policy itself —
	// untouched vs replaced — is pinned by config.Store.Init tests.
	out, err := run(t, "", "config", "init")
	require.NoError(t, err)
	assert.Contains(t, out, "already exists")
	assert.Contains(t, out, "Left untouched")

	out, err = run(t, "", "config", "init", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "WARN: Overwriting")
	assert.Contains(t, out, "OK: Wrote "+path)
}

func TestConfigHelpListsEverySchemaKey(t *testing.T) {
	out, err := run(t, "", "config", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "USER CONFIG FILE KEYS")
	assert.Contains(t, out, "precedence is flag > environment variable > file")

	// The reflection contract reaches the rendered help: whatever fields
	// the struct grows, `domus config --help` already documents them.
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

// TestConfigEditRunsEditorAndValidates is the one round trip deliberately
// driven end to end: $EDITOR through internal/editor into the store's
// Edit use case and back to the receipts. Every other seam along that
// path (seed, open, validate, resolve) is faked in its own package's
// tests; this pins that the real wires connect, including a loud exit when
// the saved file is invalid.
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

	// The confirmation ceremony is command-layer by design (services take
	// no approval parameters — see internal/console), so this is the
	// remove flow's home test.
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
