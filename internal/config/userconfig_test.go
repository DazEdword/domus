package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testPath(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "config.yaml")
}

func TestPathAndDirHonourXDG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	d, err := Dir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "domus"), d)

	p, err := Path()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(d, "config.yaml"), p)
	assert.False(t, NewStore().Exists(p))
}

func TestBackupDirHonoursXDGRule(t *testing.T) {
	// dataHome implements the XDG lookup itself (Go ships no
	// UserDataDir), which is the Unix-side rule; elsewhere it defers
	// to os.UserConfigDir, same as Dir().
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
	default:
		t.Skip("XDG_DATA_HOME is the Unix lookup")
	}

	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)

	d, err := BackupDir()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "domus", "backups"), d)

	t.Setenv("XDG_DATA_HOME", "relative/path")
	_, err = BackupDir()
	require.Error(t, err, "a relative XDG_DATA_HOME is never honoured")
}

func TestWriteRendersDocumentedDefaults(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, store.Write(path, Defaults()))

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(data)

	assert.Contains(t, content, "# Domus CLI user configuration.")
	assert.Contains(t, content, "env: dev")    // the built-in default, stated not hidden
	assert.Contains(t, content, "theme: auto") // explicit auto: no magic empty value
	for _, key := range []string{"theme", "plain"} {
		assert.Contains(t, content, "\n"+key+":", "every knob must appear in the file")
	}
	// The retired projects list must not come back: workspace memory is a
	// file of its own now (workspaces.go), not a key the config writer owns.
	assert.NotContains(t, content, "\nprojects:", "per-project state lives in workspaces.yaml")
	// dir and local are per-invocation (flag/env only): a globally pinned
	// project root or local-mode override contradicts workspace memory and
	// silently re-targets other checkouts, so they must not come back.
	for _, key := range []string{"dir", "local"} {
		assert.NotContains(t, content, "\n"+key+":", key+" belongs to flags and env vars, not the file")
	}
	// Descriptions become the file's comments: reflection from the tags.
	assert.Contains(t, content, "# Fallback environment for checkouts")

	// The rendered file validates against its own schema.
	require.NoError(t, store.Validate(path))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
}

func TestEnsureAtCreatesOnceOnly(t *testing.T) {
	store := NewStore()
	path := testPath(t)

	created, err := store.EnsureAt(path)
	require.NoError(t, err)
	assert.True(t, created)
	require.NoError(t, os.WriteFile(path, []byte("theme: dark\n"), 0o600))

	created, err = store.EnsureAt(path)
	require.NoError(t, err)
	assert.False(t, created)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "theme: dark\n", string(data), "EnsureAt never rewrites")
}

func TestValidateRejectsUnknownKeysAndBrokenYAML(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, os.WriteFile(path, []byte("theme: dark\nnonsense: 1\n"), 0o600))
	err := store.Validate(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unrecognised or malformed setting")

	require.NoError(t, os.WriteFile(path, []byte("env: [unclosed\nbroken: {\n"), 0o600))
	err = store.Validate(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read config file")
}

// TestValidateRejectsRetiredProjectsKey pins the split: the per-project
// activations that used to live in this file are now workspace state in
// workspaces.yaml, and a leftover list is a hard schema error, never a
// silently ignored key.
func TestValidateRejectsRetiredProjectsKey(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, os.WriteFile(path,
		[]byte("env: staging\nprojects:\n  - path: /a\n    env: dev\n"), 0o600))

	err := store.Validate(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unrecognised or malformed setting")
}

// TestStoreSeamFailures exercises the failure paths the internal/file seam
// exists for: no real read-only directories or vanished mid-flight files
// needed, every IO call is faked.
func TestStoreSeamFailures(t *testing.T) {
	notExist := func(string) (os.FileInfo, error) {
		return nil, &fs.PathError{Op: "stat", Path: "x", Err: fs.ErrNotExist}
	}

	t.Run("Write surfaces mkdir failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			MkdirAllFunc: func(string, os.FileMode) error { return errors.New("read-only file system") },
		}}
		err := s.Write("/x/config.yaml", Defaults())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create config directory")
	})

	t.Run("Write surfaces write failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			WriteFileFunc: func(string, []byte, os.FileMode) error { return errors.New("disk full") },
		}}
		err := s.Write("/x/config.yaml", Defaults())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to write config file")
	})

	t.Run("EnsureAt treats stat errors as absent", func(t *testing.T) {
		var written []byte
		s := &Store{FS: &file.MockFileManager{
			StatFunc: notExist,
			WriteFileFunc: func(_ string, data []byte, _ os.FileMode) error {
				written = data
				return nil
			},
		}}
		created, err := s.EnsureAt("/x/config.yaml")
		require.NoError(t, err)
		assert.True(t, created)
		assert.Contains(t, string(written), "env: dev")
	})

	t.Run("Remove surfaces failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			RemoveAllFunc: func(string) error { return errors.New("busy") },
		}}
		require.Error(t, s.Remove("/x/config.yaml"))
	})

	t.Run("Validate surfaces read failure", func(t *testing.T) {
		s := &Store{FS: &file.MockFileManager{
			ReadFileFunc: func(string) ([]byte, error) { return nil, &fs.PathError{Err: fs.ErrNotExist} },
		}}
		err := s.Validate("/x/config.yaml")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read config file")
	})
}

func TestHelpTextCoversTheWholeSchema(t *testing.T) {
	help := HelpText()

	// The same reflection that writes the file documents the help: walk the
	// struct and require every key and description to be listed. Descriptions
	// wrap across lines, so assert the first wrapped line of each.
	for _, typ := range []reflect.Type{reflect.TypeOf(Config{})} {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			assert.Contains(t, help, yamlKey(field), "help must list %s", field.Name)
			first := strings.Split(wrapComment(field.Tag.Get("desc")), "\n")[0]
			assert.Contains(t, help, first, "help must describe %s", field.Name)
		}
	}
	assert.Contains(t, help, "(default: "+DefaultEnv+")")
	assert.Contains(t, help, "(default: "+DefaultTheme+")")
}
