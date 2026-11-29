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
		assert.Contains(t, row.Detail, "all 2 first-startup steps complete")
	})

	t.Run("open automated steps are a real failure", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true, Done: true},
			{ID: "backup-init", Automated: true},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Equal(t, "domus deploy bootstrap -e dev", row.Hint)
		assert.Contains(t, row.Detail, "1 of 2 first-startup steps open")
	})

	t.Run("automatable openness outranks guidance", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{
			{ID: "lldap-admin", Automated: true},
			{ID: "auth-portal"},
			{ID: "smtp-proof"},
		}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Missing, row.Status)
		assert.Equal(t, "domus deploy bootstrap -e dev", row.Hint)
		assert.Contains(t, row.Detail, "1 of 3 first-startup steps open (lldap-admin)")
		assert.Contains(t, row.Detail, "2 await a human")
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

	// The Phase 0 pin: guidance-only steps cap the row at unverified —
	// the tool has no probe, so it asserts nothing.
	t.Run("guidance caps at unverified", func(t *testing.T) {
		steps := make([]FirstStartStep, 0, 13)
		for i := 0; i < 13; i++ {
			steps = append(steps, FirstStartStep{ID: "step"})
		}
		r := newBootstrapResolver(t, stepProbe(steps, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Empty(t, row.Hint)
		assert.Contains(t, row.Detail, "13 of 13 steps open, 13 not yet automatable")
		assert.Contains(t, row.Detail, "domus deploy bootstrap -e dev", "the pointer rides in the detail")
	})

	t.Run("probe error is unverified", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe(nil, errors.New("registry unreachable")))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "probe unavailable")
	})

	t.Run("empty registry says so", func(t *testing.T) {
		r := newBootstrapResolver(t, stepProbe([]FirstStartStep{}, nil))
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "no first-startup steps registered")
	})

	t.Run("unwired seam keeps the honest placeholder", func(t *testing.T) {
		r := newBootstrapResolver(t, nil)
		row := r.checkBootstrap(context.Background(), def, "dev")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not checked by this build")
	})
}

// Through the full Check, both directions of the edge:
// bootstrap BLOCKS on a Missing deployment (never probe a dead stack)
// and, when its upstream is merely blocked itself, renders the honest
// guidance cap instead.
func TestCheckBootstrapWaitsOnItsOwnDeployment(t *testing.T) {
	root := sampleProject(t)
	generateToDone(t, root)
	keysDev(t, root)

	r := NewResolver(project.At(root), missingUserCfg(t))
	r.Loader = &fakeLoader{cfg: &env.EnvConfig{Secrets: allSetSecrets()}}
	r.LookPath = lookAll
	r.Control = fakeControl{rep: controlAllReady()}
	// dev: zero verdict (never deployed) → deployment Missing…
	r.PsProbe = func(context.Context, string) (compose.HealthReport, error) {
		return compose.HealthReport{}, nil
	}
	r.StepsProbe = stepProbe([]FirstStartStep{{ID: "backup-init"}}, nil)

	rep := r.Check(context.Background())

	dev := rowFor(t, rep, Deployment, "dev")
	require.Equal(t, Missing, dev.Status, "never deployed")
	row := rowFor(t, rep, Bootstrap, "dev")
	assert.Equal(t, Blocked, row.Status)
	assert.Equal(t, "waiting on deployment dev", row.Detail)

	// homelab: its deployment is Blocked (keys missing) — that is NOT
	// Missing, so bootstrap is dispatched and caps at guidance truth.
	b := rowFor(t, rep, Bootstrap, "homelab")
	assert.Equal(t, Unverified, b.Status)
	assert.Contains(t, b.Detail, "not yet automatable")
}
