package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/ui"
)

// RenderDeployOutcome presents the outcome of a deploy.Up call: the typed
// container table (local and remote alike — the tail is structured now),
// the completion step, the health verdict with its escape hatches, and
// the access summary. Terminal hosts (the CLI and magefiles) share this
// so the deploy service itself never renders.
func RenderDeployOutcome(r ui.Renderer, res *deploy.UpResult) {
	renderContainers(r, res.Containers)
	r.Step("Deployment Complete")
	renderHealth(r, res.Health, res.Deployment.Name)
	renderAccessInfo(r, res.Deployment)
}

// renderHealth presents the compose classifier's verdict. When it is not
// green, the escape hatches advertise themselves: per-service logs, and
// `domus deploy ps --raw` — docker's own words, bypassing domus's
// parsing entirely — precisely at the moment their absence would hurt.
func renderHealth(r ui.Renderer, rep compose.HealthReport, envName string) {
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

// progress exposes the active renderer as the services' console.Progress sink.
// ui.Renderer satisfies Progress structurally, so no adapter is needed; the
// renderer decorates the semantic events with styling.
func (c *RootCommand) progress() console.Progress {
	return c.render
}

// streams wires service subprocess IO to the CLI's own streams: commands
// inherit the terminal's stdin and share stdout with renderer output.
func (c *RootCommand) streams() console.Streams {
	return console.Streams{Stdin: c.in, Stdout: c.out, Stderr: c.out}
}

// renderContainers prints the container status table reported by a deploy
// or health check.
func renderContainers(r ui.Renderer, containers []compose.ContainerSummary) {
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

// renderAccessInfo prints an environment's access URLs from its project.yaml
// deployment — the same source the reverse-proxy routes are generated from,
// so displayed URLs always match what is actually served. Environments with
// no subdomains (and therefore no routes) get config guidance instead of
// guessed URLs.
func renderAccessInfo(r ui.Renderer, cfg *config.Deployment) {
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
