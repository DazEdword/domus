package views

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/ui"
)

// The views package translates typed domain results into ui.Renderer
// calls — the only presentation code that imports domain types. Rendering
// is read-only and prompt-free: gates live in internal/app.

// RenderDeployOutcome presents a deploy.Up: container table, completion
// step, health verdict, access summary. Shared by the CLI and magefiles
// so the deploy service itself never renders.
func RenderDeployOutcome(r ui.Renderer, res *deploy.UpResult) {
	RenderContainers(r, res.Containers)
	r.Step("Deployment Complete")
	RenderHealth(r, res.Health, res.Deployment.Name)
	RenderDomainChecks(r, res.Domains, res.Deployment.Name)
	RenderAccessInfo(r, res.Deployment)
}

func RenderDomainChecks(r ui.Renderer, checks []deploy.DomainCheck, envName string) {
	if len(checks) == 0 {
		return
	}
	failed := deploy.FailingDomains(checks)
	if len(failed) == 0 {
		r.Success(fmt.Sprintf("All %d domains serve through the proxy", len(checks)))
		return
	}
	r.Warn(fmt.Sprintf("%d of %d domains fail behind the proxy:", len(failed), len(checks)))
	for _, c := range failed {
		r.Note(fmt.Sprintf("  %s → %s : %s", c.Label, c.URL, c.Answer()))
	}
	r.Blank()
	r.Note("Container health is the process truth; these routes are the family's.")
	r.Note("Look from the inside: domus deploy logs -e " + envName + " — and re-check: curl -I <url>")
}

// RenderHealth presents the health verdict; when it is not green the
// escape hatches (ps --raw, per-service logs) advertise themselves.
func RenderHealth(r ui.Renderer, rep compose.HealthReport, envName string) {
	switch rep.Status {
	case compose.HealthRunning:
		noun := "containers"
		if rep.Total == 1 {
			noun = "container"
		}
		r.Success(fmt.Sprintf("All services healthy (%d %s)", rep.Total, noun))
	case compose.HealthNotDeployed:
		r.Warn("No containers reported — is the stack up? Check: domus deploy ps -e " + envName)
	default:
		var parts []string
		if len(rep.Open) > 0 {
			parts = append(parts, "not running: "+strings.Join(rep.Open, ", "))
		}
		if len(rep.Failed) > 0 {
			parts = append(parts, "exited non-zero: "+strings.Join(rep.Failed, ", "))
		}
		r.Warn("Services degraded — " + strings.Join(parts, "; "))
		r.Blank()
		r.Note("Not sure domus is reading this right? See docker's own words:")
		r.Note("  domus deploy ps --raw -e " + envName)
		first := ""
		if len(rep.Failed) > 0 {
			first = rep.Failed[0]
		} else if len(rep.Open) > 0 {
			first = rep.Open[0]
		}
		if first != "" {
			r.Note("And its logs:  domus deploy logs " + first + " -e " + envName)
		}
	}
}

// RenderContainers prints the container status table reported by a deploy
// or health check.
func RenderContainers(r ui.Renderer, containers []compose.ContainerSummary) {
	rows := make([][]string, 0, len(containers))
	for _, ct := range containers {
		rows = append(rows, []string{ct.Name, ct.Service, ct.Status, ct.Ports})
	}
	r.Table(ui.Table{
		Headers:   []string{"NAME", "SERVICE", "STATUS", "PORTS"},
		Rows:      rows,
		StatusCol: 2,
	})
}

// RenderAccessInfo prints the access URLs from project.yaml — the same
// source the proxy routes render from, so they always match what is
// served. No URLs configured gets guidance, never guessed domains.
func RenderAccessInfo(r ui.Renderer, cfg *config.Deployment) {
	r.Blank()

	displayName := cfg.DisplayName
	if displayName == "" {
		displayName = cfg.Name
	}
	r.Header("Environment: " + displayName)

	urls := cfg.AccessURLs
	if len(urls) == 0 {
		r.Note("No access URLs configured — add subdomains (or access_urls for " + cfg.Name + ") in project.yaml.")
		return
	}
	r.Note("Access via reverse proxy:")

	labels := make([]string, 0, len(urls))
	for label := range urls {
		labels = append(labels, label)
	}
	slices.Sort(labels)

	rows := make([][]string, 0, len(labels))
	for _, label := range labels {
		rows = append(rows, []string{label, urls[label]})
	}
	r.Table(ui.Table{
		Headers:   []string{"SERVICE", "URL"},
		Rows:      rows,
		StatusCol: ui.NoStatusCol,
	})

	if cfg.AccessNote != "" {
		r.Note("Note: " + cfg.AccessNote)
	}
}

// RenderBootstrapTable prints the first-startup step registry: STATE,
// STEP, GUIDANCE (what domus does and the by-hand fallback). total
// describes the registry, rows the ones being shown.
func RenderBootstrapTable(r ui.Renderer, envName string, rows []app.BootstrapRow, total int) {
	r.Blank()
	r.Header(fmt.Sprintf("Bootstrap: %s — %d first-startup steps", envName, total))

	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.State, row.Step, row.Guidance})
	}
	r.Table(ui.Table{
		Headers:   []string{"STATE", "STEP", "GUIDANCE"},
		Rows:      cells,
		StatusCol: 0,
	})
}
