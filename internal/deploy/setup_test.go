package deploy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBootstrapper records the environment Setup asks to bootstrap or re-key.
type fakeBootstrapper struct {
	calledWith  []string
	rekeyCalled []string
	err         error
	rekeyErr    error
}

func (f *fakeBootstrapper) Encrypt(_ context.Context, envName string) error {
	f.calledWith = append(f.calledWith, envName)
	return f.err
}

func (f *fakeBootstrapper) Rekey(_ context.Context, envName string) error {
	f.rekeyCalled = append(f.rekeyCalled, envName)
	return f.rekeyErr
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
	assert.Empty(t, bs.rekeyCalled, "an unparseable vault defers its verdict to the decrypt probe")
}

// writeSealedVault drops an encrypted secrets file whose sops metadata is
// sealed to the given recipients (the metadata block is plaintext — this
// writes no real secret material).
func writeSealedVault(t *testing.T, path string, recipients ...string) {
	t.Helper()

	var sb strings.Builder
	sb.WriteString("data: ENC[AES256_GCM,data:fake]\nsops:\n    age:\n")
	for _, r := range recipients {
		fmt.Fprintf(&sb, "        - recipient: %s\n          enc: |\n            ----\n", r)
	}
	require.NoError(t, os.WriteFile(path, []byte(sb.String()), 0o600))
}

// setupSealedKeys lays down an existing env whose registered key is
// age1existingkey; returns the project root's vault path via svc.
func setupExistingKey(t *testing.T, root, envName string) string {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", envName), 0o700))
	keyContent := "# Age identity for " + envName + " environment\n# Public key: age1existingkey\nAGE-SECRET-KEY-EXISTING\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", envName, "keys.txt"), []byte(keyContent), 0o600))
	return filepath.Join(root, "deploy", "env", "secrets."+envName+".enc.yaml")
}

// A vault left behind by a regenerated age keypair (sealed to a recipient
// the current keys.txt cannot open alone) is repaired in place: re-key,
// never discard.
func TestSetupRekeysVaultSealedElsewhere(t *testing.T) {
	svc, bs, root, rec := newTestSetupService(t)
	enc := setupExistingKey(t, root, "newenv")
	writeSealedVault(t, enc, "age1foreignkey")

	_, err := svc.Setup(context.Background(), "newenv")
	require.NoError(t, err)

	assert.Empty(t, bs.calledWith, "must not re-bootstrap a vault that exists")
	assert.Equal(t, []string{"newenv"}, bs.rekeyCalled)
	got := rec.Output()
	assert.Contains(t, got, "sealed to a different age key")
}

// A vault already sealed to the registered recipient is left completely
// alone.
func TestSetupLeavesCoherentVaultAlone(t *testing.T) {
	svc, bs, root, _ := newTestSetupService(t)
	enc := setupExistingKey(t, root, "newenv")
	writeSealedVault(t, enc, "age1foreignkey", "age1existingkey")

	_, err := svc.Setup(context.Background(), "newenv")
	require.NoError(t, err)

	assert.Empty(t, bs.calledWith)
	assert.Empty(t, bs.rekeyCalled)
}

// When even the re-key cannot open the vault, the old private key is gone;
// the error must name both remedies instead of dying in sops' stderr.
func TestSetupRekeyFailureNamesBothRemedies(t *testing.T) {
	svc, bs, root, _ := newTestSetupService(t)
	enc := setupExistingKey(t, root, "newenv")
	writeSealedVault(t, enc, "age1foreignkey")
	bs.rekeyErr = assert.AnError

	_, err := svc.Setup(context.Background(), "newenv")
	require.Error(t, err)

	assert.Contains(t, err.Error(), "sealed to a key this machine cannot open")
	assert.Contains(t, err.Error(), "restore the matching .sops/newenv/keys.txt")
	assert.Contains(t, err.Error(), "rm "+enc)
	assert.Contains(t, err.Error(), "domus deploy setup -e newenv")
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

	// The env file is a precondition checked before anything is written:
	// a doomed setup leaves no half-scaffolded vault behind.
	assert.NoFileExists(t, filepath.Join(root, ".sops", "newenv", "keys.txt"))
	assert.NoFileExists(t, filepath.Join(root, "deploy", "env", "secrets.newenv.enc.yaml"))
	sopsCfg, err := os.ReadFile(filepath.Join(root, ".sops.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, string(sopsCfg), "newenv")
}
