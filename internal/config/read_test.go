package config

import (
	"os"
	"reflect"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadMissingFileIsDefaults(t *testing.T) {
	cfg, err := NewStore().Read(testPath(t))
	require.NoError(t, err)
	assert.Equal(t, Defaults(), cfg)
}

func TestReadFillsUnsetKeysWithDefaults(t *testing.T) {
	path := testPath(t)
	// A hand-written file that names only one key: the CLI still behaves
	// as if every default were spelled out, and Read reports exactly that.
	require.NoError(t, os.WriteFile(path, []byte("theme: dark\n"), 0o600))

	cfg, err := NewStore().Read(path)
	require.NoError(t, err)
	assert.Equal(t, DefaultEnv, cfg.Env)
	assert.Equal(t, "dark", cfg.Theme)
	assert.False(t, cfg.Plain)
}

func TestReadRejectsRetiredProjectsKey(t *testing.T) {
	// Workspace memory moved out of this file (workspaces.go); a leftover
	// projects list is an unknown key — Read is as strict as Validate.
	path := testPath(t)
	require.NoError(t, os.WriteFile(path,
		[]byte("env: prod\nprojects:\n  - path: /home/me/cloud\n    env: homelab\n"), 0o600))

	_, err := NewStore().Read(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unrecognised")
}

func TestReadIsAsStrictAsValidate(t *testing.T) {
	t.Run("unknown key", func(t *testing.T) {
		path := testPath(t)
		require.NoError(t, os.WriteFile(path, []byte("nonsense: 1\n"), 0o600))
		_, err := NewStore().Read(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unrecognised")
	})

	t.Run("broken yaml", func(t *testing.T) {
		path := testPath(t)
		require.NoError(t, os.WriteFile(path, []byte("env: [unclosed\n"), 0o600))
		_, err := NewStore().Read(path)
		require.Error(t, err)
	})

	t.Run("unreadable file surfaces", func(t *testing.T) {
		store := &Store{FS: &file.MockFileManager{
			ReadFileFunc: func(string) ([]byte, error) { return nil, os.ErrPermission },
		}}
		_, err := store.Read("/somewhere/config.yaml")
		require.ErrorIs(t, err, os.ErrPermission)
	})
}

// TestSchemaCoversEveryField pins the reflection contract the config
// wizard and `config set` build on: every Config field appears in the
// schema with its file key and its documentation. This test can never
// go stale when the struct grows.
func TestSchemaCoversEveryField(t *testing.T) {
	schema := Schema()
	typ := reflect.TypeOf(Config{})
	require.Len(t, schema, typ.NumField())

	for i, f := range schema {
		field := typ.Field(i)
		assert.Equal(t, field.Name, f.Name)
		assert.Equal(t, field.Tag.Get("yaml"), f.Key)
		assert.Equal(t, field.Type, f.Type)
		assert.NotEmpty(t, f.Desc, "key %q must carry its desc tag", f.Key)
	}
}

func TestThemesCarryTheDocumentedDefault(t *testing.T) {
	assert.Contains(t, Themes, DefaultTheme)
	assert.Contains(t, Themes, "light")
	assert.Contains(t, Themes, "dark")
}
