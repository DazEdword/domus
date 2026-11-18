// The test home for everything config-related at the CLI edge, in two
// layers:
//
// Command surface — what cobra owns: help assembly, receipt wording,
// argument arity, confirmation prompts, terminal gates, and the one
// end-to-end round trip through the real editor. The contracts the
// commands enforce (the documented file, the clobber policy, edit's
// seed-validate flow, value parsing and merge) are pinned at their source
// in internal/config; what is asserted here is only what the command says
// and how it exits. Where a test spot-checks file contents it does so as
// wiring proof — that the command reached the real path.
//
// Wizard — the interactive full-file flow (config_wizard.go). The real
// store is deliberate there: the wizard's contract is that it writes (and
// refuses to write) the very file the config package renders.

package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
)

// xdgConfigFile points the CLI at a temp XDG home and returns the config
// path it will use.
func xdgConfigFile(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "domus", "config.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	return path
}

// --- command surface: init, help, edit, remove ---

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

// --- command surface: set (single key and the wizard entry) ---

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

// --- the interactive wizard itself (config_wizard.go) ---

// configTestPath is the config file the wizard writes in a temp home.
func configTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "config.yaml")
}

// runConfigAccessible drives the whole wizard through line prompts with
// scripted answers (one line per field, blanks keep the pre-filled value),
// which is how the flow is exercised without a TTY.
func runConfigAccessible(t *testing.T, path, script string) (*configWizardResult, error) {
	t.Helper()

	return runConfigWizard(context.Background(), config.NewStore(), path, forms.Options{
		Accessible: true,
		Input:      strings.NewReader(script),
		Output:     io.Discard,
	})
}

func TestConfigWizardWithoutFileWritesDocumentedDefaults(t *testing.T) {
	path := configTestPath(t)

	// Blank answers all the way: every prompt keeps the built-in default
	// it was pre-filled with, and the review is accepted with y.
	res, err := runConfigAccessible(t, path, "\n\n\ny\n")
	require.NoError(t, err)
	assert.Equal(t, path, res.Path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "env: dev")
	assert.Contains(t, content, "theme: auto")
	assert.Contains(t, content, "plain: false")
	assert.NotContains(t, content, "projects:",
		"workspace memory is not the config wizard's business")
	assert.Contains(t, content, "# Fallback environment for checkouts",
		"the wizard writes the same self-documenting file as config init")
	require.NoError(t, config.NewStore().Validate(path))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
}

func TestConfigWizardKeepsStoredValuesOnBlankAnswers(t *testing.T) {
	store := config.NewStore()
	path := configTestPath(t)
	require.NoError(t, store.Write(path, config.Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}))

	// CLI defaults group: env blank (keep prod), theme "1" (light), plain
	// blank (keep true). Review: y.
	_, err := runConfigAccessible(t, path, "\n1\n\ny\n")
	require.NoError(t, err)

	cfg, err := store.Read(path)
	require.NoError(t, err)
	assert.Equal(t, "prod", cfg.Env, "a blank line must keep the stored value")
	assert.Equal(t, "light", cfg.Theme)
	assert.Equal(t, true, cfg.Plain)
}

func TestConfigWizardDeclineWritesNothing(t *testing.T) {
	store := config.NewStore()
	path := configTestPath(t)
	require.NoError(t, store.Write(path, config.Config{Env: "prod", Theme: "dark"}))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	_, err = runConfigAccessible(t, path, "\n\n\nn\n")
	require.ErrorIs(t, err, forms.ErrAborted)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "declining the review must leave the file untouched")
}

func TestConfigWizardCancelledContextAbortsBeforeAnyForm(t *testing.T) {
	path := configTestPath(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := runConfigWizard(ctx, config.NewStore(), path, forms.Options{Accessible: true, Output: io.Discard})
	require.ErrorIs(t, err, forms.ErrAborted)
	assert.Nil(t, res)
	assert.NoFileExists(t, path)
}

func TestConfigSummaryCoversEveryKey(t *testing.T) {
	cfg := config.Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}
	got := configSummary(cfg, true, "/x/config.yaml")
	assert.Contains(t, got, "based on:   the existing config.yaml")
	// The reflection contract, same shape as the help test: whatever
	// fields the struct grows, the review already shows them with their
	// values. Padding is the summary loop's business, so the value is
	// matched loosely after its key.
	v := reflect.ValueOf(cfg)
	for _, f := range config.Schema() {
		assert.Regexp(t, f.Key+":\\s+"+regexp.QuoteMeta(fmt.Sprint(v.FieldByName(f.Name))), got)
	}
	assert.Contains(t, got, "workspaces.yaml",
		"the review points at the file the wizard deliberately does not own")

	fresh := configSummary(config.Defaults(), false, "/x/config.yaml")
	assert.Contains(t, fresh, "built-in defaults (no config file)")
}
