package cli

import (
	"os"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigSetKeyCreatesDocumentedFile(t *testing.T) {
	path := xdgConfigFile(t)

	out, err := run(t, "", "config", "set", "theme", "dark")
	require.NoError(t, err)
	assert.Contains(t, out, `OK: Set theme to "dark"`)
	assert.Contains(t, out, "Wrote "+path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "theme: dark")
	assert.Contains(t, string(data), "env: dev", "unset keys land on the documented defaults")
	assert.Contains(t, string(data), "# Color theme for styled output")
	require.NoError(t, config.NewStore().Validate(path))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
}

func TestConfigSetKeyPreservesStoredSettings(t *testing.T) {
	path := xdgConfigFile(t)
	require.NoError(t, os.WriteFile(path,
		[]byte("theme: dark\nplain: true\n"), 0o600))

	_, err := run(t, "", "config", "set", "env", "prod")
	require.NoError(t, err)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "env: prod")
	assert.Contains(t, content, "theme: dark")
	assert.Contains(t, content, "plain: true",
		"a single-key edit rewrites the whole file with every other value kept")
	assert.NotContains(t, content, "projects:",
		"the retired workspace key never comes back")
}

func TestConfigSetKeyValidation(t *testing.T) {
	xdgConfigFile(t)

	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"unknown key", []string{"color", "blue"}, `unknown config key "color"`},
		{"retired projects key", []string{"projects", "/x dev"}, `unknown config key "projects"`},
		{"theme outside the enum", []string{"theme", "neon"}, "theme must be one of light, dark, auto"},
		{"junk bool", []string{"plain", "maybe"}, "plain must be true or false"},
		{"empty value", []string{"env", ""}, "a value is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := run(t, "", append([]string{"config", "set"}, tc.args...)...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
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
	assert.Contains(t, out, "akalule config set <key> <value>")
	assert.Contains(t, out, "akalule config edit")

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
