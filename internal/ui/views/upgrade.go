package views

import (
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/render"
	"github.com/dazedword/domus/internal/ui"
)

// UpgradeSummary renders one sync pass as a single line.
func UpgradeSummary(res *render.ApplyResult) string {
	parts := []string{
		strconv.Itoa(len(res.Written)) + " written",
		strconv.Itoa(len(res.Unchanged)) + " unchanged",
	}
	if len(res.Adopted) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Adopted))+" adopted")
	}
	if len(res.Conflicts) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Conflicts))+" conflicted")
	}
	if len(res.Deleted) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Deleted))+" retired")
	}
	if len(res.Unmanaged) > 0 {
		parts = append(parts, strconv.Itoa(len(res.Unmanaged))+" left unmanaged")
	}
	return strings.Join(parts, ", ")
}

// RenderUpgradeSummary presents a completed sync pass as its receipt line.
func RenderUpgradeSummary(r ui.Renderer, res *render.ApplyResult) {
	r.Blank()
	r.Success("Upgrade complete: " + UpgradeSummary(res))
}

// RenderConflicts surfaces preserved local edits: the managed file is
// untouched, the incoming payload version is staged beside it.
func RenderConflicts(r ui.Renderer, conflicts []render.Conflict) {
	if len(conflicts) == 0 {
		return
	}
	for _, cf := range conflicts {
		r.Warn("Kept your edits: " + cf.Path)
		r.Note("  incoming version staged at " + cf.NewFile)
	}
	r.Note("Diff each pair, delete the .domus-new files when done — or rerun with --force/--adopt-all.")
}
