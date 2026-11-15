package onboard

import (
	"context"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/compose"
)

// checkDeployment is the stage-6 verdict, from one typed listing through
// the injected seam — the same compose.Health classifier the deploy tail
// and `domus deploy health` use, so no surface disagrees about "running".
// The distinction that matters: an EMPTY listing is Missing (a fact —
// never deployed here), an ERROR is Unverified (the daemon or SSH was
// unreachable — a truth we simply do not have).
func (r *Resolver) checkDeployment(ctx context.Context, def stageDef, envName string) Result {
	if r.PsProbe == nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "deployment probe not wired"}
	}
	if r.Fast && r.isRemote(envName) {
		return Result{Stage: def.id, Env: envName,
			Detail: "remote environment — not probed (fast)"}
	}

	containers, err := r.PsProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}

	report := compose.Health(containers)
	switch report.Status {
	case compose.HealthNotDeployed:
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "no containers — the stack has never been deployed here",
			Hint:   def.hintFor(envName)}
	case compose.HealthRunning:
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: containersWord(report.Total) + " running"}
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

// isRemote reports whether an environment names a remote host — the
// --fast skip decision, read from the memoized project, never guessed.
func (r *Resolver) isRemote(envName string) bool {
	proj, _ := r.project()
	if proj == nil {
		return false
	}
	depl, ok := proj.Environments[envName]
	return ok && depl.RemoteHost != ""
}

// containersWord is the row text for n containers, singular or not.
func containersWord(n int) string {
	if n == 1 {
		return "1 container"
	}
	return fmt.Sprintf("%d containers", n)
}
