package config

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/akalule-cloud/internal/forms"
)

// The real FileManager is deliberate here: file creation, modes and the
// comment-rendering round trip live in the libraries, not our wiring —
// exactly the split the user-config tests in this package pin theirs by.

// runAccessible drives the whole wizard through line prompts with
// scripted answers (one line per field, blanks keep the pre-filled
// value), which is how the flow is exercised without a TTY.
func runAccessible(t *testing.T, path, script string) (*Result, error) {
	t.Helper()

	return Run(context.Background(), NewStore(), path, forms.Options{
		Accessible: true,
		Input:      strings.NewReader(script),
		Output:     io.Discard,
	})
}

func TestRunWithoutFileWritesDocumentedDefaults(t *testing.T) {
	path := testPath(t)

	// Blank answers all the way: every prompt keeps the built-in default
	// it was pre-filled with, and the review is accepted with y.
	res, err := runAccessible(t, path, "\n\n\ny\n")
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
	require.NoError(t, NewStore().Validate(path))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
}

func TestRunKeepsStoredValuesOnBlankAnswers(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, store.Write(path, Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}))

	// CLI defaults group: env blank (keep prod), theme "1" (light), plain
	// blank (keep true). Review: y.
	_, err := runAccessible(t, path, "\n1\n\ny\n")
	require.NoError(t, err)

	cfg, err := store.Read(path)
	require.NoError(t, err)
	assert.Equal(t, "prod", cfg.Env, "a blank line must keep the stored value")
	assert.Equal(t, "light", cfg.Theme)
	assert.Equal(t, true, cfg.Plain)
}

func TestRunDeclineWritesNothing(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, store.Write(path, Config{Env: "prod", Theme: "dark"}))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	_, err = runAccessible(t, path, "\n\n\nn\n")
	require.ErrorIs(t, err, forms.ErrAborted)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "declining the review must leave the file untouched")
}

func TestRunCancelledContextAbortsBeforeAnyForm(t *testing.T) {
	path := testPath(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := Run(ctx, NewStore(), path, forms.Options{Accessible: true, Output: io.Discard})
	require.ErrorIs(t, err, forms.ErrAborted)
	assert.Nil(t, res)
	assert.NoFileExists(t, path)
}

func TestSetSingleKey(t *testing.T) {
	store := NewStore()

	t.Run("creates the documented file when absent", func(t *testing.T) {
		path := testPath(t)
		cfg, stored, err := Set(store, path, "theme", "Dark")
		require.NoError(t, err)
		assert.Equal(t, "dark", stored, "the value is normalised for display")
		assert.Equal(t, "dark", cfg.Theme)

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		content := string(data)
		assert.Contains(t, content, "theme: dark")
		assert.Contains(t, content, "env: dev", "unset keys land on the documented defaults")
		assert.Contains(t, content, "# Color theme for styled output")
		require.NoError(t, store.Validate(path))
	})

	t.Run("preserves every other stored setting", func(t *testing.T) {
		path := testPath(t)
		require.NoError(t, store.Write(path, Config{
			Env:   "prod",
			Theme: "dark",
		}))

		cfg, stored, err := Set(store, path, "plain", "true")
		require.NoError(t, err)
		assert.Equal(t, "true", stored)
		assert.Equal(t, "prod", cfg.Env, "Set returns the full merged config")
		assert.Equal(t, "dark", cfg.Theme)

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		content := string(data)
		assert.Contains(t, content, "env: prod")
		assert.Contains(t, content, "theme: dark")
		assert.Contains(t, content, "plain: true")
	})

	t.Run("keys are case-insensitive", func(t *testing.T) {
		path := testPath(t)
		_, stored, err := Set(store, path, "ENV", "staging")
		require.NoError(t, err)
		assert.Equal(t, "staging", stored)
	})
}

func TestSetValidation(t *testing.T) {
	store := NewStore()
	cases := []struct {
		name, key, value, wantErr string
	}{
		{"unknown key", "color", "blue", `unknown config key "color"`},
		{"retired projects key", "projects", "/a dev", `unknown config key "projects"`},
		{"theme outside the enum", "theme", "neon", "theme must be one of light, dark, auto"},
		{"junk bool", "plain", "maybe", "plain must be true or false"},
		{"empty string value", "env", "   ", "a value is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := testPath(t)
			_, _, err := Set(store, path, tc.key, tc.value)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.NoFileExists(t, path, "a rejected value must not create or change the file")
		})
	}
}

func TestSetOnCorruptFileFailsLoud(t *testing.T) {
	path := testPath(t)
	require.NoError(t, os.WriteFile(path, []byte("nonsense: 1\n"), 0o600))

	_, _, err := Set(NewStore(), path, "theme", "dark")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unrecognised")

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "nonsense: 1\n", string(data), "a broken file is never silently re-seeded over")
}

func TestSummaryCoversEveryKey(t *testing.T) {
	cfg := Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}
	got := Summary(cfg, true, "/x/config.yaml")
	assert.Contains(t, got, "based on:   the existing config.yaml")
	assert.Contains(t, got, "env:        prod")
	assert.Contains(t, got, "theme:      dark")
	assert.Contains(t, got, "plain:      true")
	assert.Contains(t, got, "workspaces.yaml",
		"the review points at the file the wizard deliberately does not own")

	fresh := Summary(Defaults(), false, "/x/config.yaml")
	assert.Contains(t, fresh, "built-in defaults (no config file)")
}
