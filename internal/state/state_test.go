package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadAbsentIsEmpty(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	require.NoError(t, err, "no baseline yet is a valid first-run state, not an error")
	assert.Equal(t, "", st.AssetsVersion)
	assert.Empty(t, st.Managed)
}

func TestLoadMalformedSurfaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))

	_, err := Load(path)
	require.Error(t, err, "a half-read baseline must never authorize clobbers")
}

func TestSaveLoadRoundTripAndAtomicity(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".akalule", "state.json")
	st := &State{
		AssetsVersion: "v1.0.0",
		Managed:       map[string]string{"deploy/x.yml": Hash([]byte("hi"))},
		OptedOut:      []string{"deploy/env/.env.dev"},
	}
	require.NoError(t, st.Save(path))

	got, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", got.AssetsVersion)
	assert.Equal(t, st.Managed, got.Managed)
	assert.True(t, got.IsOptedOut("deploy/env/.env.dev"))
	assert.False(t, got.IsOptedOut("deploy/x.yml"))

	// Atomic write: no temp file left behind, and the JSON is stable.
	tmps, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	for _, e := range tmps {
		assert.False(t, strings.HasSuffix(e.Name(), ".tmp"), "temp artifacts must not survive Save")
	}

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(string(raw), "}\n"))
}

func TestHashIsStableAndTagged(t *testing.T) {
	a := Hash([]byte("same bytes"))
	b := Hash([]byte("same bytes"))
	assert.Equal(t, a, b)
	assert.True(t, strings.HasPrefix(a, HashPrefix))
	assert.NotEqual(t, a, Hash([]byte("other bytes")))
}
