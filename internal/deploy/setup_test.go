package deploy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBootstrapper records the environment Setup asks to bootstrap.
type fakeBootstrapper struct {
	calledWith []string
	err        error
}

func (f *fakeBootstrapper) Encrypt(_ context.Context, envName string) error {
	f.calledWith = append(f.calledWith, envName)
	return f.err
}

// newTestSetupService builds a SetupService over a temp project layout with
// fakes for the secrets bootstrapper and age keygen.
func newTestSetupService(t *testing.T) (*SetupService, *fakeBootstrapper, string, *console.Recorder) {
	t.Helper()

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops.yaml"), []byte("creation_rules: []\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"), []byte("DOMAIN=dev.test\n"), 0o600))

	rec := &console.Recorder{}
	bs := &fakeBootstrapper{}
	svc := &SetupService{
		Paths:    project.At(root),
		Progress: rec,
		FS:       file.NewFileManager(),
		Secrets:  bs,
		keyGen:   env.NewMockKeyGenerator(),
	}
	return svc, bs, root, rec
}

func TestSetupBootstrapsEncryptedSecretsWithoutPlaintext(t *testing.T) {
	svc, bs, root, rec := newTestSetupService(t)

	res, err := svc.Setup(context.Background(), "newenv")
	require.NoError(t, err)

	// Age key materialized locally, recipient registered in .sops.yaml.
	require.FileExists(t, filepath.Join(root, ".sops", "newenv", "keys.txt"))
	sopsCfg, err := os.ReadFile(filepath.Join(root, ".sops.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(sopsCfg), "age1test")

	// Encrypted secrets delegated to the injected bootstrapper (create-only).
	assert.Equal(t, []string{"newenv"}, bs.calledWith)

	// No plaintext secrets file is ever written into the repository.
	assert.NoFileExists(t, filepath.Join(root, "secrets", "newenv", "secrets.yaml"))

	// Typed result carries what the caller needs for the next-steps block.
	assert.Equal(t, "newenv", res.EnvName)
	assert.Equal(t, filepath.Join(root, "deploy", "env", ".env.newenv"), res.EnvFile)

	got := rec.Output()
	assert.Contains(t, got, "WARN:   Back up this key")
	assert.Contains(t, got, "OK: Generated age keypair")
	assert.Contains(t, got, "OK: Created env file from dev template")
}

func TestSetupSkipsBootstrapWhenEncryptedExists(t *testing.T) {
	svc, bs, root, _ := newTestSetupService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.newenv.enc.yaml"), []byte("enc\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "newenv"), 0o700))
	// Write a keys.txt with a public key comment so ReadAgePublicKey can parse it
	keyContent := "# Age identity for newenv environment\n# Public key: age1existingkey\nAGE-SECRET-KEY-EXISTING\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "newenv", "keys.txt"), []byte(keyContent), 0o600))

	_, err := svc.Setup(context.Background(), "newenv")
	require.NoError(t, err)
	assert.Empty(t, bs.calledWith, "must not re-bootstrap when encrypted secrets already exist")
}

func TestSetupFailsWhenBootstrapFails(t *testing.T) {
	svc, bs, root, _ := newTestSetupService(t)
	bs.err = assert.AnError
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "newenv"), 0o700))
	// Write a keys.txt with a public key comment so ReadAgePublicKey can parse it
	keyContent := "# Age identity for newenv environment\n# Public key: age1existingkey\nAGE-SECRET-KEY-EXISTING\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "newenv", "keys.txt"), []byte(keyContent), 0o600))

	_, err := svc.Setup(context.Background(), "newenv")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to bootstrap encrypted secrets")
}

// The env file is the render manifest's artifact; setup only guarantees
// it exists. Without a rendered deploy/ tree the copy has no source — and
// for dev there is no source at all, so both paths must point at
// `env generate` instead of copying onto themselves.
func TestSetupDevEnvFileMissingPointsAtGenerate(t *testing.T) {
	svc, _, root, _ := newTestSetupService(t)
	require.NoError(t, os.Remove(filepath.Join(root, "deploy", "env", ".env.dev")))

	_, err := svc.Setup(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus env generate --all")
}

func TestSetupEnvFileCopyNeedsRenderedDev(t *testing.T) {
	svc, _, root, _ := newTestSetupService(t)
	require.NoError(t, os.Remove(filepath.Join(root, "deploy", "env", ".env.dev")))

	_, err := svc.Setup(context.Background(), "newenv")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dev env file")
	assert.Contains(t, err.Error(), "domus env generate --all")
}
