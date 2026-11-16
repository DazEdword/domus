package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The real FileManager is deliberate here: file creation, modes and the
// comment-rendering round trip live in the libraries, not our wiring —
// exactly the split the user-config tests in this package pin theirs by.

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
