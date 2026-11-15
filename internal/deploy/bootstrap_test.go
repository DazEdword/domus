package deploy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// knownStepServices: the canonical hostname catalog (one vocabulary with
// onboard.DefaultSubdomains and the render manifest) plus the
// cross-cutting domains that own first-startup proofs.
var knownStepServices = map[string]bool{
	"auth": true, "calendar": true, "contacts": true, "drive": true,
	"photos": true, "wiki": true, "accounting": true, "shopping": true,
	"backup": true, "mail": true, "observability": true,
}

func TestStepRegistryInvariants(t *testing.T) {
	steps := Steps()
	require.NotEmpty(t, steps, "the Phase 0 guidance registry IS the deliverable")

	seen := map[string]bool{}
	for _, s := range steps {
		assert.False(t, seen[s.ID], "duplicate step id %q", s.ID)
		seen[s.ID] = true
		assert.True(t, knownStepServices[s.Service], "step %q keys off unknown service %q — the catalog is one vocabulary", s.ID, s.Service)
		assert.NotEmpty(t, s.Title, s.ID)
		assert.NotEmpty(t, s.Guidance, "every Phase 0 step must carry real guidance: %s", s.ID)

		// The Auto/Done/Run triangle is the contract automation lands
		// through: never a half-implemented step.
		if !s.Auto {
			assert.Nil(t, s.Done, "guidance-only step %q must not carry a probe", s.ID)
			assert.Nil(t, s.Run, "guidance-only step %q must not carry a runner", s.ID)
		} else {
			require.NotNil(t, s.Done, s.ID)
			require.NotNil(t, s.Run, s.ID)
		}
	}
}

func TestPhase0IsAllGuidance(t *testing.T) {
	// The pinned Phase 0 state: nothing automatable, so the checklist
	// caps at unverified and no offer loop can fire. When automation
	// lands this test is the one that intentionally breaks — loudly.
	for _, s := range Steps() {
		assert.False(t, s.Auto, "Phase 0 pin broken: %s flipped Auto without wiring its runner", s.ID)
	}
}

func TestStepStatusPhase0(t *testing.T) {
	status, err := Steps()[0].Status(context.Background(), StepDeps{EnvName: "dev"})
	require.NoError(t, err)
	assert.Equal(t, StepGuidance, status)
	assert.Equal(t, "guidance", status.String())
}

func TestStepStatusProbePaths(t *testing.T) {
	deps := StepDeps{EnvName: "dev"}
	cases := []struct {
		name string
		step Step
		want StepStatus
	}{
		{"done", Step{ID: "x", Auto: true,
			Done: func(context.Context, StepDeps) (bool, error) { return true, nil }}, StepDone},
		{"open", Step{ID: "x", Auto: true,
			Done: func(context.Context, StepDeps) (bool, error) { return false, nil }}, StepOpen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.step.Status(context.Background(), deps)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("probe failure is unknown, not open", func(t *testing.T) {
		s := Step{ID: "x", Auto: true,
			Done: func(context.Context, StepDeps) (bool, error) { return false, assert.AnError }}
		_, err := s.Status(context.Background(), deps)
		assert.ErrorIs(t, err, assert.AnError)
	})
}
