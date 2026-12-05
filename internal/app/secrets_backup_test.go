package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// backupUI spies the bundle manifest the flow hands to the UI.
type backupUI struct {
	recordingUI
	res *secrets.BackupResult
}

func (u *backupUI) ShowSecretsBackup(res *secrets.BackupResult) { u.res = res }

func backupSession(t *testing.T, ui *backupUI) *Session {
	t.Helper()
	switch runtime.GOOS {
	case "windows", "darwin":
		t.Skip("the XDG data-home default is the Unix lookup")
	}
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("SOPS_AGE_KEY_FILE", "") // the override note must not depend on the ambient shell
	root := fakeProject(t)

	// An age identity for dev, no vault: the flow must bundle what
	// exists and never reach for sops on this path.
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "dev"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))

	return &Session{
		Paths:   project.At(root),
		UI:      ui,
		Streams: console.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}},
	}
}

func TestSecretsBackupWritesOutsideTheRepo(t *testing.T) {
	ui := &backupUI{}
	s := backupSession(t, ui)

	require.NoError(t, Backup(context.Background(), s, "dev", secrets.BackupOptions{}))

	require.NotNil(t, ui.res)
	info, err := os.Stat(ui.res.Path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the plaintext bundle is owner-only")
	assert.Contains(t, filepath.Dir(ui.res.Path), filepath.Join("domus", "backups"))
	assert.Contains(t, filepath.Base(ui.res.Path), "domus-secrets-backup-")
	assert.Contains(t, filepath.Base(ui.res.Path), "-dev-", "the filename names the env it protects")

	// dev has no vault: the audit's guidance rides along as a warning,
	// and the identity that does exist is in the manifest.
	require.Len(t, ui.res.Warnings, 1)
	assert.Contains(t, ui.res.Warnings[0].Note, "domus deploy setup -e dev")
	require.Len(t, ui.res.Envs, 1)
	assert.Equal(t, []string{".sops/dev/keys.txt"}, ui.res.Envs[0].Files)
}

func TestSecretsBackupRefusesInsideTheRepo(t *testing.T) {
	ui := &backupUI{}
	s := backupSession(t, ui)

	err := Backup(context.Background(), s, "dev",
		secrets.BackupOptions{Out: s.Paths.ProjectRoot})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to write the plaintext bundle inside the project")
	assert.Contains(t, err.Error(), "-o -")
	assert.Nil(t, ui.res, "a refused destination must not have been opened")
}

func TestSecretsBackupDeclinedGateWritesNothing(t *testing.T) {
	ui := &backupUI{replies: []string{""}} // empty = decline, like EOF
	s := backupSession(t, ui)

	// --all covers prod (protected), so the gate runs; no answer declines.
	require.NoError(t, Backup(context.Background(), s, "dev",
		secrets.BackupOptions{All: true}))

	assert.Nil(t, ui.res)
	dir := filepath.Join(os.Getenv("XDG_DATA_HOME"), "domus", "backups")
	entries, err := os.ReadDir(dir)
	if err == nil {
		assert.Empty(t, entries, "a declined gate leaves no bundle behind")
	}
}

func TestSecretsBackupApprovedGateProducesBundle(t *testing.T) {
	ui := &backupUI{replies: []string{"y"}}
	s := backupSession(t, ui)

	require.NoError(t, Backup(context.Background(), s, "dev",
		secrets.BackupOptions{All: true}))

	require.NotNil(t, ui.res)
	assert.Len(t, ui.res.Envs, 2, "--all bundles both environments")
	assert.Contains(t, filepath.Base(ui.res.Path), "-dev+prod-", "--all names every env it covers")
}

func TestSecretsBackupRejectsUnknownEnv(t *testing.T) {
	ui := &backupUI{}
	s := backupSession(t, ui)

	err := Backup(context.Background(), s, "staging", secrets.BackupOptions{})
	require.Error(t, err)
	assert.Contains(t, strings.ToLower(err.Error()), "staging")
	assert.Nil(t, ui.res)
}

func TestSecretsBackupStreamsBundleToStdoutOnly(t *testing.T) {
	ui := &backupUI{}
	s := backupSession(t, ui)
	stream := &bytes.Buffer{}
	s.Streams = console.Streams{Stdout: stream, Stderr: &bytes.Buffer{}}

	require.NoError(t, Backup(context.Background(), s, "dev",
		secrets.BackupOptions{Out: "-"}))

	// The pipe contract: stdout receives nothing but gzip bytes.
	require.Greater(t, stream.Len(), 20)
	assert.Equal(t, []byte{0x1f, 0x8b}, stream.Bytes()[:2], "stdout must start the gzip magic")
	assert.NotContains(t, stream.String(), "Secrets bundle", "prose never enters the pipe")

	require.NotNil(t, ui.res)
	assert.True(t, ui.res.Streamed)
}
