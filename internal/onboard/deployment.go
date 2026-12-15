package onboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/compose"
)

// checkDeployment is the stage-6 verdict, from the health report the
// injected probe computed through the deploy service — the same
// compose.Health classifier the deploy tail and `domus deploy health`
// use, so no surface disagrees about "running". The distinction that
// matters: HealthNotDeployed is Missing (a fact — nothing is deployed
// here right now; the probe sees the present, never history), a probe
// ERROR is Unverified: the daemon or SSH unreachable, or this run chose
// not to dial (--fast on a remote environment). Both are truths we do
// not have, never facts we invent.
func (r *Resolver) checkDeployment(ctx context.Context, def stageDef, envName string) Result {
	if r.PsProbe == nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "deployment probe not wired"}
	}
	if !r.worksOn(envName) {
		return deferredRow(def, envName)
	}

	target := r.Target(envName)
	r.report(Deployment, envName) // compose ps, possibly dialed over SSH
	report, err := r.PsProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}

	switch report.Status {
	case compose.HealthNotDeployed:
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "no containers" + onTarget(target) + " — the stack is not deployed " + thereOrHere(target),
			Hint:   def.hintFor(envName)}
	case compose.HealthRunning:
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: containersWord(report.Total) + " running" + onTarget(target)}
	default:
		var parts []string
		if len(report.Open) > 0 {
			parts = append(parts, "open: "+strings.Join(report.Open, ", "))
		}
		if len(report.Failed) > 0 {
			parts = append(parts, "failed: "+strings.Join(report.Failed, ", "))
		}
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: strings.Join(parts, "; ") +
				" — domus deploy logs <svc> -e " + envName,
			Hint: def.hintFor(envName)}
	}
}

// onTarget qualifies a verdict with the endpoint it was read from; ""
// (this machine) stays unqualified.
func onTarget(target string) string {
	if target == "" {
		return ""
	}
	return " on " + target
}

// thereOrHere keeps the row's English true for both routings.
func thereOrHere(target string) string {
	if target == "" {
		return "here"
	}
	return "there"
}

// containersWord is the row text for n containers, singular or not.
func containersWord(n int) string {
	if n == 1 {
		return "1 container"
	}
	return fmt.Sprintf("%d containers", n)
}
