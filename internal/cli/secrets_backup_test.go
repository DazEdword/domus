package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The backup command's CLI-level contract is the bundle file and the
// instructions. No vault exists in these fixtures, so no decryption is
// attempted and the tests stay deterministic without sops installed.

func backupFixture(t *testing.T) (root, outDir string) {
	t.Helper()

	root = fakeProject(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "dev"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n# public key: age1devpubkey\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops.yaml"),
		[]byte("creation_rules: []\n"), 0o644))
	return root, t.TempDir()
}

func TestSecretsBackupWritesBundleAndRoutine(t *testing.T) {
	root, outDir := backupFixture(t)

	out, err := run(t, "", "secrets", "backup", "--dir", root, "-e", "dev", "--out", outDir)
	require.NoError(t, err)

	matches, err := filepath.Glob(filepath.Join(outDir, "domus-secrets-backup-*.tar.gz"))
	require.NoError(t, err)
	require.Len(t, matches, 1)
	info, err := os.Stat(matches[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	assert.Contains(t, out, "Secrets bundle: "+matches[0])
	assert.Contains(t, out, "age -r")
	assert.Contains(t, out, "shred -u")
	// The absent vault is a warning, not a failure: setup guidance rides along.
	assert.Contains(t, out, "domus deploy setup -e dev")
}

func TestSecretsBackupStdoutCarriesOnlyBundle(t *testing.T) {
	root, _ := backupFixture(t)

	// The UI reroutes to the process stderr in stream mode, so `out`
	// must be nothing but bundle bytes — exactly what age/tar read.
	out, err := run(t, "", "secrets", "backup", "--dir", root, "-e", "dev", "-o", "-")
	require.NoError(t, err)

	require.Greater(t, len(out), 2)
	assert.Equal(t, []byte{0x1f, 0x8b}, []byte(out[:2]), "stdout must start the gzip magic")
	assert.NotContains(t, out, "Secrets bundle")

	zr, err := gzip.NewReader(bytes.NewReader([]byte(out)))
	require.NoError(t, err)
	names := map[string]bool{}
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		names[hdr.Name] = true
	}
	assert.True(t, names["RESTORE.txt"])
	assert.True(t, names[".sops/dev/keys.txt"])
	assert.True(t, names[".sops.yaml"])
}

func TestSecretsBackupNothingToBundleFails(t *testing.T) {
	root := fakeProject(t) // pristine: no .sops.yaml, no identities

	_, err := run(t, "", "secrets", "backup", "--dir", root, "-e", "dev", "--out", t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing to back up")
}

func TestSecretsBackupRejectsUnknownEnv(t *testing.T) {
	root, outDir := backupFixture(t)

	_, err := run(t, "", "secrets", "backup", "--dir", root, "-e", "staging", "--out", outDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestSecretsBackupRefusesInsideRepo(t *testing.T) {
	root, _ := backupFixture(t)

	_, err := run(t, "", "secrets", "backup", "--dir", root, "-e", "dev", "--out", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "inside the project")
}
