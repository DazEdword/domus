package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func workspacesPathIn(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "workspaces.yaml")
}

func TestWorkspacePathPairsWithTheUsedConfigFile(t *testing.T) {
	t.Run("beside an explicit config", func(t *testing.T) {
		dir := t.TempDir()
		p, err := WorkspacePath(filepath.Join(dir, "custom.yaml"))
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, "workspaces.yaml"), p,
			"a scripted --config gets its own workspace memory")
	})

	t.Run("default directory when no config was loaded", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", dir)
		p, err := WorkspacePath("")
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, "akalule", "workspaces.yaml"), p)
	})
}

func TestSetWorkspaceEnvCreatesAndUpserts(t *testing.T) {
	store := NewStore()
	path := workspacesPathIn(t)

	require.NoError(t, store.SetWorkspaceEnv(path, "/proj/two", "dev"))
	require.NoError(t, store.SetWorkspaceEnv(path, "/proj/one", "prod"))
	require.NoError(t, store.SetWorkspaceEnv(path, "/proj/one", "homelab"))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "# Akalule workspaces")
	assert.Equal(t, 2, strings.Count(content, "env:"),
		"re-activating a checkout replaces its entry, never appends")
	assert.NotContains(t, content, "prod", "the stale environment is gone")
	assert.Equal(t, "homelab", store.WorkspaceEnv(path, "/proj/one"))
	assert.Equal(t, "dev", store.WorkspaceEnv(path, "/proj/two"))
}

func TestWorkspaceEnvReadsUnknownAsEmpty(t *testing.T) {
	store := NewStore()
	path := workspacesPathIn(t)

	assert.Equal(t, "", store.WorkspaceEnv(path, "/never/activated"),
		"an absent file is empty state, never an error")

	require.NoError(t, os.WriteFile(path,
		[]byte("/a/b:\n  env: dev\n/a/b/c:\n  half: 1\n"), 0o600))
	assert.Equal(t, "dev", store.WorkspaceEnv(path, "/a/b"))
	assert.Equal(t, "", store.WorkspaceEnv(path, "/a/b/c"),
		"a half-declared entry reads as absent")
	assert.Equal(t, "", store.WorkspaceEnv(path, "/a"),
		"lookup is keyed by the exact checkout root")
}

func TestWorkspaceEnvToleratesMalformedFile(t *testing.T) {
	store := NewStore()
	path := workspacesPathIn(t)
	require.NoError(t, os.WriteFile(path, []byte("- just\n- a list\n"), 0o600))

	assert.Equal(t, "", store.WorkspaceEnv(path, "/p"), "never fatal")

	// The damaged machine-owned file self-heals on the next write.
	require.NoError(t, store.SetWorkspaceEnv(path, "/p", "prod"))
	assert.Equal(t, "prod", store.WorkspaceEnv(path, "/p"))
}

func TestWorkspacesKeepDottedPathsVerbatim(t *testing.T) {
	// Checkout paths are map keys, not Viper settings: dots and case must
	// survive the round trip untouched — the exact problem that forced the
	// old list-of-entries shape inside config.yaml.
	store := NewStore()
	path := workspacesPathIn(t)

	require.NoError(t, store.SetWorkspaceEnv(path, "/home/me/My.Repo/sub.dir", "prod"))
	assert.Equal(t, "prod", store.WorkspaceEnv(path, "/home/me/My.Repo/sub.dir"))
}

func TestWriteWorkspacesIsByteStable(t *testing.T) {
	store := NewStore()
	path := workspacesPathIn(t)

	require.NoError(t, store.SetWorkspaceEnv(path, "/b", "dev"))
	require.NoError(t, store.SetWorkspaceEnv(path, "/a", "prod"))
	first, err := os.ReadFile(path)
	require.NoError(t, err)

	require.NoError(t, store.SetWorkspaceEnv(path, "/a", "prod"))
	second, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(first), string(second), "sorted keys keep the file stable")
	assert.True(t, strings.Index(string(first), "/a:") < strings.Index(string(first), "/b:"))
}

func TestSetWorkspaceEnvSeamFailures(t *testing.T) {
	t.Run("surfaces read failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			ReadFileFunc: func(string) ([]byte, error) { return nil, errors.New("io error") },
		}}
		err := s.SetWorkspaceEnv("/x/workspaces.yaml", "/p", "dev")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read workspaces file")
	})

	t.Run("surfaces mkdir failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			MkdirAllFunc: func(string, os.FileMode) error { return errors.New("read-only file system") },
		}}
		err := s.SetWorkspaceEnv("/x/workspaces.yaml", "/p", "dev")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create config directory")
	})

	t.Run("surfaces write failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			WriteFileFunc: func(string, []byte, os.FileMode) error { return errors.New("disk full") },
		}}
		err := s.SetWorkspaceEnv("/x/workspaces.yaml", "/p", "dev")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to write workspaces file")
	})
}
