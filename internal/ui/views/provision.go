package views

import (
	"github.com/dazedword/domus/internal/provision"
	"github.com/dazedword/domus/internal/ui"
)

// RenderProvisionPlan prints what a playbook run would do before the
// caller's confirmation gate: the target, the mode detection chose (with
// its reason when there is one), and, for a bootstrap run, the root-SSH
// prerequisite.
func RenderProvisionPlan(r ui.Renderer, plan provision.Plan) {
	if plan.Bootstrap {
		r.Header("▸ Bootstrap fresh " + plan.DisplayName)
		if plan.Reason != "" {
			r.Note("  " + plan.Reason)
		}
		r.Note("  " + plan.Hint)
		return
	}
	r.Header("▸ Run Domus playbook for " + plan.DisplayName)
	if plan.Reason != "" {
		r.Note("  " + plan.Reason)
	}
}
