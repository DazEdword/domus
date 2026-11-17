package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedGitIgnore(t *testing.T) {
	root := t.TempDir()

	created, err := SeedGitIgnore(root)
	require.NoError(t, err)
	assert.True(t, created, "a project without a .gitignore gets the safety rules")

	seeded, err := os.ReadFile(filepath.Join(root, GitIgnoreName))
	require.NoError(t, err)
	assert.Equal(t, GitIgnoreContents, string(seeded))
}

func TestSeedGitIgnoreNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, GitIgnoreName)
	require.NoError(t, os.WriteFile(path, []byte("mine\n"), 0o644))

	created, err := SeedGitIgnore(root)
	require.NoError(t, err)
	assert.False(t, created, "an existing .gitignore is the user's")

	kept, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(kept))
}

func TestGitIgnoreProtectsIdentitiesWithoutHidingArtifacts(t *testing.T) {
	// The two-halves contract, checked on RULE lines only — the header
	// comment names the tracked artifacts precisely to say they are not
	// ignored.
	rules := map[string]bool{}
	for _, line := range strings.Split(GitIgnoreContents, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			rules[line] = true
		}
	}

	for _, leak := range []string{"/secrets/", ".sops/", "*.key", "id_rsa*"} {
		assert.True(t, rules[leak], "must ignore "+leak)
	}
	assert.NotContains(t, rules, "secrets.*.enc.yaml", "encrypted secrets are committed")
	assert.NotContains(t, rules, ".domus/state.json", "the scaffold baseline is committed")
	assert.NotContains(t, rules, ".domus/", "state.json lives under .domus/")
}
