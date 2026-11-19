package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
)

// NewResolver assembles the derivation for a session; fast skips probes
// that would SSH-dial — the contract status and receipts run under.
func NewResolver(s *Session, fast bool) *onboard.Resolver {
	res := onboard.NewResolver(s.Paths, s.UserConfigPath)
	dsvc := deploy.NewService(s.Paths, nil, console.Streams{})
	dsvc.PreferLocal = s.PreferLocal

	res.PsProbe = deploymentProbe(dsvc, fast)
	res.StepsProbe = func(context.Context, string) ([]onboard.FirstStartStep, error) {
		registered := deploy.Steps()
		out := make([]onboard.FirstStartStep, 0, len(registered))
		for _, st := range registered {
			out = append(out, onboard.FirstStartStep{
				ID: st.ID, Service: st.Service, Title: st.Title, Automated: st.Auto,
			})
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
