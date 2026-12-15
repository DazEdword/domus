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

// ProfileEnv is the hosting-model side of ProvisionProfile's mapping: the
// environment whose deploy config (remote_user, remote_port, host) a
// playbook profile dials. "" means domus has no playbook by that name.
func ProfileEnv(profile string) string {
	switch profile {
	case "vps":
		return project.EnvProd
	case "homelab":
		return project.EnvHomelab
	}
	return ""
}

// checkProvision is the host-preparation verdict, read from live dials —
// never a marker file; the machine is the truth. Done means the host is
// ready to receive the stack. "Not provisioned" may be stated when the
// deploy identity answers over ssh, or when only the documented fresh-host
// identity (root on port 22) does; a host that answers neither keeps no
// verdict and no hint — its provisioning state is genuinely unknown.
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
		if info.BootstrapSSH {
			// root on 22 answers while the deploy identity does not:
			// the bootstrap playbook has never run on this machine.
			// The verb's preflight re-detects this and steers the run
			// into bootstrap mode; the plain command is the hint.
			who := target
			if who == "" {
				who = "the configured ssh identity"
			}
			return Result{Stage: def.id, Env: envName, Status: Missing,
				Detail: who + " does not answer over ssh, but root on port 22 does — the machine is not provisioned yet",
				Hint:   provisionHint(envName)}
		}
		detail := "nothing answers over ssh" + onTarget(target) + " — provisioning state unknown"
		if info.SSHNote != "" {
			// ssh stated WHY (e.g. an untrusted host key) — the remedy
			// is a human move a non-interactive probe cannot make itself.
			detail = "nothing answers over ssh" + onTarget(target) + " — " + info.SSHNote
		}
		return Result{Stage: def.id, Env: envName, Detail: detail}
	}
	if !info.Docker {
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "no docker" + onTarget(target) + " — the machine is not provisioned",
			Hint:   provisionHint(envName)}
	}
	return Result{Stage: def.id, Env: envName, Status: Done,
		Detail: "docker answers" + onTarget(target)}
}

// provisionHint names the completing command: the verb preflights the
// identity ladder itself (deploy identity, then root on 22) and confirms
// the mode it detected, so no flag is needed to reach a fresh host.
func provisionHint(envName string) string {
	if profile := ProvisionProfile(envName); profile != "" {
		return "domus provision " + profile
	}
	return ""
}
