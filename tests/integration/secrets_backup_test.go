//go:build integration

package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bundleEntries unpacks gzip'd tar bytes into name → content.
func bundleEntries(t *testing.T, data []byte) map[string]string {
	t.Helper()

	zr, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	tr := tar.NewReader(zr)

	files := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		files[hdr.Name] = string(body)
	}
	return files
}

func TestCLI_SecretsBackupBundle(t *testing.T) {
	sb := newSandbox(t, "dev")
	env := isolatedEnv()

	_, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code, "seed the vault first")

	outDir := t.TempDir()
	out, code := runCLI(t, sb, "", env, "-e", "dev", "secrets", "backup", "--out", outDir)
	require.Equal(t, 0, code, out)

	matches, err := filepath.Glob(filepath.Join(outDir, "domus-secrets-backup-*.tar.gz"))
	require.NoError(t, err)
	require.Len(t, matches, 1)
	assert.Contains(t, filepath.Base(matches[0]), "-dev-", "the filename names the env it protects")
	info, err := os.Stat(matches[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the plaintext bundle is owner-only")

	raw, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	files := bundleEntries(t, raw)

	identity, err := os.ReadFile(sb.ageKey)
	require.NoError(t, err)
	require.Contains(t, files, ".sops/dev/keys.txt")
	assert.Equal(t, string(identity), files[".sops/dev/keys.txt"],
		"the bundle must carry the real identity, byte for byte")

	vault, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Equal(t, string(vault), files["deploy/env/secrets.dev.enc.yaml"])
	assert.Contains(t, files, ".sops.yaml")
	assert.Contains(t, files, "RESTORE.txt")

	// The vault is seeded with a random RESTIC_PASSWORD; the B2 pair was
	// never supplied. Set credentials ride along in plaintext (that is
	// the bundle's point); unset ones are absent, not blank.
	require.Contains(t, files, "credentials/dev.txt")
	assert.Contains(t, files["credentials/dev.txt"], "RESTIC_PASSWORD=")
	assert.NotContains(t, files["credentials/dev.txt"], "B2_ACCOUNT_ID=")

	assert.Contains(t, out, "age -r", "the encrypt/store/verify routine is part of the contract")
	assert.Contains(t, out, "shred -u")
}

// TestCLI_SecretsBackupStreamKeepsStdoutPure proves the pipe contract:
// stdout receives nothing but bundle bytes, every word goes to stderr,
// so `domus secrets backup -o - | age -r … -o bundle.age` is safe.
func TestCLI_SecretsBackupStreamKeepsStdoutPure(t *testing.T) {
	sb := newSandbox(t, "dev")

	_, code := runCLI(t, sb, "", isolatedEnv(), "-e", "dev", "secrets", "encrypt")
	require.Equal(t, 0, code, "seed the vault first")

	bin := cliBinary(t)
	cmd := exec.Command(bin, "--dir", sb.root, "-e", "dev", "secrets", "backup", "-o", "-")
	cmd.Env = isolatedEnv()
	cmd.Dir = sb.root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Run(), "stderr: %s", stderr.String())

	files := bundleEntries(t, stdout.Bytes())
	assert.Contains(t, files, ".sops/dev/keys.txt")
	assert.Contains(t, files, "credentials/dev.txt")
	assert.Contains(t, stderr.String(), "streamed to stdout")
	assert.NotContains(t, stderr.String(), "shred", "nothing on disk to destroy")
}
