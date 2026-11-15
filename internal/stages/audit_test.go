package stages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLoader struct {
	cfg   *env.EnvConfig
	err   error
	calls int
}

func (f *fakeLoader) Load(_ context.Context, _ env.EnvName) (*env.EnvConfig, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.cfg != nil {
		return f.cfg, nil
	}
	return &env.EnvConfig{}, nil
}

func lookAll(string) (string, error)  { return "/usr/bin/sops", nil }
func lookNone(string) (string, error) { return "", errors.New("not found") }

// allSetSecrets returns a vault with every field populated except the
// named json keys.
func allSetSecrets(empties ...string) env.Secrets {
	skip := map[string]bool{}
	for _, e := range empties {
		skip[e] = true
	}
	s := env.Secrets{}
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

const auditProjectYAML = `shared:
  branding:
    project_name: Audit Home
    project_slug: audithome
environments:
  dev:
    name: dev
    smtp:
      host: smtp.internal
    compose:
      mailpit: true
  homelab:
    name: homelab
    remote_host: "home.example"
    smtp:
      host: smtp.example
    restic:
      repository: "b2://bucket/path"
    compose:
      caddy_desec: true
`

// auditFixture lays down project.yaml plus the generate/setup artifacts
// for both environments, so the audit reaches the decrypt seam.
func auditFixture(t *testing.T) string {
	t.Helper()

	root := writeProjectYAML(t, auditProjectYAML)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	for _, e := range []string{"dev", "homelab"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env."+e), []byte("DOMAIN=x\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets."+e+".enc.yaml"), []byte("enc\n"), 0o600))
	}
	return root
}

func newAuditResolver(t *testing.T, loader *fakeLoader, lookPath func(string) (string, error)) *Resolver {
	t.Helper()

	r := New(project.At(auditFixture(t)), "")
	r.Loader = loader
	r.LookPath = lookPath
	return r
}

func TestAuditSecretsClassifiesRequiredOnly(t *testing.T) {
	r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{
		Secrets: allSetSecrets("DESEC_TOKEN", "SMTP_PASSWORD"),
	}}, lookAll)

	// dev: mailpit suppresses SMTP_PASSWORD; no desec, no b2 repo.
	dev, err := r.AuditSecrets(context.Background(), "dev")
	require.NoError(t, err)
	assert.Equal(t, len(schemaKeys())-4, dev.Required)
	for _, key := range []string{"DESEC_TOKEN", "SMTP_PASSWORD", "B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"} {
		_, found := findFinding(dev, key)
		assert.False(t, found, "%q must not be judged on dev (mailpit, no desec, no b2)", key)
	}
	assert.True(t, dev.Complete(), "everything dev requires is set")

	// homelab: all three conditions fire, and every key is judged.
	home, err := r.AuditSecrets(context.Background(), "homelab")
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
// this is the voice '--stage secrets' and 'secrets check' get.
func TestAuditSecretsForeignVaultPreflightsWithRemedy(t *testing.T) {
	root := auditFixture(t)
	paths := project.At(root)
	require.NoError(t, env.UpdateSopsConfig(file.NewFileManager(), paths.SopsConfigFile(), "dev", "age1currentkey"))
	require.NoError(t, os.WriteFile(paths.SecretsFile("dev"), []byte(`data: ENC[AES256_GCM,data:fake]
sops:
    age:
        - recipient: age1lostkey
          enc: |
            ----
`), 0o600))

	loader := &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r := New(paths, "")
	r.Loader = loader
	r.LookPath = lookAll

	_, err := r.AuditSecrets(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sealed to a different age key")
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
	assert.Zero(t, loader.calls, "the verdict lands before any decrypt is attempted")
}

func TestAuditSecretsTreatsWhitespaceAsUnset(t *testing.T) {
	sec := allSetSecrets()
	sec.ResticPassword = "   "
	r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{Secrets: sec}}, lookAll)

	dev, err := r.AuditSecrets(context.Background(), "dev")
	require.NoError(t, err)
	f, found := findFinding(dev, "RESTIC_PASSWORD")
	require.True(t, found)
	assert.False(t, f.Set, "whitespace-only is unset, not a secret")
}

func TestAuditSecretsDecryptsOncePerRun(t *testing.T) {
	loader := &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r := newAuditResolver(t, loader, lookAll)

	_, err := r.AuditSecrets(context.Background(), "homelab")
	require.NoError(t, err)
	_, err = r.AuditSecrets(context.Background(), "homelab")
	require.NoError(t, err)
	assert.Equal(t, 1, loader.calls, "perf trick #2: one decrypt per environment per run")
}

func TestAuditSecretsToolingMissingIsUnverified(t *testing.T) {
	loader := &fakeLoader{}
	r := newAuditResolver(t, loader, lookNone)

	_, err := r.AuditSecrets(context.Background(), "dev")
	var te *ToolingError
	require.ErrorAs(t, err, &te)
	assert.Contains(t, err.Error(), "sops not found on PATH")
	assert.Contains(t, err.Error(), "install it")
	assert.Equal(t, 0, loader.calls, "no spawn attempted")

	row := r.checkSecrets(context.Background(), byID[Secrets], "dev")
	assert.Equal(t, Unverified, row.Status, "absent tooling is never a vault verdict")
	assert.Empty(t, row.Hint, "unverified rows advertise no command")
	assert.Contains(t, row.Detail, "sops")
}

func TestAuditSecretsPreflightNamesTheCompletingStage(t *testing.T) {
	root := writeProjectYAML(t, auditProjectYAML)
	r := New(project.At(root), "")
	r.Loader = &fakeLoader{}
	r.LookPath = lookAll

	// Nothing rendered and nothing scaffolded: generation is the earlier
	// stage, so it gets the pointer.
	_, err := r.AuditSecrets(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus env generate")

	// Generated env file, un-scaffolded vault: setup is the open stage.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"), []byte("DOMAIN=x\n"), 0o600))
	_, err = r.AuditSecrets(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
}

func TestAuditSecretsRejectsUnknownEnv(t *testing.T) {
	loader := &fakeLoader{}
	r := newAuditResolver(t, loader, lookAll)

	_, err := r.AuditSecrets(context.Background(), "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
	assert.Equal(t, 0, loader.calls, "the lookup fails before any decrypt")
}

func TestCheckSecretsRows(t *testing.T) {
	t.Run("all set", func(t *testing.T) {
		r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}, lookAll)
		row := r.checkSecrets(context.Background(), byID[Secrets], "dev")
		assert.Equal(t, Done, row.Status)
		assert.Contains(t, row.Detail, "required secrets set")
	})
	t.Run("open keys", func(t *testing.T) {
		r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{
			Secrets: allSetSecrets("DESEC_TOKEN", "SMTP_PASSWORD"),
		}}, lookAll)
		row := r.checkSecrets(context.Background(), byID[Secrets], "homelab")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "2 of ")
		assert.Contains(t, row.Detail, "required secrets unset")
		assert.Equal(t, "domus secrets check -e homelab", row.Hint)
	})
	t.Run("decrypt failure is missing", func(t *testing.T) {
		r := newAuditResolver(t, &fakeLoader{err: errors.New("sops: failed to decrypt")}, lookAll)
		row := r.checkSecrets(context.Background(), byID[Secrets], "dev")
		assert.Equal(t, Missing, row.Status, "a vault that does not decrypt genuinely fails the condition")
		assert.Contains(t, row.Detail, "decrypt")
		assert.Equal(t, "domus secrets check -e dev", row.Hint)
	})
}

// The report counts must survive the whitespace/derivation split: dev
// excludes exactly the four conditionally-required keys that are off.
func TestAuditRequiredCounts(t *testing.T) {
	r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets("POSTGRES_PASSWORD")}}, lookAll)

	dev, err := r.AuditSecrets(context.Background(), "dev")
	require.NoError(t, err)
	require.Len(t, dev.Open, 1)
	assert.Equal(t, "POSTGRES_PASSWORD", dev.Open[0].Key,
		"an always-required key found empty is open work even when it should have been seeded")
	assert.Equal(t, len(schemaKeys())-4, dev.Required)
}
