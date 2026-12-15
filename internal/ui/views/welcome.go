package views

import (
	"github.com/dazedword/domus/internal/ui"
)

// WelcomeRow is one "before you start" item: what to have ready, why it
// matters in a clause, and the guide that walks through it.
type WelcomeRow struct {
	Item  string
	Note  string
	Guide string
}

// Welcome is the onboarding journey's opening panel: what the walk is,
// and what the human should gather before it starts. All content arrives
// as typed strings from the command layer; the view only lays them out,
// so styled and plain modes share one source of truth.
type Welcome struct {
	Title string
	Intro []string
	Rows  []WelcomeRow
}

// RenderWelcome draws the panel: title, intro lines, then the preparation
// rows — the item in the palette's accent color, its note and guide link
// indented on their own lines beneath it.
func RenderWelcome(r ui.Renderer, w Welcome) {
	if w.Title != "" {
		r.Header(w.Title)
	}
	for _, line := range w.Intro {
		if line == "" {
			r.Blank()
			continue
		}
		r.Note(line)
	}
	if len(w.Rows) > 0 {
		r.Blank()
		r.Header("Before you start")
		for _, row := range w.Rows {
			writeLine(r.Out(), r.Info(row.Item))
			if row.Note != "" {
				writeLine(r.Out(), "  "+r.Faint(row.Note))
			}
			if row.Guide != "" {
				writeLine(r.Out(), "  "+r.Faint("→ "+row.Guide))
			}
		}
		r.Blank()
	}
}
