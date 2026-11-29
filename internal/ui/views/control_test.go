package views

import (
	"testing"

	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
)

// The control report view assembles display strings from Row fields the
// service guarantees: "found via source · pinned X — detail". Blocked and
// missing rows must keep their request and detail strings intact — this is
// the pairing operators read the hint against.

func TestRowDetail(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  control.Row
		want string
	}{
		{
			"found via source with pin and note",
			control.Row{Found: "3.11.0", Source: "mise", Requested: "3.13.3", Detail: "installed version differs from the project pin"},
			"3.11.0 via mise · pinned 3.13.3 — installed version differs from the project pin",
		},
		{"found only", control.Row{Found: "1.3.2"}, "1.3.2"},
		{"source with floor", control.Row{Source: "system", Requested: "≥2.30"}, "system · pinned ≥2.30"},
		{"pin only", control.Row{Requested: "3.13.3"}, "pinned 3.13.3"},
		{
			"blocked keeps request and detail",
			control.Row{Status: control.Blocked, Requested: "3.13.3", Detail: "waiting on mise"},
			"pinned 3.13.3 — waiting on mise",
		},
		{"detail without pin", control.Row{Detail: "shell integration active"}, "shell integration active"},
		{"empty row", control.Row{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, rowDetail(tc.row))
		})
	}
}

func TestSummaryLine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		counts map[control.Status]int
		want   string
	}{
		{
			"all three buckets",
			map[control.Status]int{control.Ready: 5, control.Notice: 2, control.Missing: 1, control.Blocked: 1},
			"control node: 5 ok, 2 warning(s), 2 error(s)",
		},
		{"all ready", map[control.Status]int{control.Ready: 7}, "control node: 7 ok"},
		{"warnings pass", map[control.Status]int{control.Ready: 4, control.Notice: 3}, "control node: 4 ok, 3 warning(s)"},
		{"empty report", map[control.Status]int{}, "control node: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, summaryLine(tc.counts))
		})
	}
}

func TestControlStatusMarkers(t *testing.T) {
	assert.Equal(t, ui.CheckDone, controlStatus(control.Ready))
	assert.Equal(t, ui.CheckWarn, controlStatus(control.Notice))
	assert.Equal(t, ui.CheckMissing, controlStatus(control.Missing))
	assert.Equal(t, ui.CheckBlocked, controlStatus(control.Blocked))
}
