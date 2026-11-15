package cli

import (
	"github.com/dazedword/domus/internal/stages"
	"github.com/dazedword/domus/internal/ui"
)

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
