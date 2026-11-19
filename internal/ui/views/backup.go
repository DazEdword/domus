package views

import (
	"fmt"

	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/ui"
	"github.com/docker/go-units"
)

// RenderRestorePlan shows where the restore runs, which snapshot, and
// which volumes are at stake.
func RenderRestorePlan(r ui.Renderer, plan *backup.RestorePlan) {
	r.Header(fmt.Sprintf("Restore plan: %s → %s", plan.Source, plan.Destination))
	r.Note(fmt.Sprintf("Where: docker host %q · stack: %s · project: %s", plan.DockerHost, plan.Destination, plan.Project))

	snapshot := fmt.Sprintf("snapshot %s (%s)", plan.Snapshot.ShortID(), plan.Snapshot.Time)
	if plan.Snapshot.Size != "" {
		snapshot += ", size " + plan.Snapshot.Size
	}
	r.Step(snapshot)

	mode := fmt.Sprintf("Target volumes carry the _%s suffix; %s's primary volumes stay untouched.", plan.VolumeSuffix, plan.Destination)
	if plan.VolumeSuffix.IsPrimary() {
		mode = fmt.Sprintf("Target volumes are %s's PRIMARY VOLUMES — %s's current data will be replaced.", plan.Destination, plan.Destination)
	}
	r.Note(mode)

	r.Table(ui.Table{
		Headers:   []string{"Destination volume", "On disk", "Status"},
		Rows:      volumeRows(plan.Volumes, "exists, WILL BE OVERWRITTEN"),
		StatusCol: ui.NoStatusCol,
	})
}

// RenderDestroyPlan shows which suffixed volumes die on which daemon.
func RenderDestroyPlan(r ui.Renderer, target *backup.DestroyTarget) {
	r.Header(fmt.Sprintf("Destroy plan: %d volumes with suffix _%s", len(target.Volumes), target.Suffix))
	r.Warn(fmt.Sprintf("Where: docker host %q · stack: %s · project: %s", target.DockerHost, target.Stack, target.Project))
	r.Warn("These volumes are deleted permanently and cannot be recovered.")
	r.Note("Only suffixed volumes are listed; default (unsuffixed) volumes are never targeted.")

	r.Table(ui.Table{
		Headers:   []string{"Volume", "On disk", "Status"},
		Rows:      volumeRows(target.Volumes, "exists, WILL BE DELETED"),
		StatusCol: ui.NoStatusCol,
	})
}

// volumeRows tabulates volume sizes and fates.
func volumeRows(states []backup.VolumeState, existsStatus string) [][]string {
	rows := make([][]string, 0, len(states))
	for _, v := range states {
		size := "—"
		status := "new, will be created"
		if v.Exists {
			size = units.BytesSize(float64(v.UsedBytes))
			status = existsStatus
		}
		rows = append(rows, []string{v.Name, size, status})
	}
	return rows
}
