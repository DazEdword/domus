//go:build integration

package integration

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/secrets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newService(root string, out *bytes.Buffer) *secrets.Service {
	return secrets.NewService(project.At(root), console.Nop,
		console.Streams{Stdout: out, Stderr: out})
}

// TestEncryptProducesRealSopsFile verifies the bootstrap path encrypts with the
// actual sops binary and that the result is decryptable by the real loader.
func TestEncryptProducesRealSopsFile(t *testing.T) {
	sb := newSandbox(t, "dev")
	var out bytes.Buffer
	svc := newService(sb.root, &out)

	require.NoError(t, svc.Encrypt(context.Background(), "dev"))

	require.True(t, fileExists(sb.encFile), "encrypted file should exist")
	raw, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "ENC[", "values must be ciphertext")
	assert.Contains(t, string(raw), "sops:", "sops metadata block must be present")
	assert.NotContains(t, string(raw), "hunter", "no accidental plaintext leakage")

	// The real loader decrypts it back into a populated Secrets struct.
	loader := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root)
	cfg, err := loader.Load(context.Background(), env.EnvDev)
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.Secrets.PostgresPassword, "loader must decrypt a real value")
	assert.NotEmpty(t, cfg.Secrets.AutheliaOIDCKey, "RSA key should round-trip")
}

// TestDecryptPrintsPlaintext verifies the service decrypts to stdout via sops.
func TestDecryptPrintsPlaintext(t *testing.T) {
	sb := newSandbox(t, "dev")
	var enc bytes.Buffer
	require.NoError(t, newService(sb.root, &enc).Encrypt(context.Background(), "dev"))

	var out bytes.Buffer
	require.NoError(t, newService(sb.root, &out).Decrypt(context.Background(), "dev"))

	got := out.String()
	assert.Contains(t, got, "POSTGRES_PASSWORD:")
	assert.NotContains(t, got, "ENC[", "decrypted output must be plaintext")
}

// TestEditReencryptsInPlace verifies `secrets edit` mutates the encrypted file
// without ever persisting plaintext, using a scripted $EDITOR.
func TestEditReencryptsInPlace(t *testing.T) {
	sb := newSandbox(t, "dev")
	var enc bytes.Buffer
	require.NoError(t, newService(sb.root, &enc).Encrypt(context.Background(), "dev"))

	t.Setenv("EDITOR", editorScript(t, "POSTGRES_PASSWORD", "edited-value-123"))

	var editOut bytes.Buffer
	require.NoError(t, newService(sb.root, &editOut).Edit(context.Background(), "dev"))

	raw, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "ENC[", "file must remain encrypted after edit")
	assert.NotContains(t, string(raw), "edited-value-123", "plaintext must not hit disk")

	loader := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root)
	cfg, err := loader.Load(context.Background(), env.EnvDev)
	require.NoError(t, err)
	assert.Equal(t, "edited-value-123", cfg.Secrets.PostgresPassword)
}

// TestEncryptIsCreateOnly verifies the bootstrap refuses to clobber an existing
// encrypted file (which would silently rotate every secret).
func TestEncryptIsCreateOnly(t *testing.T) {
	sb := newSandbox(t, "dev")
	var out bytes.Buffer
	require.NoError(t, newService(sb.root, &out).Encrypt(context.Background(), "dev"))

	before, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)

	err = newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exist")

	after, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "existing secrets must be untouched")
}

// TestEncryptMissingRecipient verifies a clear error when .sops.yaml has no age
// recipient for the environment.
func TestEncryptMissingRecipient(t *testing.T) {
	sb := newSandbox(t, "dev")
	require.NoError(t, os.WriteFile(filepath.Join(sb.root, ".sops.yaml"),
		[]byte("creation_rules: []\n"), 0o644))

	err := newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no SOPS age recipient configured")
	assert.False(t, fileExists(sb.encFile), "must not write a file on failure")
}

// TestLoaderFailsLoudWithoutKey verifies deploy/render abort instead of silently
// running with empty secrets when the identity key is missing.
func TestLoaderFailsLoudWithoutKey(t *testing.T) {
	sb := newSandbox(t, "dev")
	var out bytes.Buffer
	require.NoError(t, newService(sb.root, &out).Encrypt(context.Background(), "dev"))

	require.NoError(t, os.Remove(sb.ageKey))

	loader := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root)
	_, err := loader.Load(context.Background(), env.EnvDev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "age identity key")
}

// TestLoaderHonorsSopsKeyFileOverride verifies the same-machine deploy path:
// the key lives outside the repo and is pointed to via SOPS_AGE_KEY_FILE.
func TestLoaderHonorsSopsKeyFileOverride(t *testing.T) {
	sb := newSandbox(t, "dev")
	var out bytes.Buffer
	require.NoError(t, newService(sb.root, &out).Encrypt(context.Background(), "dev"))

	// Relocate the key outside the project tree.
	outside := filepath.Join(t.TempDir(), "prod.keys.txt")
	data, err := os.ReadFile(sb.ageKey)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(outside, data, 0o600))
	require.NoError(t, os.Remove(sb.ageKey))

	t.Setenv("SOPS_AGE_KEY_FILE", outside)

	loader := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root)
	cfg, err := loader.Load(context.Background(), env.EnvDev)
	require.NoError(t, err)
	assert.False(t, strings.HasPrefix(cfg.Secrets.PostgresPassword, "ENC"),
		"override key must decrypt successfully")
	assert.NotEmpty(t, cfg.Secrets.PostgresPassword)
}
