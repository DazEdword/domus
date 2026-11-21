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

// NewResolver assembles the derivation for a session; fast skips probes
// that would SSH-dial — the contract status and receipts run under.
func NewResolver(s *Session, fast bool) *onboard.Resolver {
	res := onboard.NewResolver(s.Paths, s.UserConfigPath)
	dsvc := deploy.NewService(s.Paths, nil, console.Streams{})
	dsvc.PreferLocal = s.PreferLocal

	res.PsProbe = deploymentProbe(dsvc, fast)
	res.StepsProbe = func(ctx context.Context, envName string) ([]onboard.FirstStartStep, error) {
		deps, err := bootstrapDeps(ctx, s, envName)
		if err != nil {
			return nil, err
		}
		registered := deploy.Steps(deps.Cfg)
		out := make([]onboard.FirstStartStep, 0, len(registered))
		for _, st := range registered {
			row := onboard.FirstStartStep{
				ID: st.ID, Service: st.Service, Title: st.Title, Automated: st.Auto,
			}
			// Guidance steps answer without probing; automated steps pay
			// their probe (HTTPS or in-container exec). A probe that
			// cannot speak degrades the row to unknown — never to open.
			status, err := st.Status(ctx, deps)
			switch {
			case err != nil:
				row.Unknown, row.Reason = true, err.Error()
			case status == deploy.StepDone:
				row.Done = true
			}
			out = append(out, row)
		}
		return out, nil
	}
	return res
}

func deploymentProbe(dsvc *deploy.Service, fast bool) onboard.DeploymentProbe {
	return func(ctx context.Context, envName string) (compose.HealthReport, error) {
		if fast {
			cfg, err := dsvc.ConfigFor(envName)
			if err == nil && deploy.UsesRemote(cfg, dsvc.PreferLocal) {
				return compose.HealthReport{}, errors.New("remote environment — not probed (fast)")
			}
		}
		st, err := dsvc.Health(ctx, envName)
		if err != nil {
			return compose.HealthReport{}, fmt.Errorf("deployment probe failed: %w", err)
		}
		return st.Health, nil
	}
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
