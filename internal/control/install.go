package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrMiseMissing reports the one prerequisite no command can automate:
// mise itself. Nothing installs until it is on PATH.
var ErrMiseMissing = errors.New("mise is not installed")

// InstallOptions tunes the run.
type InstallOptions struct {
	// Force reinstalls mise-owned copies even when the pinned version is
	// already there — it never forces package-manager actions.
	Force bool
}

// Install realizes the project's mise.toml on this machine:
//
//   - mise absent → the run stops with ErrMiseMissing and the bootstrap
//     guidance; domus does not pipe a remote installer into a shell.
//   - mise-managed tools → one `mise install -C <root>`, idempotent: mise
//     installs what the config requests and is missing and touches
//     everything else not. A native copy of a tool never blocks this —
//     the mise copy is what the project runs; the native one is reported,
//     not consulted (see Check).
//   - system tools (git, rsync) → confirmed package-manager command; on
//     hosts without a TTY (or without a human hook) the command prints in
//     the result and the user runs it.
//
// Install reports what it did and what remains, in Progress lines, so the
// calling layer renders exactly what happened.
func (s *Service) Install(ctx context.Context, opts InstallOptions, progress func(line string)) error {
	if progress == nil {
		progress = func(string) {}
	}

	if _, err := s.LookPath("mise"); err != nil {
		return fmt.Errorf("%w — %s", ErrMiseMissing, miseInstallHint)
	}
	project, err := s.LoadProjectManifest()
	if err != nil {
		return fmt.Errorf("%w — run 'domus env generate' before 'domus control install'", err)
	}

	// The generated file needs mise's trust before ANY non-interactive
	// command reads it — a fresh project's mise.toml is refused until then,
	// and a spawned child cannot answer mise's prompt.
	if err := s.trustManifestGuarded(ctx, progress); err != nil {
		return err
	}

	installed, err := s.miseInstalled(ctx)
	if err != nil {
		// A stale trust-state failure resolves itself right after the
		// trust above; one retry distinguishes "was just untrusted" from
		// a mise that truly cannot answer.
		if isUntrustedStore(err) {
			installed, err = s.miseInstalled(ctx)
		}
		if err != nil {
			return fmt.Errorf("mise install state unreadable: %w", err)
		}
	}

	// Which requests need a mise action? Missing outright, or present off
	// pin. Native PATH copies do not appear here — mise install shadows
	// them by design. --force re-resolves everything through mise's own
	// `--force` instead of picking per-tool victims.
	var need []ToolRequest
	for _, t := range project.Tools {
		have, hit := firstInstalled(installed, t.Key)
		if !hit || have != t.Pin {
			need = append(need, t)
		}
	}

	if len(need) > 0 || opts.Force {
		names := make([]string, 0, len(need))
		for _, t := range need {
			names = append(names, fmt.Sprintf("%s@%s", t.Key, t.Pin))
		}
		if opts.Force {
			progress("mise install --force (reinstalling pinned toolchain)")
		} else {
			progress("mise install: " + strings.Join(names, ", "))
		}
		if err := s.installMiseTools(ctx, opts.Force); err != nil {
			return fmt.Errorf("mise install failed: %w", err)
		}
	} else {
		progress("mise toolchain already satisfies " + ManifestName)
	}

	// System tools: install only when absent (a floor miss is a warning a
	// human decides about).
	var missingSys []SystemTool
	for _, t := range systemTools {
		if _, err := s.LookPath(t.Name); err != nil {
			missingSys = append(missingSys, t)
		}
	}
	if len(missingSys) > 0 {
		pm, pmOK := s.detectPkgManager()
		var argv []string
		line := ""
		if pmOK {
			if a, ok := pkgInstallArgs(pm, missingSys); ok {
				argv = a
				line = strings.Join(a, " ")
			}
		}
		note := fmt.Sprintf("system tools missing: %s", joinToolNames(missingSys))
		switch {
		case line == "":
			return fmt.Errorf("%s — no known %s package names; install them by hand", note, pm.ID)
		case s.confirm("Install with your package manager? " + line + " [y/N] "):
			progress("running: " + line)
			if err := s.runInstall(ctx, argv); err != nil {
				return fmt.Errorf("package install failed: %w", err)
			}
			for _, t := range missingSys {
				progress("installed " + t.Name)
			}
		default:
			progress(note + " — run yourself: " + line)
		}
	}

	// Honest close: whatever Check still calls an error after this run.
	rep := s.Check(ctx)
	if rep.HasErrors() {
		return fmt.Errorf("control node still incomplete: %s", strings.Join(errorLines(rep), "; "))
	}
	if !s.activatedInShell() {
		progress("note: activate mise in your shell — " +
			`eval "$(mise activate ` + shellName(s.Getenv("SHELL")) + `)"`)
	}
	return nil
}

// Uninstall removes the mise installations the project's manifest pins —
// the per-host undo of `control install`. It never touches system
// packages, never edits the project's mise.toml (a generated file under
// version control), and never prunes versions domus does not own.
//
// The honest caveat is part of the confirmation: mise installs live in one
// shared data directory, so a pinned version another project also uses
// leaves the machine for both.
func (s *Service) Uninstall(ctx context.Context, progress func(line string)) error {
	if progress == nil {
		progress = func(string) {}
	}
	if _, err := s.LookPath("mise"); err != nil {
		return fmt.Errorf("%w — nothing domus installed can be resolved without it", ErrMiseMissing)
	}
	project, err := s.LoadProjectManifest()
	if err != nil {
		return fmt.Errorf("%w — nothing to undo without the manifest", err)
	}
	if err := s.trustManifestGuarded(ctx, progress); err != nil {
		return err
	}
	installed, err := s.miseInstalled(ctx)
	if err != nil {
		return fmt.Errorf("mise install state unreadable: %w", err)
	}

	var specs []string
	for _, t := range project.Tools {
		have, hit := firstInstalled(installed, t.Key)
		if hit {
			specs = append(specs, fmt.Sprintf("%s@%s", t.Key, have))
		}
	}
	if len(specs) == 0 {
		progress("nothing to remove — the manifest's tools are not installed")
		return nil
	}
	prompt := "Uninstall " + strings.Join(specs, ", ") +
		"? Shared mise installs used by other configs would leave the machine too. [y/N] "
	if !s.confirm(prompt) {
		return errors.New("uninstall declined")
	}
	progress("mise uninstall " + strings.Join(specs, " "))
	if err := s.uninstallMise(ctx, specs); err != nil {
		return fmt.Errorf("mise uninstall failed: %w", err)
	}
	for _, line := range specs {
		progress("removed " + line)
	}
	progress("system packages were not touched (git, rsync stay installed)")
	return nil
}

// firstInstalled finds the mise-installed version for a key, if any.
func firstInstalled(m map[string][]installedEntry, key string) (string, bool) {
	for _, e := range m[key] {
		if e.Installed {
			return e.Version, true
		}
	}
	return "", false
}

func joinToolNames(tools []SystemTool) string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return strings.Join(names, ", ")
}

// errorLines condenses error verdicts for the post-install summary.
func errorLines(rep Report) []string {
	var out []string
	for _, r := range rep.Rows {
		if r.Status.IsError() {
			out = append(out, fmt.Sprintf("%s: %s", r.Tool, r.Detail))
		}
	}
	return out
}
