package cli

import (
	"context"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
)

// stageResolver wires a onboard.Resolver the way every CLI checklist
// surface needs: resolved user-config path, the deployment probe seam
// bound to a SILENT deploy service (checklists never print dial chatter),
// and the fast flag. Tails (init, setup) pass fast=true — writing a
// project must never SSH-dial as a side effect; status/onboard honor
// their own --fast.
func (c *RootCommand) stageResolver(paths project.Paths, fast bool) *onboard.Resolver {
	userCfgPath, _ := c.userConfigPath()
	res := onboard.NewResolver(paths, userCfgPath)
	dsvc := deploy.NewService(paths, nil, console.Streams{})
	dsvc.PreferLocal = c.cfg.GetBool("local")
	res.PsProbe = func(ctx context.Context, envName string) ([]compose.ContainerSummary, error) {
		st, err := dsvc.Ps(ctx, envName)
		if err != nil {
			return nil, err
		}
		return st.Containers, nil
	}
	res.Fast = fast
	// Stage 7 reads the step registry through a neutral adapter — the
	// layering rule (the onboarding model does not import the deploy
	// service) stays intact.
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

// renderChecklist maps the derived report onto the renderer's checklist
// vocabulary. It is the single place onboarding semantics meet styling:
// `domus status`, `domus onboard`, and the command tails all render
// through here, which is what keeps their hints from ever diverging.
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
