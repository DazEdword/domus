//go:build integration

package integration

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rotateIdentity replaces .sops/<env>/keys.txt with a fresh keypair (the
// state a deleted-and-regenerated identity leaves behind) and registers the
// new public key in .sops.yaml. keepOld appends the retired secret key to
// the identity file — the "operator rescued the old key" variant. It
// returns the new public key and the old secret block.
func rotateIdentity(t *testing.T, sb sandbox, keepOld bool) (newPub, oldPriv string) {
	t.Helper()

	data, err := os.ReadFile(sb.ageKey)
	require.NoError(t, err)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "AGE-SECRET-KEY-") {
			oldPriv = line
		}
	}
	require.NotEmpty(t, oldPriv)
	require.NoError(t, os.Remove(sb.ageKey), "age-keygen refuses to overwrite the retired identity")

	newPub = genAgeKey(t, sb.ageKey)
	if keepOld {
		f, err := os.OpenFile(sb.ageKey, os.O_APPEND|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = f.WriteString("\n")
		require.NoError(t, err)
		_, err = f.WriteString(oldPriv)
		require.NoError(t, err)
		_, err = f.WriteString("\n")
		require.NoError(t, err)
		require.NoError(t, f.Close())
	}
	require.NoError(t, os.WriteFile(filepath.Join(sb.root, ".sops.yaml"),
		[]byte(sopsConfigFor(sb.envName, newPub)), 0o644))
	return newPub, oldPriv
}

// TestSetupRekeysRescuedVault pins the repair path: the vault is sealed to
// a retired key, .sops.yaml registers the new one, and the retired identity
// was rescued into keys.txt. deploy setup re-keys in place (values survive,
// the foreign recipient keeps access) instead of warning and moving on, and
// the loader reads the vault again.
func TestSetupRekeysRescuedVault(t *testing.T) {
	sb := newSandbox(t, "dev")
	require.NoError(t, newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev"))
	rotateIdentity(t, sb, true)

	before, err := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root).Load(context.Background(), env.EnvDev)
	require.NoError(t, err, "the rescued identity still opens the old vault")

	rec := &console.Recorder{}
	svc := deploy.NewSetupService(project.At(sb.root), rec,
		console.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	_, err = svc.Setup(context.Background(), "dev")
	require.NoError(t, err)

	got := rec.Output()
	assert.Contains(t, got, "sealed to a different age key")
	assert.Contains(t, got, "OK: Encrypted secrets re-keyed")

	raw, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), sb.recipient, "the retired recipient keeps access (re-key adds, never discards)")

	after, err := env.NewLoader(&command.Manager{Dir: sb.root}, sb.root).Load(context.Background(), env.EnvDev)
	require.NoError(t, err, "the new key must read the re-keyed vault")
	assert.Equal(t, before.Secrets.PostgresPassword, after.Secrets.PostgresPassword,
		"re-key must preserve every value")
}

// TestSetupNamesBothRemediesForLostKey pins the unrecoverable path — the
// exact demo-project failure: vault sealed to a key nobody holds anymore.
// Setup fails with the two remedies (restore keys.txt, or discard and
// re-seal), never sops' raw exit-128 wall, and leaves the vault untouched.
func TestSetupNamesBothRemediesForLostKey(t *testing.T) {
	sb := newSandbox(t, "dev")
	require.NoError(t, newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev"))
	newPub, _ := rotateIdentity(t, sb, false)

	before, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)

	svc := deploy.NewSetupService(project.At(sb.root), console.Nop,
		console.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	_, err = svc.Setup(context.Background(), "dev")
	require.Error(t, err)

	assert.Contains(t, err.Error(), "sealed to a key this machine cannot open")
	assert.Contains(t, err.Error(), "restore the matching .sops/dev/keys.txt")
	assert.Contains(t, err.Error(), "rm "+sb.encFile)
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")

	after, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "a failed re-key must not touch the vault")
	assert.NotContains(t, string(after), newPub)
}

// TestSetupLeavesCoherentVaultAloneWithRealSops is the identity guarantee:
// nothing about a healthy vault changes when setup re-runs.
func TestSetupLeavesCoherentVaultAloneWithRealSops(t *testing.T) {
	sb := newSandbox(t, "dev")
	require.NoError(t, newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev"))

	before, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)

	svc := deploy.NewSetupService(project.At(sb.root), console.Nop,
		console.Streams{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}})
	_, err = svc.Setup(context.Background(), "dev")
	require.NoError(t, err)

	after, err := os.ReadFile(sb.encFile)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "a sealed-to-right-key vault must be byte-identical after setup")
}

// TestAuditPreflightsForeignVaultEndToEnd proves the checklist voice the
// onboarding walk shows: with a lost-key vault in place, the audit names
// 'domus deploy setup' as the completing command instead of leaking sops'
// stderr into the row/note.
func TestAuditPreflightsForeignVaultEndToEnd(t *testing.T) {
	sb := newSandbox(t, "dev")
	require.NoError(t, newService(sb.root, &bytes.Buffer{}).Encrypt(context.Background(), "dev"))
	rotateIdentity(t, sb, false)

	rep, err := onboard.NewResolver(project.At(sb.root), "").AuditSecrets(context.Background(), "dev")
	require.Error(t, err)
	assert.Nil(t, rep)
	assert.Contains(t, err.Error(), "sealed to a different age key")
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
}
