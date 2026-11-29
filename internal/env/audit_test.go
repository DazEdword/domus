package env

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeVaultLoader struct {
	cfg   *EnvConfig
	err   error
	calls int
}

func (f *fakeVaultLoader) Load(_ context.Context, _ EnvName) (*EnvConfig, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.cfg != nil {
		return f.cfg, nil
	}
	return &EnvConfig{}, nil
}

func lookAll(string) (string, error)  { return "/usr/bin/sops", nil }
func lookNone(string) (string, error) { return "", errors.New("not found") }

// allSetSecrets returns a vault with every field populated except the
// named json keys.
func allSetSecrets(empties ...string) Secrets {
	skip := map[string]bool{}
	for _, e := range empties {
		skip[e] = true
	}
	s := Secrets{}
	v := reflect.ValueOf(&s).Elem()
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		if !skip[t.Field(i).Tag.Get("json")] {
			v.Field(i).SetString("set")
		}
	}
	return s
}

func findFinding(rep *SecretsReport, key string) (SecretFinding, bool) {
	for _, f := range rep.Findings {
		if f.Key == key {
			return f, true
		}
	}
	return SecretFinding{}, false
}

// The two deployments the audit tests judge: dev with the Mailpit toggle
// (and no desec, no b2 repo), and a homelab where all three conditions
// fire. They mirror what project.yaml resolves to in the integration
// tests; the auditor never reads project.yaml itself.
var (
	auditDev = config.Deployment{
		Name:    "dev",
		SMTP:    config.SMTPConfig{Host: "smtp.internal"},
		Compose: config.ComposeConfig{Mailpit: true},
	}
	auditHomelab = config.Deployment{
		Name:       "homelab",
		RemoteHost: "home.example",
		SMTP:       config.SMTPConfig{Host: "smtp.example"},
		Restic:     config.ResticConfig{Repository: "b2://bucket/path"},
		Compose:    config.ComposeConfig{CaddyDesec: true},
	}
)

// auditFixture lays down the generate/setup artifacts for both
// environments, so the audit reaches the decrypt seam.
func auditFixture(t *testing.T) project.Paths {
	t.Helper()

	paths := project.At(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.EnvFile("dev")), 0o755))
	for _, e := range []string{"dev", "homelab"} {
		require.NoError(t, os.WriteFile(paths.EnvFile(e), []byte("DOMAIN=x\n"), 0o600))
		require.NoError(t, os.WriteFile(paths.SecretsFile(e), []byte("enc\n"), 0o600))
	}
	return paths
}

func newAuditor(t *testing.T, loader *fakeVaultLoader, lookPath func(string) (string, error)) (*Auditor, project.Paths) {
	t.Helper()

	paths := auditFixture(t)
	return &Auditor{Paths: paths, FS: file.NewFileManager(), Loader: loader, LookPath: lookPath}, paths
}

func TestAuditClassifiesRequiredOnly(t *testing.T) {
	aud, _ := newAuditor(t, &fakeVaultLoader{cfg: &EnvConfig{
		Secrets: allSetSecrets("DESEC_TOKEN", "SMTP_PASSWORD"),
	}}, lookAll)

	// dev: mailpit suppresses SMTP_PASSWORD; no desec, no b2 repo.
	dev, err := aud.Audit(context.Background(), &auditDev, "dev")
	require.NoError(t, err)
	assert.Equal(t, len(schemaKeys())-4, dev.Required)
	for _, key := range []string{"DESEC_TOKEN", "SMTP_PASSWORD", "B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"} {
		_, found := findFinding(dev, key)
		assert.False(t, found, "%q must not be judged on dev (mailpit, no desec, no b2)", key)
	}
	assert.True(t, dev.Complete(), "everything dev requires is set")

	// homelab: all three conditions fire, and every key is judged.
	home, err := aud.Audit(context.Background(), &auditHomelab, "homelab")
	require.NoError(t, err)
	assert.Equal(t, len(schemaKeys()), home.Required)
	for _, key := range []string{"DESEC_TOKEN", "SMTP_PASSWORD"} {
		f, found := findFinding(home, key)
		require.True(t, found, "%q required on homelab", key)
		assert.False(t, f.Set)
		assert.NotEmpty(t, f.Purpose, "user-supplied keys carry guidance")
	}
	for _, key := range []string{"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"} {
		f, found := findFinding(home, key)
		require.True(t, found, "%q required on homelab: b2:// repository", key)
		assert.True(t, f.Set, "seeded in the fixture: required AND satisfied")
	}
	assert.Len(t, home.Open, 2, "only the two unset keys are open work")
}

// The audit's preflight must name the repairing command when the vault is
// sealed to a foreign recipient, not surface sops' exit-128 stderr wall —
// this is the voice 'secrets check' and the walk's secrets row get.
func TestAuditForeignVaultPreflightsWithRemedy(t *testing.T) {
	aud, paths := newAuditor(t, &fakeVaultLoader{cfg: &EnvConfig{Secrets: allSetSecrets()}}, lookAll)
	require.NoError(t, UpdateSopsConfig(aud.FS, paths.SopsConfigFile(), "dev", "age1currentkey"))
	require.NoError(t, os.WriteFile(paths.SecretsFile("dev"), []byte(`data: ENC[AES256_GCM,data:fake]
sops:
    age:
        - recipient: age1lostkey
          enc: |
            ----
`), 0o600))

	loader := aud.Loader.(*fakeVaultLoader)
	_, err := aud.Audit(context.Background(), &auditDev, "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sealed to a different age key")
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
	assert.Zero(t, loader.calls, "the verdict lands before any decrypt is attempted")
}

func TestAuditTreatsWhitespaceAsUnset(t *testing.T) {
	sec := allSetSecrets()
	sec.ResticPassword = "   "
	aud, _ := newAuditor(t, &fakeVaultLoader{cfg: &EnvConfig{Secrets: sec}}, lookAll)

	dev, err := aud.Audit(context.Background(), &auditDev, "dev")
	require.NoError(t, err)
	f, found := findFinding(dev, "RESTIC_PASSWORD")
	require.True(t, found)
	assert.False(t, f.Set, "whitespace-only is unset, not a secret")
}

func TestAuditToolingMissingIsNotAVerdict(t *testing.T) {
	loader := &fakeVaultLoader{}
	aud, _ := newAuditor(t, loader, lookNone)

	_, err := aud.Audit(context.Background(), &auditDev, "dev")
	var te *ToolingError
	require.ErrorAs(t, err, &te)
	assert.Contains(t, err.Error(), "sops not found on PATH")
	assert.Contains(t, err.Error(), "domus control install")
	assert.Equal(t, 0, loader.calls, "no spawn attempted")
}

func TestAuditPreflightNamesTheCompletingStage(t *testing.T) {
	paths := project.At(t.TempDir())
	aud := &Auditor{Paths: paths, FS: file.NewFileManager(),
		Loader: &fakeVaultLoader{}, LookPath: lookAll}

	// Nothing rendered and nothing scaffolded: generation is the earlier
	// stage, so it gets the pointer.
	err := aud.Preflight("dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus env generate")

	// Generated env file, un-scaffolded vault: setup is the open stage.
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.EnvFile("dev")), 0o755))
	require.NoError(t, os.WriteFile(paths.EnvFile("dev"), []byte("DOMAIN=x\n"), 0o600))
	err = aud.Preflight("dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
}

// The report counts must survive the whitespace/derivation split: dev
// excludes exactly the four conditionally-required keys that are off.
func TestAuditRequiredCounts(t *testing.T) {
	aud, _ := newAuditor(t, &fakeVaultLoader{cfg: &EnvConfig{
		Secrets: allSetSecrets("POSTGRES_PASSWORD"),
	}}, lookAll)

	dev, err := aud.Audit(context.Background(), &auditDev, "dev")
	require.NoError(t, err)
	require.Len(t, dev.Open, 1)
	assert.Equal(t, "POSTGRES_PASSWORD", dev.Open[0].Key,
		"an always-required key found empty is open work even when it should have been seeded")
	assert.Equal(t, len(schemaKeys())-4, dev.Required)
}
