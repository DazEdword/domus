package onboard

import (
	"context"
	"errors"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stepProbe(steps []FirstStartStep, err error) StepsProbe {
	return func(context.Context, string) ([]FirstStartStep, error) {
		return steps, err
	}
}

func newBootstrapResolver(t *testing.T, probe StepsProbe) *Resolver {
	t.Helper()
	r := NewResolver(project.At(auditFixture(t)), "")
	r.LookPath = lookAll
	// Scripted control verdict: bootstrap states are about the StepsProbe.
	r.Control = fakeControl{rep: controlAllReady()}
	r.StepsProbe = probe
	return r
}

func TestCheckBootstrapStates(t *testing.T) {
	def := byID[Bootstrap]

	t.Run("all done", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true, Done: true},
			{ID: "backup-init", Automated: true, Done: true},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Done, row.Status)
		assert.Contains(t, row.Detail, "all 2 automatable steps verified on the live stack")
	})

	t.Run("open automated steps are a real failure", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true, Done: true},
			{ID: "backup-init", Automated: true},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Equal(t, "domus deploy bootstrap -e dev", row.Hint)
		assert.Contains(t, row.Detail, "1 of 2 automatable steps open (backup-init)")
	})

	// The split: guidance steps are the sign-off handoff's bookkeeping —
	// the machine verdict neither counts nor mentions them.
	t.Run("guidance steps are invisible to the machine verdict", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true},
			{ID: "auth-portal"},
			{ID: "smtp-proof"},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Equal(t, "domus deploy bootstrap -e dev", row.Hint)
		assert.Contains(t, row.Detail, "1 of 1 automatable steps open (lldap-admin)")
		assert.NotContains(t, row.Detail, "human")
		assert.NotContains(t, row.Detail, "auth-portal")
	})

	t.Run("guidance-only registry is a vacuous pass", func(t *testing.T) {
		steps := make([]FirstStartStep, 0, 13)
		for i := 0; i < 13; i++ {
			steps = append(steps, FirstStartStep{ID: "step"})
		}
		r := newBootstrapResolver(t, stepProbe(steps, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Done, row.Status)
		assert.Contains(t, row.Detail, "no automatable steps registered")
		assert.Empty(t, row.Hint, "nothing for domus to run is nothing to offer")
	})

	t.Run("unverifiable automated steps never claim failure", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true, Unknown: true, Reason: "admin login rejected"},
			{ID: "lldap-admin", Automated: true, Unknown: true, Reason: ""},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Empty(t, row.Hint)
		assert.Contains(t, row.Detail, "2 step(s) not verifiable right now")
		assert.Contains(t, row.Detail, "lldap-admin (admin login rejected)")
		assert.Contains(t, row.Detail, "no verdict", "an empty reason still reads honestly")
	})

	t.Run("open and unverifiable mix on one row", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "photos-admin", Automated: true},
			{ID: "lldap-admin", Automated: true, Unknown: true, Reason: "rotated password"},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "1 of 2 automatable steps open (photos-admin)")
		assert.Contains(t, row.Detail, "1 unverifiable: lldap-admin (rotated password)")
	})

	t.Run("empty registry says so", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "no first-startup steps registered")
	})

	t.Run("probe error is unverified", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe(nil, errors.New("registry unreachable")))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "probe unavailable")
	})

	t.Run("unwired seam keeps the honest placeholder", func(t *testing.T) {
		r := newBootstrapResolver(t, nil)
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not checked by this build")
	})
}

// Through the full Check, both directions of the edge: bootstrap BLOCKS
// on a Missing deployment (never probe a dead stack) and, when its
// upstream is merely blocked itself, renders the machine verdict anyway.
func TestCheckBootstrapWaitsOnItsOwnDeployment(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysDev(t, root)

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.Loader = &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r.LookPath = lookAll
	r.Control = fakeControl{rep: controlAllReady()}
	// dev: zero verdict (nothing deployed) → deployment Missing…
	r.PsProbe = func(context.Context, string) (compose.HealthReport, error) {
		return compose.HealthReport{}, nil
	}
	r.StepsProbe = stepProbe([]FirstStartStep{{ID: "backup-init"}}, nil)

	rep := r.Check(context.Background())

	dev := rowFor(t, rep, Deployment, "dev")
	require.Equal(t, Missing, dev.Status, "nothing deployed")
	row := rowFor(t, rep, Bootstrap, "dev")
	assert.Equal(t, Blocked, row.Status)
	assert.Equal(t, "waiting on deployment dev", row.Detail)

	// homelab: its deployment is Blocked (keys missing) — that is NOT
	// Missing, so bootstrap is dispatched. The registry here carries no
	// automatable step, so the machine verdict passes vacuously; the
	// guidance count lives nowhere in the checklist — it is the walk's
	// sign-off outro, not a row.
	b := rowFor(t, rep, Bootstrap, "homelab")
	assert.Equal(t, Done, b.Status)
	assert.Contains(t, b.Detail, "no automatable steps registered")
}
