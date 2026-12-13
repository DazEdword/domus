package onboard

import (
	"context"

	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
)

// ProvisionProbe dials one environment's host and reports its
// deploy.HostInfo. An error means the probe could not speak at all
// (unreadable deployment config, missing ssh client, a deadline spent
// mid-dial): an unverified row, never a guessed verdict. Silence from the
// host is a FACT (SSH/Docker false with no error), not an error.
type ProvisionProbe func(ctx context.Context, envName string) (deploy.HostInfo, error)

// ProvisionProfile names the domus provision playbook an environment's
// hosting model maps to: prod is a rented VPS, homelab the box at home.
// "" means domus has no playbook for the environment.
func ProvisionProfile(envName string) string {
	switch envName {
	case project.EnvProd:
		return "vps"
	case project.EnvHomelab:
		return "homelab"
	}
	return ""
}

// checkProvision is the host-preparation verdict, read from live dials —
// never a marker file; the machine is the truth. Done means the host is
// ready to receive the stack. "Not provisioned" may be stated only while
// ssh is answering: an unreachable host's provisioning state is unknown,
// so that row keeps no verdict and no hint.
func (r *Resolver) checkProvision(ctx context.Context, def stageDef, envName string) Result {
	if !r.worksOn(envName) {
		return deferredRow(def, envName)
	}
	if r.ProvisionProbe == nil {
		return unwiredRow(def, envName)
	}
	r.report(Provision, envName)
	info, err := r.ProvisionProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}
	target := r.Target(envName)
	if !info.Remote {
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: "deploys to this machine — nothing to provision"}
	}
	if !info.SSH {
		return Result{Stage: def.id, Env: envName,
			Detail: "nothing answers over ssh" + onTarget(target) + " — provisioning state unknown"}
	}
	if !info.Docker {
		hint := ""
		if profile := ProvisionProfile(envName); profile != "" {
			hint = "domus provision " + profile + " --bootstrap"
		}
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "no docker" + onTarget(target) + " — the machine is not provisioned",
			Hint:   hint}
	}
	return Result{Stage: def.id, Env: envName, Status: Done,
		Detail: "docker answers" + onTarget(target)}
}
