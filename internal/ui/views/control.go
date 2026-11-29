package views

import (
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/ui"
)

// RenderControlReport draws a control-node verdict as a checklist: one row
// per tool, the requested state and the found state in the detail, the
// completing command as the hint. Errors and warnings decide the exit
// code — the view only says what is true.
func RenderControlReport(r ui.Renderer, rep control.Report) {
	rows := make([]ui.CheckRow, 0, len(rep.Rows))
	for _, row := range rep.Rows {
		rows = append(rows, ui.CheckRow{
			Status: controlStatus(row.Status),
			Label:  row.Tool,
			Detail: rowDetail(row),
			Hint:   row.Hint,
		})
	}
	r.Checklist(rows)
	r.Blank()
	counts := rep.Counts()
	r.Note(summaryLine(counts))
}

// summaryLine tallies the report for the closing line.
func summaryLine(counts map[control.Status]int) string {
	parts := []string{}
	if n := counts[control.Ready]; n > 0 {
		parts = append(parts, itoa(n)+" ok")
	}
	if n := counts[control.Notice]; n > 0 {
		parts = append(parts, itoa(n)+" warning(s)")
	}
	if n := counts[control.Missing] + counts[control.Blocked]; n > 0 {
		parts = append(parts, itoa(n)+" error(s)")
	}
	return "control node: " + strings.Join(parts, ", ")
}

func itoa(n int) string { return strconv.Itoa(n) }

// controlStatus maps a control verdict onto the checklist markers.
func controlStatus(s control.Status) ui.CheckStatus {
	switch s {
	case control.Ready:
		return ui.CheckDone
	case control.Notice:
		return ui.CheckWarn
	case control.Missing:
		return ui.CheckMissing
	}
	return ui.CheckBlocked
}

// rowDetail reads "3.13.3 via mise · pinned 3.13.3 — note": versions
// first, then whatever the verdict needs said.
func rowDetail(row control.Row) string {
	state := ""
	switch {
	case row.Found != "" && row.Source != "":
		state = row.Found + " via " + row.Source
	case row.Found != "":
		state = row.Found
	case row.Source != "":
		state = row.Source
	}
	if row.Requested != "" {
		if state == "" {
			state = "pinned " + row.Requested
		} else {
			state += " · pinned " + row.Requested
		}
	}
	if row.Detail != "" {
		if state == "" {
			return row.Detail
		}
		return state + " — " + row.Detail
	}
	return state
}
