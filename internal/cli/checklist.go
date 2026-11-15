package cli

import (
	"context"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/stages"
	"github.com/dazedword/domus/internal/ui"
)

// stageResolver wires a stages.Resolver the way every CLI checklist
// surface needs: resolved user-config path, the deployment probe seam
// bound to a SILENT deploy service (checklists never print dial chatter),
// and the fast flag. Tails (init, setup) pass fast=true — writing a
// project must never SSH-dial as a side effect; status/onboard honor
// their own --fast.
func (c *RootCommand) stageResolver(paths project.Paths, fast bool) *stages.Resolver {
	userCfgPath, _ := c.userConfigPath()
	res := stages.New(paths, userCfgPath)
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
	// cycle rule (stages never imports deploy) stays intact.
	res.StepsProbe = func(context.Context, string) ([]stages.FirstStartStep, error) {
		registered := deploy.Steps()
		out := make([]stages.FirstStartStep, 0, len(registered))
		for _, s := range registered {
			out = append(out, stages.FirstStartStep{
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
func renderChecklist(r ui.Renderer, rep stages.Report) {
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

func checkStatus(s stages.Status) ui.CheckStatus {
	switch s {
	case stages.Done:
		return ui.CheckDone
	case stages.Missing:
		return ui.CheckMissing
	case stages.Blocked:
		return ui.CheckBlocked
	}
	return ui.CheckUnverified
}
