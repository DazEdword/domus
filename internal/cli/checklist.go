package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
)

func (c *RootCommand) stageResolver(paths project.Paths, fast bool) *onboard.Resolver {
	userCfgPath, _ := c.userConfigPath()

	res := onboard.NewResolver(paths, userCfgPath)
	dsvc := deploy.NewService(paths, nil, console.Streams{})
	dsvc.PreferLocal = c.cfg.GetBool("local")

	res.PsProbe = deploymentProbe(dsvc, fast)
	res.StepsProbe = func(context.Context, string) ([]onboard.FirstStartStep, error) {
		registered := deploy.Steps()
		out := make([]onboard.FirstStartStep, 0, len(registered))
		for _, s := range registered {
			out = append(out, onboard.FirstStartStep{
				ID: s.ID, Service: s.Service, Title: s.Title, Automated: s.Auto,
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

func renderChecklist(r ui.Renderer, rep onboard.Report) {
	rows := make([]ui.CheckRow, 0, len(rep))
	for _, res := range rep {
		label := string(res.Stage)
		if res.Env != "" {
			label += " " + res.Env
		}
		rows = append(rows, ui.CheckRow{
			Status: checkStatus(res.Status),
			Label:  label,
			Detail: res.Detail,
			Hint:   res.Hint,
		})
	}
	r.Checklist(rows)
}

func checkStatus(s onboard.Status) ui.CheckStatus {
	switch s {
	case onboard.Done:
		return ui.CheckDone
	case onboard.Missing:
		return ui.CheckMissing
	case onboard.Blocked:
		return ui.CheckBlocked
	}
	return ui.CheckUnverified
}
