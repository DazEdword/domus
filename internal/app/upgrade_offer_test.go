package app

// offerPostUpgrade tests: the upgrade tail that completes a service the
// build just bundled — secrets the existing vault never heard of (offered,
// confirmed, sealed via sops --set) and first-startup steps nobody has
// verified. Both halves are config-vs-state diffs; nothing here touches a
// live stack.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/state"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type captureExec struct {
	calls [][]string
}

func (c *captureExec) RunStream(_ context.Context, _ command.StreamOptions, name string, args ...string) error {
	c.calls = append(c.calls, append([]string{name}, args...))
	return nil
}

type cannedLoader struct{ cfg *env.EnvConfig }

func (l cannedLoader) Load(context.Context, env.EnvName) (*env.EnvConfig, error) { return l.cfg, nil }

// vaultMissing blanks the named schema secrets inside an otherwise-complete
// dev vault; the service files (key + encrypted vault) are laid down so
// PlanFill's preconditions pass without a real sops.
func vaultMissing(blank ...string) *env.EnvConfig {
	skip := map[string]bool{}
	for _, k := range blank {
		skip[k] = true
	}
	cfg := &env.EnvConfig{}
	v := reflect.ValueOf(&cfg.Secrets).Elem()
	for i := 0; i < v.NumField(); i++ {
		if !skip[v.Type().Field(i).Tag.Get("json")] {
			v.Field(i).SetString("already-set")
		}
	}
	return cfg
}

func fillSession(t *testing.T, cfg *env.EnvConfig) (*Session, *secrets.Service, *captureExec) {
	t.Helper()
	root := fakeProject(t)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "dev"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"), []byte("AGE-SECRET-KEY-1DEV\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), []byte("enc\n"), 0o600))

	streams := console.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	svc := secrets.NewService(project.At(root), console.Nop, streams)
	fe := &captureExec{}
	svc.Exec = fe
	svc.KeyGen = env.NewMockKeyGenerator()
	svc.SecretGen = env.NewMockSecretGenerator()
	svc.Auditor = &env.Auditor{
		Loader:   cannedLoader{cfg: cfg},
		LookPath: func(string) (string, error) { return "/usr/bin/sops", nil },
	}

	ui := &recordingUI{}
	s := &Session{UI: ui, Paths: project.At(root), Streams: streams}
	return s, svc, fe
}

func TestOfferPostUpgradeFillsOnConfirm(t *testing.T) {
	s, svc, fe := fillSession(t, vaultMissing("VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"))
	ui := s.UI.(*recordingUI)
	ui.replies = []string{"y"} // dev only; prod has no vault and is skipped silently

	offerPostUpgrade(context.Background(), s, svc, &state.State{}, false)

	require.Len(t, fe.calls, 2, "one sops pass per key (--set is single-valued)")
	assert.Equal(t, "sops", fe.calls[0][0])
	assert.Contains(t, strings.Join(fe.calls[0], " "), "--in-place")
	assert.Contains(t, strings.Join(fe.calls[0], " "), `--set ["VAULTWARDEN_DB_PASSWORD"] `)
	assert.Contains(t, strings.Join(fe.calls[1], " "), `--set ["VAULTWARDEN_OIDC_SECRET"] `)
	assert.Contains(t, ui.output(), "Sealed 2 missing secret(s) for dev")
	assert.Contains(t, ui.output(), "VAULTWARDEN_DB_PASSWORD")
}

func TestOfferPostUpgradeDeclineLeavesVaultAndNotesThePathBack(t *testing.T) {
	s, svc, fe := fillSession(t, vaultMissing("VAULTWARDEN_DB_PASSWORD", "VAULTWARDEN_OIDC_SECRET"))
	ui := s.UI.(*recordingUI)
	ui.replies = []string{""} // decline

	offerPostUpgrade(context.Background(), s, svc, &state.State{}, false)

	assert.Empty(t, fe.calls, "no consent, no writes")
	assert.Contains(t, ui.output(), "Skipped secrets for dev")
	assert.Contains(t, ui.output(), "domus secrets fill -e dev")
}

func TestOfferPostUpgradeYesSkipsThePrompt(t *testing.T) {
	s, svc, fe := fillSession(t, vaultMissing("VAULTWARDEN_DB_PASSWORD"))
	ui := s.UI.(*recordingUI) // no replies scripted: only autoYes can proceed

	offerPostUpgrade(context.Background(), s, svc, &state.State{}, true)

	require.Len(t, fe.calls, 1)
	assert.Contains(t, ui.output(), "Sealed 1 missing secret(s) for dev")
}

// The steps half: recorded steps vs the registry this build derives from
// the manifest. fakeProject's dev enables every optional service (absence =
// default), so a full record except vaultwarden-sso must read as exactly
// one new step, and no record at all as "confirm first" — never as new
// work invented by the upgrade.
func TestOfferPostUpgradeSurfacesNewSteps(t *testing.T) {
	s, svc, _ := fillSession(t, vaultMissing()) // nothing missing: fills stay silent
	ui := s.UI.(*recordingUI)

	// Record every registered step except the vault's: the exact shape of a
	// project bootstrapped before the service was bundled.
	var converged []string
	for _, st := range deploy.Steps(nil) {
		if st.ID != "vaultwarden-sso" {
			converged = append(converged, st.ID)
		}
	}
	st := &state.State{BootstrapSteps: map[string][]string{"dev": converged}}

	offerPostUpgrade(context.Background(), s, svc, st, false)

	out := ui.output()
	assert.NotContains(t, out, "Sealed", "a complete vault earns no prompt")
	assert.Contains(t, out, "1 new first-startup step(s) for dev (vaultwarden-sso)")
	assert.Contains(t, out, "domus deploy bootstrap -e dev")
	assert.Contains(t, out, "No first-startup verification recorded for prod",
		"an env with no record gets the honest 'confirm first' line, not a step list")
}
