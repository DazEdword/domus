package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/onboard"
)

const (
	// Live-dial timeouts: an unresponsive host degrades to an explicit
	// row in seconds, never a silent hang.
	deploymentTimeout = 10 * time.Second
	stepsTimeout      = 25 * time.Second

	// deployDocsURL: the link every connectivity fault names.
	deployDocsURL = "https://domuscloud.cc/docs/how-to/deploy-an-environment/"
	// sshDocsURL: access faults (the walk's entry proof) name this.
	sshDocsURL = "https://domuscloud.cc/docs/how-to/prepare-ssh/"
	// provisionDocsURL: what the playbook does, and its prerequisites.
	provisionDocsURL = "https://domuscloud.cc/docs/how-to/provision-a-host/"
)

// NewResolver assembles the derivation for a session; fast skips probes
// that would SSH-dial — the contract status and receipts run under.
func NewResolver(s *Session, fast bool) *onboard.Resolver {
	res := onboard.NewResolver(s.Paths, s.UserConfigPath)
	dsvc := deploy.NewService(s.Paths, nil, console.Streams{})
	dsvc.PreferLocal = s.PreferLocal

	res.Targets = func(envName string) string {
		cfg, err := dsvc.ConfigFor(envName)
		if err != nil {
			return ""
		}
		return remoteTarget(dsvc, cfg)
	}
	res.Dial = func(ctx context.Context, envName string) error {
		cfg, err := dsvc.ConfigFor(envName)
		if err != nil {
			return err
		}
		return dialAccess(ctx, dsvc, envName, cfg)
	}
	res.PsProbe = deploymentProbe(dsvc, fast)
	res.StepsProbe = stepsProbe(s, dsvc, fast)
	res.ProvisionProbe = provisionProbe(dsvc, fast)
	return res
}

func derive(ctx context.Context, w worker, res *onboard.Resolver) onboard.Report {
	var rep onboard.Report
	w.Work("Checking project status…", func(step func(string)) {
		res.Progress = func(phase string) { step("Checking " + phase + "…") }
		defer func() { res.Progress = nil }()
		rep = res.Check(ctx)
	})
	return rep
}

// worker is the minimal port derive needs; both app.UI and app.WalkUI
// satisfy it.
type worker interface {
	Work(text string, fn func(step func(string)))
}

// remoteTarget is the endpoint an environment deploys to; "" means this
// machine. Rows, offers, and the dial read it from one source.
func remoteTarget(dsvc *deploy.Service, cfg *config.Deployment) string {
	if !deploy.UsesRemote(cfg, dsvc.PreferLocal) {
		return ""
	}
	return cfg.RemoteUser + "@" + cfg.RemoteHost
}

// dialAccess is the walk's entry proof: ssh must answer, because
// everything ahead of it — provisioning included — reaches the machine
// through that channel. Docker's absence is deliberately NOT a fault
// here: it is the environment's provision row, with the completing
// command on it, so a fresh VPS walks to provisioning instead of
// ending the journey on a dial error.
func dialAccess(ctx context.Context, svc *deploy.Service, envName string, cfg *config.Deployment) error {
	target := remoteTarget(svc, cfg)
	if target == "" {
		return nil
	}
	dialCtx, cancel := context.WithTimeout(ctx, deploymentTimeout)
	defer cancel()

	facts, err := svc.HostFacts(dialCtx, envName)
	if err != nil {
		return fmt.Errorf("cannot reach %s for %s yet: %w", target, envName, err)
	}
	if !facts.SSH {
		return fmt.Errorf("%s does not answer over ssh — %s needs working ssh access before domus can provision or deploy it. Verify with 'ssh %s true'; prepare access: %s",
			target, envName, target, sshDocsURL)
	}
	return nil
}

// dialTarget proves a remote endpoint can RECEIVE a deployment within
// deploymentTimeout: ssh dials AND docker answers over it. Local
// deployments always pass. deploy up's preflight runs it, so the same
// fault gets the same loud sentence wherever it meets the user — and a
// reachable-but-unprovisioned host names the fix (provision), not just
// the failure.
func dialTarget(ctx context.Context, svc *deploy.Service, envName string, cfg *config.Deployment) error {
	target := remoteTarget(svc, cfg)
	if target == "" {
		return nil
	}
	dialCtx, cancel := context.WithTimeout(ctx, deploymentTimeout)
	defer cancel()

	facts, err := svc.HostFacts(dialCtx, envName)
	if err != nil {
		return fmt.Errorf("cannot deploy %s on %s yet: %w", envName, target, err)
	}
	if !facts.SSH {
		return fmt.Errorf("%s did not answer over ssh within %s — deploying %s needs working ssh access (and docker on the far side). Verify with 'ssh %s docker info'; the proofs before the first deploy: %s",
			target, deploymentTimeout, envName, target, deployDocsURL)
	}
	if !facts.Docker {
		return fmt.Errorf("%s answers over ssh but has no docker — deploy %s needs a provisioned machine. Run 'domus onboard -e %s', or the playbook directly: what it does and its root-SSH prerequisite: %s",
			target, envName, envName, provisionDocsURL)
	}
	return nil
}

// provisionProbe answers the provision row's live question through the
// deploy service's two dials. The --fast policy skips remote machines
// exactly like the deployment probe: no verdict, never a guessed one.
func provisionProbe(dsvc *deploy.Service, fast bool) onboard.ProvisionProbe {
	return func(ctx context.Context, envName string) (onboard.HostFacts, error) {
		cfg, err := dsvc.ConfigFor(envName)
		if err != nil {
			return onboard.HostFacts{}, err
		}
		if !deploy.UsesRemote(cfg, dsvc.PreferLocal) {
			return onboard.HostFacts{}, nil // local — nothing to dial, even in fast
		}
		if fast {
			return onboard.HostFacts{}, errors.New("remote environment — not probed (fast)")
		}
		probeCtx, cancel := context.WithTimeout(ctx, deploymentTimeout)
		defer cancel()
		facts, err := dsvc.HostFacts(probeCtx, envName)
		return onboard.HostFacts{Remote: true, SSH: facts.SSH, Docker: facts.Docker}, err
	}
}

func stepsProbe(s *Session, dsvc *deploy.Service, fast bool) onboard.StepsProbe {
	return func(ctx context.Context, envName string) ([]onboard.FirstStartStep, error) {
		// The step probes ARE remote dials (exec over ssh, HTTPS to the
		// env's domains): fast skips them exactly like the listing.
		if fast {
			if cfg, err := dsvc.ConfigFor(envName); err == nil && deploy.UsesRemote(cfg, dsvc.PreferLocal) {
				return nil, errors.New("remote environment — not probed (fast)")
			}
		}

		// One timeout per environment: the vault decrypt and every step
		// probe must answer inside it, or the row says that explicitly.
		probeCtx, cancel := context.WithTimeout(ctx, stepsTimeout)
		defer cancel()

		deps, err := bootstrapDeps(probeCtx, s, envName)
		if err != nil {
			return nil, probeError(probeCtx, envName, err)
		}
		registered := deploy.Steps(deps.Cfg)
		out := make([]onboard.FirstStartStep, 0, len(registered))
		for _, st := range registered {
			row := onboard.FirstStartStep{
				ID: st.ID, Service: st.Service, Title: st.Title, Automated: st.Auto,
			}
			// Guidance steps answer without probing. A probe that cannot
			// speak marks the row Unknown — never open.
			status, err := st.Status(probeCtx, deps)
			switch {
			case errors.Is(probeCtx.Err(), context.DeadlineExceeded):
				return nil, fmt.Errorf("%s first-startup probes did not finish within %s — is the stack's host reachable?",
					envName, stepsTimeout)
			case err != nil:
				row.Unknown, row.Reason = true, err.Error()
			case status == deploy.StepDone:
				row.Done = true
			}
			out = append(out, row)
		}
		return out, nil
	}
}

func deploymentProbe(dsvc *deploy.Service, fast bool) onboard.DeploymentProbe {
	return func(ctx context.Context, envName string) (compose.HealthReport, error) {
		target := ""
		cfg, err := dsvc.ConfigFor(envName)
		if err == nil {
			target = remoteTarget(dsvc, cfg)
		}
		if target != "" {
			if fast {
				return compose.HealthReport{}, errors.New("remote environment — not probed (fast)")
			}
		}
		probeCtx, cancel := context.WithTimeout(ctx, deploymentTimeout)
		defer cancel()
		st, err := dsvc.Health(probeCtx, envName)
		if err != nil {
			return compose.HealthReport{}, probeErrorFor(probeCtx, target, err)
		}
		return st.Health, nil
	}
}

// probeErrorFor wraps a failed probe naming its endpoint. Only a spent
// timeout claims "did not answer"; other failures keep their real cause.
func probeErrorFor(probeCtx context.Context, target string, err error) error {
	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		if target == "" {
			return fmt.Errorf("the docker daemon did not answer within %s: %w", deploymentTimeout, err)
		}
		return fmt.Errorf("%s did not answer over ssh within %s — check access: ssh %s docker info",
			target, deploymentTimeout, target)
	}
	if target != "" {
		return fmt.Errorf("deployment probe for %s failed: %w", target, err)
	}
	return fmt.Errorf("deployment probe failed: %w", err)
}

// probeError applies the same rule to the bootstrap seam.
func probeError(probeCtx context.Context, envName string, err error) error {
	if errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s did not answer within %s — is its host reachable?",
			envName, stepsTimeout)
	}
	return err
}

// ValidateEnvSelection fails a pinned -e that names no environment in the
// loaded project, before any walk or checklist renders.
func ValidateEnvSelection(s *Session, res *onboard.Resolver) error {
	if !s.EnvPinned {
		return nil
	}
	if proj := res.Project(); proj != nil {
		if proj.Environments[s.EnvName].Name == "" {
			return config.ErrEnvNotInProject(s.EnvName)
		}
	}
	return nil
}

// bootstrapDeps assembles everything the first-startup probes and runs
// need: the deployment facts, the decrypted vault (as the secret map
// steps hand to container commands), and the two execution seams. One
// builder serves both the checklist (read-only probes) and the runner
// (Run), so the walk and the verb see the identical world.
func bootstrapDeps(ctx context.Context, s *Session, envName string) (deploy.StepDeps, error) {
	svc := s.DeployService()
	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return deploy.StepDeps{}, err
	}
	envCfg, err := svc.Env.Load(ctx, env.EnvName(envName))
	if err != nil {
		return deploy.StepDeps{}, err
	}
	return deploy.StepDeps{
		EnvName:    envName,
		AccessURLs: cfg.AccessURLs,
		Vault:      envCfg.ToEnvVars(),
		Cfg:        cfg,
		Exec: func(c context.Context, service string, cmd []string) (string, error) {
			return svc.ContainerExec(c, envName, service, cmd)
		},
		RestartService: func(c context.Context, service string) error {
			return svc.RestartService(c, envName, service)
		},
		HTTP: bootstrapHTTP(cfg),
	}, nil
}

// bootstrapHTTP builds the probes' client. `tls: internal` environments
// run on self-signed certificates by definition — dev.home hostnames
// live in /etc/hosts, not in any trust store — so verification is
// relaxed exactly there, never for ACME or deSEC deployments.
func bootstrapHTTP(cfg *config.Deployment) *http.Client {
	tr := &http.Transport{}
	if cfg != nil && cfg.TLS == "internal" {
		//nolint:gosec // self-signed internal stacks are the documented TLS mode
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}
