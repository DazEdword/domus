// The command surface of `domus config set`: how the store's key/value
// operation is reached and reported through cobra. The operation itself —
// normalisation, merge-preserves-others, documented bootstrap, every
// validation message — is pinned by internal/config's set_test.go; these
// tests only prove the command routes to it and speaks its outcome.

package cli

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigSetKeyReportsTheEdit(t *testing.T) {
	path := xdgConfigFile(t)

	out, err := run(t, "", "config", "set", "theme", "dark")
	require.NoError(t, err)
	assert.Contains(t, out, `OK: Set theme to "dark"`)
	assert.Contains(t, out, "Wrote "+path)

	// Wiring proof only: that the receipt names the file actually written.
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "theme: dark")
}

func TestConfigSetKeyErrorPropagates(t *testing.T) {
	xdgConfigFile(t)

	// One representative (the parse table lives in set_test.go): a store
	// rejection must exit the command non-zero, not render as success.
	_, err := run(t, "", "config", "set", "color", "blue")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown config key "color"`)
}

func TestConfigSetSingleArgFails(t *testing.T) {
	xdgConfigFile(t)

	_, err := run(t, "", "config", "set", "theme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both a key and a value")
}

// TestConfigSetWizardNeedsTerminal pins the interactive-only contract,
// identical to init's: piped or test-injected streams never reach the huh
// forms, and the command points at the scripted paths instead.
func TestConfigSetWizardNeedsTerminal(t *testing.T) {
	path := xdgConfigFile(t)

	out, err := run(t, "\n\n\n\ny\n", "config", "set")
	require.NoError(t, err) // the instruction path is a soft exit, never an ERROR
	assert.Contains(t, out, "interactive terminal")
	assert.Contains(t, out, "domus config set <key> <value>")
	assert.Contains(t, out, "domus config edit")

	assert.NoFileExists(t, path, "no-tty config set must write nothing")
}

func TestConfigSetDocumentedInHelp(t *testing.T) {
	out, err := run(t, "", "config", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "set")
	assert.Contains(t, out, "wizard")            // the whole-file interactive mode is advertised
	assert.Contains(t, out, "one key at a time") // the single-key mode is advertised

	out, err = run(t, "", "config", "set", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "USER CONFIG FILE KEYS")
}
