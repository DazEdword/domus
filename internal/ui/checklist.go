package ui

import (
	"fmt"
	"text/tabwriter"
	"unicode/utf8"
)

// CheckStatus is the presentation role of one derived onboarding verdict.
// The domain semantics live in internal/onboard; the CLI maps verdicts to
// these four values so the renderers know markers and colors, not stages.
type CheckStatus uint8

const (
	// CheckUnverified is the zero value: no marker, no color, no claim.
	CheckUnverified CheckStatus = iota
	CheckDone
	CheckMissing
	CheckBlocked
)

func (s CheckStatus) String() string {
	switch s {
	case CheckDone:
		return "done"
	case CheckMissing:
		return "missing"
	case CheckBlocked:
		return "blocked"
	}
	return "unverified"
}

// CheckRow is one checklist line: an aligned label ("scaffold homelab"),
// the derived detail, and the completing command as an indented hint when
// the row is open.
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
		return r.styles.Dim.Render("⛔")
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
