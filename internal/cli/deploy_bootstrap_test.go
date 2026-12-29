package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixture project has no generated env/vault, so every run here is
// the degraded table: honest "unverified" states, never a fake verdict.

func TestDeployBootstrapCheckRendersDegradedTable(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "deploy", "bootstrap", "--check", "--dir", root, "--plain")
	require.NoError(t, err, "--check must exit 0 even with no verdicts to show")

	assert.Contains(t, out, "Bootstrap: dev — 6 first-startup steps")
	assert.Contains(t, out, "Step status unavailable")
	assert.Contains(t, out, "db/pg-databases")
	assert.Contains(t, out, "auth/lldap-admin")
	assert.Contains(t, out, "backup/backup-init")
	assert.Contains(t, out, "passwords/vaultwarden-sso")
	assert.Contains(t, out, "unverified")
}

func TestDeployBootstrapNarrowsToOneStep(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "deploy", "bootstrap", "--step", "photos-admin", "--check", "--dir", root, "--plain")
	require.NoError(t, err)
	assert.Contains(t, out, "photos/photos-admin")
	assert.NotContains(t, out, "auth/lldap-admin")

	_, err = run(t, "", "deploy", "bootstrap", "--step", "nope", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown bootstrap step")
}

func TestDeployBootstrapWithoutVaultRefusesToRun(t *testing.T) {
	root := fakeProject(t)

	// Running needs the deployment and the vault; the table still prints
	// and the error names what to repair.
	out, err := run(t, "", "deploy", "bootstrap", "--dir", root, "--plain")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "need the deployment and vault")
	assert.Contains(t, out, "Step status unavailable")
}
