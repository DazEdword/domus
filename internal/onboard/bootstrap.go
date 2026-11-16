package onboard

import (
	"context"
	"fmt"
)

// FirstStartStep is the neutral view of one registry step — the same
// trick as DeploymentProbe keeps the model honest by convention: the
// registry lives in internal/deploy, and the onboarding model does not
// import the deploy service (a deliberate choice, not a lint rule —
// depguard guards the presentation edge, not this arrow). The CLI
// adapts, so no execution machinery leaks into a read-only verdict.
type FirstStartStep struct {
	ID        string
	Service   string
	Title     string
	Automated bool
	Done      bool
}

// StepsProbe reports the registered first-startup steps for an
// environment, with probe results where automation exists. Phase 0
// answers with Automated=false for everything.
type StepsProbe func(ctx context.Context, envName string) ([]FirstStartStep, error)

// checkBootstrap is the stage-7 composite verdict — capped at what the
// probes can actually see:
//
//   - every step Done                      → ✓
//   - open steps, all automatable          → ✗ (the walk offers the row
//     once the CLI registers a bootstrap runner alongside its steps)
//   - any open step without a probe        → ? unverified, never ✗:
//     guidance the tool cannot audit is not a failure the tool gets to
//     assert. The pointer to the human table rides in the detail.
func (r *Resolver) checkBootstrap(ctx context.Context, def stageDef, envName string) Result {
	if r.StepsProbe == nil {
		return unwiredRow(def, envName)
	}
	steps, err := r.StepsProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}
	if len(steps) == 0 {
		return Result{Stage: def.id, Env: envName,
			Detail: "no first-startup steps registered"}
	}

	var openAuto, openManual, done int
	for _, s := range steps {
		switch {
		case s.Done:
			done++
		case s.Automated:
			openAuto++
		default:
			openManual++
		}
	}
	open := openAuto + openManual

	switch {
	case open == 0:
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: fmt.Sprintf("all %d first-startup steps complete", len(steps))}
	case openManual > 0:
		return Result{Stage: def.id, Env: envName,
			Detail: fmt.Sprintf("%d of %d steps open, %d not yet automatable — domus deploy bootstrap -e %s",
				open, len(steps), openManual, envName)}
	default:
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: fmt.Sprintf("%d of %d first-startup steps open", openAuto, len(steps)),
			Hint:   def.hintFor(envName)}
	}
}
