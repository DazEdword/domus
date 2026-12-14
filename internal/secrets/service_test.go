package secrets

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedCall struct {
	Name   string
	Args   []string
	Env    map[string]string
	Stderr io.Writer
}

type fakeExec struct {
	calls []recordedCall
	err   error
}

func (f *fakeExec) RunStream(_ context.Context, opts command.StreamOptions, name string, args ...string) error {
	f.calls = append(f.calls, recordedCall{Name: name, Args: args, Env: opts.Env, Stderr: opts.Stderr})
	return f.err
}

// exitError stands in for *exec.ExitError: command.ExitCode reads it through
// the same ExitCode() method the real type satisfies.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }
func (e exitError) ExitCode() int { return e.code }

const testSopsYAML = `creation_rules:
  - path_regex: secrets\.dev\.enc\.(yaml|json)$
    age: age1devpubkey
`

func newTestService(t *testing.T) (*Service, *fakeExec, string, *console.Recorder) {
	t.Helper()

	// The repo-local key resolution is what these tests assert; an
	// ambient override would silently repoint it.
	t.Setenv("SOPS_AGE_KEY_FILE", "")

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "dev"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops.yaml"), []byte(testSopsYAML), 0o644))

	rec := &console.Recorder{}
	svc := NewService(project.At(root), rec, console.Streams{Stdout: os.Stdout, Stderr: os.Stderr})
	svc.Exec = &fakeExec{}
	svc.KeyGen = env.NewMockKeyGenerator()
	svc.SecretGen = env.NewMockSecretGenerator()
	fe, ok := svc.Exec.(*fakeExec)
	require.True(t, ok)
	return svc, fe, root, rec
}

// protectProd lays down the prod key + encrypted file fixtures.
func protectProd(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "prod"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.prod.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "prod", "keys.txt"), []byte("key\n"), 0o600))
}

func TestEncryptBootstrapsEncryptedFile(t *testing.T) {
	svc, fe, root, rec := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))

	require.NoError(t, svc.Encrypt(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "sops", fe.calls[0].Name)
	assert.Equal(t, filepath.Join(root, ".sops", "dev", "keys.txt"), fe.calls[0].Env["SOPS_AGE_KEY_FILE"])
	args := strings.Join(fe.calls[0].Args, " ")
	assert.Contains(t, args, "-e")
	assert.Contains(t, args, "--age age1devpubkey")
	assert.Contains(t, args, "--output "+filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"))
	assert.Contains(t, rec.Output(), "OK: Encrypted secrets written")

	// The plaintext template is written to a temp file that must be cleaned up.
	tmpArg := fe.calls[0].Args[len(fe.calls[0].Args)-1]
	assert.True(t, strings.HasPrefix(filepath.Base(tmpArg), "domus-secrets-"), tmpArg)
	_, statErr := os.Stat(tmpArg)
	assert.True(t, os.IsNotExist(statErr), "temp plaintext should be removed after encryption")
}

func TestEncryptRefusesToOverwriteExisting(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))

	err := svc.Encrypt(context.Background(), "dev")
	require.Error(t, err)

	assert.Empty(t, fe.calls)
	assert.Contains(t, err.Error(), "encrypted secrets already exist, refusing to overwrite")
}

func TestEncryptMissingKey(t *testing.T) {
	svc, fe, _, _ := newTestService(t)

	err := svc.Encrypt(context.Background(), "dev")
	require.Error(t, err)

	assert.Empty(t, fe.calls)
	assert.Contains(t, err.Error(), "Age key not found")
}

func TestEncryptMissingRecipient(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops.yaml"), []byte("creation_rules: []\n"), 0o644))

	err := svc.Encrypt(context.Background(), "dev")
	require.Error(t, err)

	assert.Empty(t, fe.calls)
	assert.Contains(t, err.Error(), "no SOPS age recipient configured")
}

func TestEditRunsSopsEditInPlace(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	enc := filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml")
	require.NoError(t, os.WriteFile(enc, []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	t.Setenv("EDITOR", "nano")

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "sops", fe.calls[0].Name)
	assert.Equal(t, []string{"edit", enc}, fe.calls[0].Args)
	assert.Equal(t, "nano", fe.calls[0].Env["EDITOR"])
	assert.Equal(t, filepath.Join(root, ".sops", "dev", "keys.txt"), fe.calls[0].Env["SOPS_AGE_KEY_FILE"])
}

func TestEditDefaultsEditorToVi(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	t.Setenv("EDITOR", "")

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "vi", fe.calls[0].Env["EDITOR"])
}

func TestEditPassesEditorThrough(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code --wait")

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "code --wait", fe.calls[0].Env["EDITOR"])
	assert.Equal(t, "code --wait", fe.calls[0].Env["VISUAL"])
}

func TestEditDoesNotRewriteEditorArgs(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code")

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "code", fe.calls[0].Env["EDITOR"])
}

// TestEditUnchangedIsGraceful: sops signals "editor closed without changes"
// with exit code 200. That is a normal cancel, not a failure.
func TestEditUnchangedIsGraceful(t *testing.T) {
	svc, fe, root, rec := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	fe.err = exitError{code: 200}

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	assert.Contains(t, rec.Output(), "No changes made")
}

func TestEditOtherFailureSurfaces(t *testing.T) {
	svc, fe, root, rec := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	fe.err = exitError{code: 1}

	err := svc.Edit(context.Background(), "dev")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "sops edit failed")
	assert.NotContains(t, rec.Output(), "No changes made")
}

func TestEditMissingEncryptedFile(t *testing.T) {
	svc, fe, _, _ := newTestService(t)

	err := svc.Edit(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Encrypted secrets not found")
	assert.Empty(t, fe.calls)
}

// TestEditProtectedRunsWhenCalled pins the gh split: the protected-env gate
// is composed by the caller (cli/risk_test.go); the service performs the
// operation when asked.
func TestEditProtectedRunsWhenCalled(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	protectProd(t, root)

	require.NoError(t, svc.Edit(context.Background(), "prod"))
	assert.Len(t, fe.calls, 1)
}

func TestDecryptMissingKey(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))

	err := svc.Decrypt(context.Background(), "dev")
	require.Error(t, err)

	assert.Empty(t, fe.calls)
	assert.Contains(t, err.Error(), "Age key not found")
}

func TestDecryptRunsSops(t *testing.T) {
	svc, fe, root, rec := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))

	require.NoError(t, svc.Decrypt(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "sops", fe.calls[0].Name)
	assert.Contains(t, strings.Join(fe.calls[0].Args, " "), "-d")
	assert.Contains(t, rec.Output(), "OK: Decryption complete")
}

func TestDecryptProtectedRunsWhenCalled(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	protectProd(t, root)

	require.NoError(t, svc.Decrypt(context.Background(), "prod"))
	require.Len(t, fe.calls, 1)
	assert.Equal(t, "sops", fe.calls[0].Name)
}

func TestEditHonorsSopsKeyFileOverride(t *testing.T) {
	svc, fe, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	keyPath := filepath.Join(t.TempDir(), "prod.keys.txt")
	require.NoError(t, os.WriteFile(keyPath, []byte("key\n"), 0o600))
	t.Setenv("SOPS_AGE_KEY_FILE", keyPath)

	require.NoError(t, svc.Edit(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, keyPath, fe.calls[0].Env["SOPS_AGE_KEY_FILE"])
}

// Rekey seals the vault to the registered recipient alongside its existing
// ones (sops rotates the data key in place), and its raw stderr stays out
// of the terminal — the caller's remedy message is the operator's voice.
func TestRekeyRotatesInPlaceToRegisteredRecipient(t *testing.T) {
	svc, fe, root, rec := newTestService(t)
	enc := filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml")
	require.NoError(t, os.WriteFile(enc, []byte("enc\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))

	require.NoError(t, svc.Rekey(context.Background(), "dev"))

	require.Len(t, fe.calls, 1)
	assert.Equal(t, "sops", fe.calls[0].Name)
	args := strings.Join(fe.calls[0].Args, " ")
	assert.Contains(t, args, "-r --in-place")
	assert.Contains(t, args, "--add-age age1devpubkey")
	assert.Contains(t, args, enc)
	assert.Equal(t, filepath.Join(root, ".sops", "dev", "keys.txt"), fe.calls[0].Env["SOPS_AGE_KEY_FILE"])
	assert.Nil(t, fe.calls[0].Stderr, "raw sops stderr must not stream on the lost-key path")
	assert.Contains(t, rec.Output(), "OK: Encrypted secrets re-keyed")
}

func TestRekeyMissingPrereqs(t *testing.T) {
	svc, fe, root, _ := newTestService(t)

	err := svc.Rekey(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Encrypted secrets not found")
	assert.Empty(t, fe.calls)

	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
	err = svc.Rekey(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Age key not found")
	assert.Empty(t, fe.calls)
}

func TestGenerateSecretsTemplate(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	outStr, err := svc.GenerateSecretsTemplate()
	require.NoError(t, err)

	assert.Contains(t, outStr, "POSTGRES_PASSWORD: secret1")
	assert.Contains(t, outStr, "AUTHELIA_OIDC_KEY: |")
	assert.Contains(t, outStr, "BEGIN RSA PRIVATE KEY")
	// Protected/user-supplied fields are left empty for `secrets edit`.
	assert.Contains(t, outStr, "SMTP_PASSWORD: \"\"")
	assert.Contains(t, outStr, "B2_ACCOUNT_KEY: \"\"")
	assert.Contains(t, outStr, "DESEC_TOKEN: \"\"")
	// Fixed defaults come from the requirements table, not a local map.
	assert.Contains(t, outStr, "GRAFANA_ADMIN_USER: admin")
}

// The create path materializes the FULL schema — flipping a config knob
// later must find its key already present in the vault.
func TestGenerateSecretsTemplateCoversEverySchemaKey(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	outStr, err := svc.GenerateSecretsTemplate()
	require.NoError(t, err)

	secretsType := reflect.TypeOf(env.Secrets{})
	for i := 0; i < secretsType.NumField(); i++ {
		key := secretsType.Field(i).Tag.Get("json")
		require.NotEmpty(t, key)
		assert.Contains(t, outStr, key+":", "template missing schema key %q", key)
	}
}
