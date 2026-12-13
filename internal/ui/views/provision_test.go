package views

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/provision"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
)

func TestRenderProvisionPlan(t *testing.T) {
	t.Run("plain remote run draws no reason line", func(t *testing.T) {
		var out bytes.Buffer
		RenderProvisionPlan(ui.NewPlain(&out, nil), provision.Plan{Target: "vps", DisplayName: "VPS"})

		got := out.String()
		assert.Contains(t, got, "Run Domus playbook for VPS")
		assert.NotContains(t, got, "Bootstrap")
	})

	t.Run("bootstrap run states the prerequisite", func(t *testing.T) {
		var out bytes.Buffer
		RenderProvisionPlan(ui.NewPlain(&out, nil), provision.Plan{
			DisplayName: "VPS", Bootstrap: true,
			Hint: "Requires root SSH on port 22",
		})

		got := out.String()
		assert.Contains(t, got, "▸ Bootstrap fresh VPS")
		assert.Contains(t, got, "Requires root SSH on port 22")
	})

	t.Run("detection explains the mode switch", func(t *testing.T) {
		var out bytes.Buffer
		RenderProvisionPlan(ui.NewPlain(&out, nil), provision.Plan{
			DisplayName: "VPS", Bootstrap: true,
			Hint:   "Requires root SSH on port 22",
			Reason: "detection: demo-admin@203.0.113.7:66 does not answer over ssh, but root on port 22 does — bootstrapping this fresh host",
		})

		lines := strings.Split(out.String(), "\n")
		assert.Contains(t, out.String(), "▸ Bootstrap fresh VPS")
		assert.Contains(t, lines[1], "detection: demo-admin@203.0.113.7:66")
		assert.Contains(t, lines[2], "Requires root SSH on port 22")
	})

	t.Run("a dead host is warned before a plain run", func(t *testing.T) {
		var out bytes.Buffer
		RenderProvisionPlan(ui.NewPlain(&out, nil), provision.Plan{
			DisplayName: "VPS",
			Reason:      "warning: no ssh identity answers demo-admin@203.0.113.7:66 (or root on port 22)",
		})

		got := out.String()
		assert.Contains(t, got, "Run Domus playbook for VPS")
		assert.Contains(t, got, "warning: no ssh identity answers")
	})
}
