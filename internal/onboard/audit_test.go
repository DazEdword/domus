package onboard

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

	r := NewResolver(project.At(auditFixture(t)), "")
	r.Loader = loader
	r.LookPath = lookPath
	// Scripted control verdict: audit tests audit audits, never this host.
	r.Control = fakeControl{rep: controlAllReady()}
	return r
}

// What the resolver adds on top of the env-layer audit (classified
// findings, preflight remedies, tooling states — pinned in
// internal/env/audit_test.go): project.yaml resolution into a deployment,
// the per-run decrypt memoization, and the checklist-row verdicts.

func TestAuditSecretsResolvesDeploymentFromProject(t *testing.T) {
	r := newAuditResolver(t, &fakeLoader{cfg: &env.EnvConfig{
		Secrets: allSetSecrets("DESEC_TOKEN", "SMTP_PASSWORD"),
	}}, lookAll)

	dev, err := r.AuditSecrets(context.Background(), "dev")
	require.NoError(t, err)
	assert.Equal(t, "dev", dev.Env)
	assert.True(t, dev.Complete(), "mailpit suppresses SMTP_PASSWORD on dev")

	home, err := r.AuditSecrets(context.Background(), "homelab")
	require.NoError(t, err)
	assert.Len(t, home.Open, 2, "the resolved homelab deployment requires desec + smtp")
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

func TestAuditSecretsRejectsUnknownEnv(t *testing.T) {
	loader := &fakeLoader{}
	r := newAuditResolver(t, loader, lookAll)

	_, err := r.AuditSecrets(context.Background(), "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
	assert.Equal(t, 0, loader.calls, "the lookup fails before any decrypt")
}

// The resolver must carry the env audit's remedy voice through to the
// walk: '--stage secrets' gets guidance, not a sops wall.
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
	r := NewResolver(paths, "")
	r.Loader = loader
	r.LookPath = lookAll

	_, err := r.AuditSecrets(context.Background(), "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sealed to a different age key")
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
	assert.Zero(t, loader.calls, "the verdict lands before any decrypt is attempted")
}

func TestAuditSecretsToolingMissingIsUnverified(t *testing.T) {
	loader := &fakeLoader{}
	r := newAuditResolver(t, loader, lookNone)

	_, err := r.AuditSecrets(context.Background(), "dev")
	var te *env.ToolingError
	require.ErrorAs(t, err, &te)
	assert.Contains(t, err.Error(), "sops not found on PATH")
	assert.Equal(t, 0, loader.calls, "no spawn attempted")

	row := r.checkSecrets(context.Background(), byID[Secrets], "dev")
	assert.Equal(t, Unverified, row.Status, "absent tooling is never a vault verdict")
	assert.Empty(t, row.Hint, "unverified rows advertise no command")
	assert.Contains(t, row.Detail, "sops")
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
