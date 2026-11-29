package ui

import (
	"fmt"
	"text/tabwriter"
	"unicode/utf8"
)

// CheckStatus is the presentation role of one derived onboarding verdict
type CheckStatus uint8

const (
	// CheckUnverified is the zero value: no verdict — the probe failed,
	// the tooling is absent, or this build does not check the stage yet.
	// The renderers mark it with a dim "?", never a claim of failure.
	CheckUnverified CheckStatus = iota
	CheckDone
	CheckMissing
	CheckBlocked
	// CheckWarn is "present but divergent": a warning that never fails a
	// report — the control-node verdicts (version drift, native shadow)
	// need it; the onboarding checklist's four states do not.
	CheckWarn
)

func (s CheckStatus) String() string {
	switch s {
	case CheckDone:
		return "done"
	case CheckMissing:
		return "missing"
	case CheckBlocked:
		return "blocked"
	case CheckWarn:
		return "warn"
	}
	return "unverified"
}

type CheckRow struct {
	Status CheckStatus
	Label  string
	Detail string
	Hint   string
}

// checkMarks pairs each status with its styled marker for the glyph
// renderer. Plain mode prints the status words instead — a screen reader
// reads "missing" better than "heavy ballot x".
func (r *styled) checkMark(s CheckStatus) string {
	switch s {
	case CheckDone:
		return r.styles.Success.Render("✓")
	case CheckMissing:
		return r.styles.Error.Render("✗")
	case CheckBlocked:
		return r.styles.Dim.Render("-")
	case CheckWarn:
		return r.styles.Warn.Render("!")
	}
	return r.styles.Warn.Render("?")
}

func (r *styled) Checklist(rows []CheckRow) {
	w := checkLabelWidth(rows)
	for _, row := range rows {
		// The marker is styled separately from the padding so ANSI
		// escapes never shift the alignment.
		line := fmt.Sprintf("%s %-*s", r.checkMark(row.Status), w, row.Label)
		if row.Detail != "" {
			line += "  " + r.styles.Dim.Render(row.Detail)
		}
		writeLine(r.out, line)
		if row.Hint != "" {
			writeLine(r.out, r.styles.Dim.Render("   → "+row.Hint))
		}
	}
}

func (r *plain) Checklist(rows []CheckRow) {
	w := tabwriter.NewWriter(r.out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		writeLine(w, row.Status.String()+"\t"+row.Label+"\t"+row.Detail)
		if row.Hint != "" {
			writeLine(w, "\t\t→ "+row.Hint)
		}
	}
	w.Flush() //nolint:errcheck // best-effort output
}

// checkLabelWidth is the longest visible label, in runes.
func checkLabelWidth(rows []CheckRow) int {
	w := 0
	for _, row := range rows {
		if n := utf8.RuneCountInString(row.Label); n > w {
			w = n
		}
	}
	return w
}
