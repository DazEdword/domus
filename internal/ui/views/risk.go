package views

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/ui"
)

// RenderRisk prints the protected-environment details block; the policy
// of when a gate exists is internal/app's.
func RenderRisk(r ui.Renderer, k app.Risk) {
	if !k.Protected {
		return
	}
	r.Warn("Protected environment: " + k.Title)
	r.Note("  Operation: " + k.Operation)
	if k.Target != "" {
		r.Note("  Target:    " + k.Target)
	}
	r.Note("  Effect:    " + k.Effect)
}
