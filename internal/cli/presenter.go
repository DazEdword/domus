package cli

import (
	"slices"

	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/deploy"
	"github.com/dazedword/akalule-cloud/internal/ui"
)

// RenderDeployOutcome presents the outcome of a deploy.Up call: the container
// table (local deploys only — remote runs stream compose output directly),
// the completion step, and the access summary. Terminal hosts (the CLI and
// magefiles) share this so the deploy service itself never renders.
func RenderDeployOutcome(r ui.Renderer, res *deploy.UpResult) {
	if !res.Remote {
		renderContainers(r, res.Containers)
	}
	r.Step("Deployment Complete")
	renderAccessInfo(r, res.Deployment)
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
