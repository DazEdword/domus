package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Phase 0 contract: the table is the deliverable; guidance never fails.

func TestDeployBootstrapCheckRendersGuidance(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "deploy", "bootstrap", "--check", "--dir", root, "--plain")
	require.NoError(t, err, "--check must exit 0 while steps are guidance-only")

	assert.Contains(t, out, "Bootstrap: dev — 13 first-startup steps (0 automatable in this build)")
	assert.Contains(t, out, "guidance")
	assert.Contains(t, out, "auth/lldap-admin")
	assert.Contains(t, out, "domus backup run -e <env>")
}

func TestDeployBootstrapNarrowsToOneStep(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "", "deploy", "bootstrap", "--step", "smtp-proof", "--dir", root, "--plain")
	require.NoError(t, err)
	assert.Contains(t, out, "mail/smtp-proof")
	assert.NotContains(t, out, "auth/lldap-admin")

	_, err = run(t, "", "deploy", "bootstrap", "--step", "nope", "--dir", root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown bootstrap step")
}

func TestDeployBootstrapInteractivePhase0Note(t *testing.T) {
	root := fakeProject(t)

	// Piped input = no editor/TTY; Phase 0 must say the table IS the
	// checklist rather than fake an offer.
	out, err := run(t, "", "deploy", "bootstrap", "--dir", root, "--plain")
	require.NoError(t, err)
	assert.Contains(t, out, "No steps are automatable yet")
}
