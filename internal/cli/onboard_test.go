package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnboardWithoutTerminalShowsChecklist(t *testing.T) {
	cfg := testConfigFile(t)
	root := fakeProject(t)

	out, err := run(t, "", "--config", cfg, "onboard", "--dir", root, "--plain")
	require.NoError(t, err)

	assert.Contains(t, out, "interactive terminal")
	// The scripted fallback still renders from the derived checklist —
	// the hints are the same rows `status` shows.
	assert.Contains(t, out, "domus env generate --all")
	assert.Contains(t, out, "missing")
	assert.Contains(t, out, "domuscloud.cc/docs", "even the scripted fallback points at the guides")
}

// The welcome panel is the journey's front door: every preparation row
// carries a live guide URL from the one doc-links file, and the framing
// promises the walk's defining property (derived progress, safe to stop).
func TestOnboardWelcomePointsAtEveryPreparation(t *testing.T) {
	w := onboardWelcome()
	assert.Equal(t, "Welcome to Domus", w.Title)
	require.NotEmpty(t, w.Intro)
	require.NotEmpty(t, w.Rows)
	for _, row := range w.Rows {
		assert.NotEmpty(t, row.Item)
		assert.Contains(t, row.Guide, "https://domuscloud.cc/docs/", "guide for %q", row.Item)
	}
	joined := strings.Join(w.Intro, " ")
	assert.Contains(t, joined, "derived", "the honest framing: progress is re-derived, not recorded")
}

func TestOnboardRejectsUnknownStage(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "onboard", "--dir", root, "--stage", "nonsense")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown stage")

	_, err = run(t, "", "onboard", "--dir", root, "--from", "nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown stage")
}

// Validation runs BEFORE the interactivity gate: a typo in -e fails the
// same way in both modes.
func TestOnboardEnvValidationPrecedesGate(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "onboard", "--dir", root, "-e", "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

// The --yes contract in one assertion: a protected, remote deploy under
// --yes semantics still hits approve(), and a human "no" (here: EOF,
// which prompts treat as decline) stops the DEPLOYMENT, not the walk.
func TestStageRunnerDeployGateIsNeverSwallowed(t *testing.T) {
	root := fakeProject(t) // prod is protected AND remote

	var buf bytes.Buffer
	rt := NewRootCommand(NewViper(), VersionInfo{Version: "test"}).WithStreams(strings.NewReader(""), &buf)
	rt.render = ui.NewPlain(&buf, strings.NewReader(""))

	r := stageRunner{root: rt, sess: rt.session(project.At(root)), paths: project.At(root)}
	err := r.Deploy(context.Background(), "prod")

	assert.ErrorIs(t, err, app.ErrDeclined)
	got := buf.String()
	assert.Contains(t, got, "Protected environment: prod")
	assert.Contains(t, got, "Cancelled")
}

// secretsEditRisk protects plaintext exposure: the editor offer in the
// walk is gated the same as `domus secrets edit` is.
func TestStageRunnerEditSecretsGatesProtected(t *testing.T) {
	root := fakeProject(t)

	var buf bytes.Buffer
	rt := NewRootCommand(NewViper(), VersionInfo{Version: "test"}).WithStreams(strings.NewReader(""), &buf)
	rt.render = ui.NewPlain(&buf, strings.NewReader(""))

	r := stageRunner{root: rt, sess: rt.session(project.At(root)), paths: project.At(root)}
	err := r.EditSecrets(context.Background(), "homelab")

	assert.ErrorIs(t, err, app.ErrDeclined)
	assert.Contains(t, buf.String(), "Protected environment")
}

// The walk's capability map is the sequencer's only truth: Bootstrap is
// offered iff its action is registered, and --skip-deploy never drops it.
func TestWalkActionsRegisterBootstrap(t *testing.T) {
	full := stageRunner{}.actions(false)
	require.Contains(t, full, onboard.Bootstrap)
	require.Contains(t, full, onboard.Deployment)

	noDeploy := stageRunner{}.actions(true)
	require.NotContains(t, noDeploy, onboard.Deployment)
	require.Contains(t, noDeploy, onboard.Bootstrap)
}
