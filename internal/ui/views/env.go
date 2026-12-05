package views

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
)

// RenderEnvList prints every environment, active one marked.
func RenderEnvList(r ui.Renderer, proj *config.Project, active string) {
	rows := make([][]string, 0, len(proj.Environments))
	for _, name := range proj.SortedEnvironmentNames() {
		cfg := proj.Environments[name]
		marker := ""
		if name == active {
			marker = "*"
		}
		remote := "-"
		if cfg.RemoteHost != "" {
			remote = fmt.Sprintf("%s@%s", cfg.RemoteUser, cfg.RemoteHost)
		}
		display := envDisplayName(name, cfg)
		rows = append(rows, []string{marker, name, display, remote})
	}

	r.Table(ui.Table{
		Headers:   []string{"ACTIVE", "NAME", "DISPLAY", "REMOTE"},
		Rows:      rows,
		StatusCol: ui.NoStatusCol,
	})
}

// RenderEnvDetails prints every configuration detail of one environment.
func RenderEnvDetails(r ui.Renderer, name string, cfg config.Deployment, active bool) {
	display := envDisplayName(name, cfg)
	protected := "no"
	if env.EnvName(name).IsProtected() {
		protected = "yes"
	}
	remoteHost, remoteUser, remotePort, remoteDir := "-", "-", "-", "-"
	if cfg.RemoteHost != "" {
		remoteHost, remoteUser, remotePort, remoteDir = cfg.RemoteHost, cfg.RemoteUser, cfg.RemotePort, cfg.RemoteDir
	}
	if active {
		r.Header("Environment: " + name + " (active)")
	} else {
		r.Header("Environment: " + name)
	}
	r.Note("  Display name:  " + display)
	r.Note("  Protected:     " + protected)
	r.Note("  Remote host:   " + remoteHost)
	r.Note("  Remote user:   " + remoteUser)
	r.Note("  Remote port:   " + remotePort)
	r.Note("  Remote dir:    " + remoteDir)

	if len(cfg.AccessURLs) > 0 {
		r.Note("  Access URLs:")
		labels := make([]string, 0, len(cfg.AccessURLs))
		for label := range cfg.AccessURLs {
			labels = append(labels, label)
		}
		slices.Sort(labels)
		rows := make([][]string, 0, len(labels))
		for _, label := range labels {
			rows = append(rows, []string{"    " + label, cfg.AccessURLs[label]})
		}
		r.Table(ui.Table{
			Headers:   []string{"SERVICE", "URL"},
			Rows:      rows,
			StatusCol: ui.NoStatusCol,
		})
	}
	if cfg.AccessNote != "" {
		r.Note("  Access note:   " + cfg.AccessNote)
	}
}

// StatusHeader summarizes the project on one line: identity plus the
// environment list with the active one marked.
func StatusHeader(proj *config.Project, active string) string {
	var parts []string
	b := proj.Shared.Branding
	switch {
	case b.ProjectName != "" && b.ProjectSlug != "":
		parts = append(parts, fmt.Sprintf("Project: %s (%s)", b.ProjectName, b.ProjectSlug))
	case b.ProjectName != "":
		parts = append(parts, "Project: "+b.ProjectName)
	}
	names := proj.SortedEnvironmentNames()
	if len(names) > 0 {
		line := "envs: " + strings.Join(names, ", ")
		for _, n := range names {
			if n == active {
				line += " — active: " + active
				break
			}
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " — ")
}

// RenderSecretsAudit lists the vault audit — one row per required key,
// never a value.
func RenderSecretsAudit(r ui.Renderer, envName string, rep *env.SecretsReport) {
	rows := make([]ui.CheckRow, 0, len(rep.Findings))
	for _, f := range rep.Findings {
		row := ui.CheckRow{Status: ui.CheckDone, Label: f.Key, Detail: "set"}
		if !f.Set {
			row.Status = ui.CheckMissing
			row.Detail = "unset"
			if f.Purpose != "" {
				row.Detail = f.Purpose
			}
		}
		rows = append(rows, row)
	}
	r.Blank()
	r.Header(fmt.Sprintf("Secrets: %s — %d/%d required set", envName, rep.Required-len(rep.Open), rep.Required))
	r.Checklist(rows)
}

func envDisplayName(name string, cfg config.Deployment) string {
	if cfg.DisplayName != "" {
		return cfg.DisplayName
	}
	return name
}

func RenderSecretsBackup(r ui.Renderer, res *secrets.BackupResult) {
	r.Blank()
	if res.Streamed {
		r.Header("Secrets bundle streamed to stdout")
	} else {
		r.Header("Secrets bundle: " + res.Path)
	}

	rows := make([]ui.CheckRow, 0, len(res.Envs))
	for _, be := range res.Envs {
		row := ui.CheckRow{Status: ui.CheckDone, Label: be.Name, Detail: strings.Join(be.Files, ", ")}
		if len(be.Files) == 0 {
			row.Status = ui.CheckMissing
			row.Detail = "nothing found to include"
		}
		rows = append(rows, row)
	}
	r.Checklist(rows)

	for _, w := range res.Warnings {
		if w.Env != "" {
			r.Warn(w.Env + ": " + w.Note)
			continue
		}
		r.Warn(w.Note)
	}

	r.Blank()
	if res.Streamed {
		r.Header("Keep your backup")
		backupSteps(r,
			verifyStep("Confirm the destination:",
				"age -d -i <your key> <file>.age | tar tzf -"),
			storeStep("Move it somewhere safe."),
			reRunStep,
		)
		r.Blank()
		return
	}

	r.Header("Next steps (this backup is plaintext!)")
	backupSteps(r,
		[]string{
			"Encrypt and store the files somewhere safe. If this",
			"machine dies, you need a key you kept:",
			"  age -r <your-personal-age-pubkey> -o " + res.Path + ".age " + res.Path,
		},
		storeStep("Move the encrypted bundle off this machine."),
		verifyStep("Verify it before trusting it:",
			"age -d -i <your key> "+res.Path+".age | tar tzf -"),
		[]string{"Destroy the plaintext original:  shred -u " + res.Path},
		reRunStep,
	)
	r.Blank()
}

// backupSteps prints numbered instruction blocks: the first line of each
// step gets its number, continuations hang aligned beneath it.
func backupSteps(r ui.Renderer, steps ...[]string) {
	for i, step := range steps {
		for j, line := range step {
			if j == 0 {
				r.Note(fmt.Sprintf("  %d. %s", i+1, line))
				continue
			}
			r.Note("     " + line)
		}
	}
}

// verifyStep and storeStep are the blocks both instruction branches end
// with; defining them once keeps file-mode and streamed advice from
// drifting apart.
func verifyStep(lead, cmd string) []string {
	return []string{lead, "  " + cmd,
		"→ .sops/<env>/keys.txt and credentials/<env>.txt must be listed"}
}

// storeStep pairs the mode-specific head with the shared redundancy
// advice — no opinion about where or how.
func storeStep(head string) []string {
	return []string{head,
		"Two or more copies in different locations are recommended."}
}

var reRunStep = []string{
	"Re-run after any change to .sops/, vault sealing or backup",
	"creds — an old bundle quietly stops matching the live keys.",
}
