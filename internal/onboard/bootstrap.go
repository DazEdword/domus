package onboard

import (
	"context"
	"fmt"
	"strings"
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
	// Unknown: an automated step whose probe could not answer (stack
	// unreachable, rotated admin password). It is never counted as open
	// and never counted as done — the row says so.
	Unknown bool
	// Reason explains Unknown, briefly, for the row's detail.
	Reason string
}

// StepsProbe reports the registered first-startup steps for an
// environment, with probe results where automation exists.
type StepsProbe func(ctx context.Context, envName string) ([]FirstStartStep, error)

// checkBootstrap is the stage-7 composite verdict:
//
//   - every step Done                       → ✓
//   - open automatable steps                → ✗ with the runner hint,
//     regardless of guidance-only steps — the walk offers what it can
//     actually run, and the row counts the human steps in its detail.
//   - an open step whose probe cannot answer → ? unverified, never ✗:
//     no verdict, no failure claim.
//   - only guidance steps open              → ? unverified, pointing at
//     the human table.
func (r *Resolver) checkBootstrap(ctx context.Context, def stageDef, envName string) Result {
	if r.StepsProbe == nil {
		return unwiredRow(def, envName)
	}
	if !r.worksOn(envName) {
		return deferredRow(def, envName)
	}
	r.report(Bootstrap, envName) // HTTPS/exec probes against the live stack
	steps, err := r.StepsProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}
	if len(steps) == 0 {
		return Result{Stage: def.id, Env: envName,
			Detail: "no first-startup steps registered"}
	}

	var openAuto, openManual, openUnknown, done int
	var autoIDs, unknownNotes []string
	for _, s := range steps {
		switch {
		case s.Done:
			done++
		case s.Automated && s.Unknown:
			openUnknown++
			unknownNotes = append(unknownNotes, s.ID+" ("+briefStr(s.Reason)+")")
		case s.Automated:
			openAuto++
			autoIDs = append(autoIDs, s.ID)
		default:
			openManual++
		}
	}

	switch {
	case openAuto+openUnknown+openManual == 0:
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: fmt.Sprintf("all %d first-startup steps complete", len(steps))}
	case openAuto > 0:
		detail := fmt.Sprintf("%d of %d first-startup steps open (%s)", openAuto, len(steps), strings.Join(autoIDs, ", "))
		if openManual > 0 {
			detail += fmt.Sprintf("; %d await a human", openManual)
		}
		if openUnknown > 0 {
			detail += fmt.Sprintf("; %d unverifiable: %s", openUnknown, strings.Join(unknownNotes, ", "))
		}
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: detail, Hint: def.hintFor(envName)}
	case openUnknown > 0:
		return Result{Stage: def.id, Env: envName,
			Detail: fmt.Sprintf("%d step(s) not verifiable right now: %s", openUnknown, strings.Join(unknownNotes, ", "))}
	default:
		return Result{Stage: def.id, Env: envName,
			Detail: fmt.Sprintf("%d of %d steps open, %d not yet automatable — domus deploy bootstrap -e %s",
				openManual, len(steps), openManual, envName)}
	}
}

// briefStr flattens a probe reason onto one short clause for the row's
// detail; the full error text belongs to `deploy bootstrap`, not here.
func briefStr(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "no verdict"
	}
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
