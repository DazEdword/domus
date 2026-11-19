package views

import (
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/ui"
)

// RenderChecklist maps a derived onboarding report onto the checklist
// vocabulary the renderers draw.
func RenderChecklist(r ui.Renderer, rep onboard.Report) {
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

// checkStatus maps a derived verdict onto the checklist marker set.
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
