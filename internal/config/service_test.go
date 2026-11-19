package config

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/dazedword/domus/internal/console"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingOpener stands in for internal/editor.Open: it rewrites the file
// the way a saved editor session would and records that it was called.
type recordingOpener struct {
	calledWith string
	contents   string // what the "user" saves; "" leaves the file alone
	err        error  // simulates a failed editor launch
}

func (o *recordingOpener) Edit(_ context.Context, _ console.Streams, path string) error {
	o.calledWith = path
	if o.err != nil {
		return o.err
	}
	if o.contents != "" {
		return os.WriteFile(path, []byte(o.contents), 0o600)
	}
	return nil
}

func TestStoreInitNeverClobbers(t *testing.T) {
	store := NewStore()
	path := testPath(t)

	action, err := store.Init(path, false)
	require.NoError(t, err)
	assert.Equal(t, InitCreated, action, "absent file gets documented defaults")
	require.NoError(t, store.Validate(path))

	require.NoError(t, os.WriteFile(path, []byte("theme: dark\n"), 0o600))
	action, err = store.Init(path, false)
	require.NoError(t, err)
	assert.Equal(t, InitUnchanged, action)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "theme: dark\n", string(data), "an existing file must survive plain init")

	action, err = store.Init(path, true)
	require.NoError(t, err)
	assert.Equal(t, InitOverwritten, action)
	cfg, err := store.Read(path)
	require.NoError(t, err)
	assert.Equal(t, Defaults(), cfg, "--force trades settings for the documented defaults")
}

func TestStoreEditSeedsOpensValidates(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	opener := &recordingOpener{contents: "theme: dark\n"}
	rec := &console.Recorder{}

	res, err := store.Edit(context.Background(), path, rec, console.Streams{}, opener.Edit)
	require.NoError(t, err)
	assert.True(t, res.Seeded, "an absent file is created with defaults before opening")
	assert.Equal(t, path, opener.calledWith)
	assert.Nil(t, res.Invalid)
	assert.Contains(t, rec.Lines, "Created "+path+" with documented defaults — opening it.")
	assert.Contains(t, rec.Lines, "==> Editing "+path)

	cfg, err := store.Read(path)
	require.NoError(t, err)
	assert.Equal(t, "dark", cfg.Theme, "what the editor saved is what the file carries")
}

func TestStoreEditReportsInvalidSaves(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	require.NoError(t, store.Write(path, Defaults()))
	rec := &console.Recorder{}

	// A typo saved from the editor is a result, not an error: the caller
	// must still get the chance to explain it.
	res, err := store.Edit(context.Background(), path, rec, console.Streams{},
		(&recordingOpener{contents: "nonsense: 1\n"}).Edit)
	require.NoError(t, err)
	require.Error(t, res.Invalid)
	assert.Contains(t, res.Invalid.Error(), "unrecognised")
	assert.False(t, res.Seeded, "an existing file is opened as-is")
}

func TestStoreEditPropagatesLaunchFailure(t *testing.T) {
	store := NewStore()
	path := testPath(t)
	boom := errors.New("no editor on PATH")

	_, err := store.Edit(context.Background(), path, &console.Recorder{}, console.Streams{},
		(&recordingOpener{err: boom}).Edit)
	require.ErrorIs(t, err, boom)
}
