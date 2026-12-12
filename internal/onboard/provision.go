package onboard

import (
	"context"

	"github.com/dazedword/domus/internal/project"
)

// HostFacts is what an environment's deployment target answers about
// itself: whether it is a separate machine at all, whether ssh dials, and
// whether docker answers over that dial. Provisioning's verdict reads
// these live facts — never a marker file; the machine is the truth.
type HostFacts struct {
	Remote bool // the environment deploys to a separate machine
	SSH    bool // the ssh dial connected
	Docker bool // docker answered over that dial
}

// ProvisionProbe dials one environment's host and reports its HostFacts.
// An error means the probe could not speak at all (unreadable deployment
// config, missing ssh client, a deadline spent mid-dial): an unverified
// row, never a guessed verdict. Silence from the host is a FACT
// (SSH/Docker false with no error), not an error.
type ProvisionProbe func(ctx context.Context, envName string) (HostFacts, error)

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

// checkProvision is the host-preparation verdict. Done means the machine
// is ready to receive the stack: a local environment answers trivially —
// this machine IS the host, nothing to provision. "Not provisioned" is a
// fact domus may state (and offer to fix) only while ssh is answering:
// an unreachable host's provisioning state is simply unknown, so that row
// stays unverified with no hint, per the package's whole honesty.
func (r *Resolver) checkProvision(ctx context.Context, def stageDef, envName string) Result {
	if !r.worksOn(envName) {
		return deferredRow(def, envName)
	}
	if r.ProvisionProbe == nil {
		return unwiredRow(def, envName)
	}
	r.report(Provision, envName) // up to two bounded ssh dials
	facts, err := r.ProvisionProbe(ctx, envName)
	if err != nil {
		return Result{Stage: def.id, Env: envName,
			Detail: "probe unavailable: " + brief(err)}
	}
	target := r.Target(envName)
	if !facts.Remote {
		return Result{Stage: def.id, Env: envName, Status: Done,
			Detail: "deploys to this machine — nothing to provision"}
	}
	if !facts.SSH {
		return Result{Stage: def.id, Env: envName,
			Detail: "nothing answers over ssh" + onTarget(target) + " — provisioning state unknown"}
	}
	if !facts.Docker {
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
