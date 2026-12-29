package secrets

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/env"
)

// fakeVaultLoader stands in for the sops-backed Loader: the decrypted
// vault, as a typed struct, without a binary.
type fakeVaultLoader struct {
	cfg *env.EnvConfig
	err error
}

func (f *fakeVaultLoader) Load(context.Context, env.EnvName) (*env.EnvConfig, error) {
	return f.cfg, f.err
}

func writeDevVault(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "dev"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))
}

// fillService lays down the dev key + vault files and points the Auditor's
// decrypt seam at a canned vault.
func fillService(t *testing.T, cfg *env.EnvConfig) (*Service, *fakeExec) {
	t.Helper()
	svc, fe, root, _ := newTestService(t)
	writeDevVault(t, root)
	svc.Auditor = &env.Auditor{
		Loader:   &fakeVaultLoader{cfg: cfg},
		LookPath: func(string) (string, error) { return "/usr/bin/sops", nil },
	}
	return svc, fe
}

// vaultWith builds an EnvConfig where every schema secret is set except the
// named ones — the exact shape of a vault predating a bundled service.
func vaultWith(blank ...string) *env.EnvConfig {
	skip := map[string]bool{}
	for _, k := range blank {
		skip[k] = true
	}
	cfg := &env.EnvConfig{}
	v := reflect.ValueOf(&cfg.Secrets).Elem()
	for i := 0; i < v.NumField(); i++ {
		if skip[v.Type().Field(i).Tag.Get("json")] {
			continue
		}
		v.Field(i).SetString("already-set")
	}
	return cfg
}

func TestPlanFillMintsTheGap(t *testing.T) {
	svc, _ := fillService(t, vaultWith("VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"))

	plan, err := svc.PlanFill(context.Background(), "dev")
	require.NoError(t, err)
	assert.Equal(t, []string{"VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"}, plan.Sealed,
		"only the blank mintables are planned; set values are sacred")
	assert.Empty(t, plan.AwaitingInput, "operator keys that are already set are never reported")
}

func TestPlanFillReportsOperatorKeysThroughTheGates(t *testing.T) {
	// A project whose dev relay is real (host set, no mailpit) owes an
	// SMTP_PASSWORD the schema cannot mint.
	svc, _, root, _ := newTestService(t)
	writeDevVault(t, root)
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte(`shared:
  subdomains:
    auth: auth
environments:
  dev:
    name: dev
    domain: dev.test
    smtp:
      host: smtp.dev.test
      port: 587
`), 0o600))
	svc.Auditor = &env.Auditor{
		Loader:   &fakeVaultLoader{cfg: vaultWith("SMTP_PASSWORD", "VAULTWARDEN_DB_PASSWORD")},
		LookPath: func(string) (string, error) { return "/usr/bin/sops", nil },
	}

	plan, err := svc.PlanFill(context.Background(), "dev")
	require.NoError(t, err)
	assert.Contains(t, plan.AwaitingInput, "SMTP_PASSWORD", "a gated operator key is named, never invented")
	assert.Contains(t, plan.Sealed, "VAULTWARDEN_DB_PASSWORD")
	assert.NotContains(t, plan.Sealed, "SMTP_PASSWORD")
}

func TestApplyFillSealsInPlaceWithSopsSet(t *testing.T) {
	svc, fe := fillService(t, vaultWith("VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"))

	plan, err := svc.PlanFill(context.Background(), "dev")
	require.NoError(t, err)
	require.NoError(t, svc.ApplyFill(context.Background(), plan))

	// One sops pass per key: --set is single-valued, so batching would seal
	// only the last. Each pass re-encrypts in place to keep the recipients.
	require.Len(t, fe.calls, 2, "one sops invocation per key")
	joined := []string{strings.Join(fe.calls[0].Args, " "), strings.Join(fe.calls[1].Args, " ")}
	for _, call := range fe.calls {
		assert.Equal(t, "sops", call.Name)
		assert.Contains(t, strings.Join(call.Args, " "), "--in-place", "recipient metadata survives")
	}
	assert.Contains(t, joined[0], `--set ["VAULTWARDEN_DB_PASSWORD"] `, "space-separated path+value, no comma")
	assert.Contains(t, joined[1], `--set ["VAULTWARDEN_OIDC_SECRET"] `)
	assert.Equal(t, svc.ageKeyPath("dev"), fe.calls[0].Env["SOPS_AGE_KEY_FILE"])
}

func TestFillIsIdempotent(t *testing.T) {
	svc, fe := fillService(t, vaultWith("VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"))

	plan, err := svc.PlanFill(context.Background(), "dev")
	require.NoError(t, err)
	require.NoError(t, svc.ApplyFill(context.Background(), plan))
	require.Len(t, fe.calls, 2, "two keys, two passes")

	// Re-plan against the filled vault: nothing missing, nothing written.
	svc.Auditor = &env.Auditor{
		Loader:   &fakeVaultLoader{cfg: vaultWith()},
		LookPath: func(string) (string, error) { return "/usr/bin/sops", nil },
	}
	again, err := svc.PlanFill(context.Background(), "dev")
	require.NoError(t, err)
	assert.Empty(t, again.Sealed)
	require.NoError(t, svc.ApplyFill(context.Background(), again))
	assert.Len(t, fe.calls, 2, "an empty plan never touches the file")
}

func TestPlanFillNeedsAnExistingVault(t *testing.T) {
	svc, fe, root, _ := newTestService(t) // key, but no vault file
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("key\n"), 0o600))

	_, err := svc.PlanFill(context.Background(), "dev")
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.Empty(t, fe.calls, "a missing vault is 'deploy setup' territory, never a fill")
}
