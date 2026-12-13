package app

import (
	"context"
	"fmt"

	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
)

// ProvisionOptions: Bootstrap runs the root-SSH bootstrap extra-vars;
// Force skips the plan confirmation.
type ProvisionOptions struct {
	Bootstrap bool
	Force     bool
}

// ProvisionRun shows the plan (root-SSH prerequisite included, so "yes"
// is an informed yes), gates it, and runs Ansible. Without an explicit
// --bootstrap the identity ladder is asked first (detectFreshHost): the
// plan the user confirms states the mode the run will actually use.
func ProvisionRun(ctx context.Context, s *Session, target string, opts ProvisionOptions) error {
	svc := s.ProvisionService()

	bootstrap, reason := opts.Bootstrap, ""
	if !bootstrap {
		v := detectFreshHost(ctx, s.DeployService(), onboard.ProfileEnv(target))
		bootstrap, reason = v.bootstrap, v.warning
	}

	plan, err := svc.Plan(target, bootstrap)
	if err != nil {
		return err
	}
	plan.Reason = reason

	s.UI.ShowProvisionPlan(plan)

	if !opts.Force {
		ok, err := s.UI.ConfirmYesNo("Proceed? [y/N] ")
		if err != nil {
			return err
		}
		if !ok {
			s.UI.Warn("Aborted.")
			return nil
		}
	}

	return svc.Run(ctx, target, bootstrap)
}

type hostVerdict struct {
	bootstrap bool   // only root on 22 answers: the host is fresh
	warning   string // no identity answers: the run will likely fail
}

// detectFreshHost asks which SSH identity the host answers before a run
// that was not explicitly bootstrapped
func detectFreshHost(ctx context.Context, dsvc *deploy.Service, envName string) hostVerdict {
	if envName == "" {
		return hostVerdict{} // no playbook profile by that name: nothing to dial
	}
	cfg, err := dsvc.ConfigFor(envName)
	if err != nil || !deploy.UsesRemote(cfg, dsvc.PreferLocal) {
		return hostVerdict{}
	}

	probeCtx, cancel := context.WithTimeout(ctx, deploymentTimeout)
	defer cancel()
	info, err := dsvc.HostInfo(probeCtx, envName)
	if err != nil || info.SSH {
		return hostVerdict{} // the configured identity answers (or can't be asked)
	}

	bootCtx, bootCancel := context.WithTimeout(ctx, deploymentTimeout)
	defer bootCancel()
	answered, err := dsvc.BootstrapAnswered(bootCtx, envName)
	if err != nil {
		return hostVerdict{}
	}
	if answered {
		return hostVerdict{bootstrap: true, warning: fmt.Sprintf(
			"detection: %s@%s:%s does not answer over ssh, but root on port 22 does — bootstrapping this fresh host",
			cfg.RemoteUser, cfg.RemoteHost, cfg.RemotePort)}
	}
	note := ""
	if info.SSHNote != "" {
		note = " — " + info.SSHNote
	}
	return hostVerdict{warning: fmt.Sprintf(
		"warning: no ssh identity answers %s@%s:%s (or root on port 22)%s — this run will likely fail to connect. If an earlier run already changed ssh, align project.yaml with the host's real identity, or use your provider's console. Guide: %s",
		cfg.RemoteUser, cfg.RemoteHost, cfg.RemotePort, note, DocsSSH)}
}
