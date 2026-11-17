package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/spf13/cobra"
)

func newInitCommand(root *RootCommand) *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate the fundamental project.yaml (first onboarding step, before deploy setup)",
		Long: "Interactive setup that writes project.yaml — the source of truth every other\n" +
			"command consumes. Name your project — the machine slug is generated from\n" +
			"the name you give (prefilled, editable) — choose a\n" +
			"hosting model (homelab or VPS), your domain, mail, family users, and\n" +
			"backups; existing project.yaml values load into the forms, so\n" +
			"re-running means review, not re-typing. Ctrl+C cancels anytime — nothing is\n" +
			"written. Requires an interactive terminal; without one the command prints how to\n" +
			"create project.yaml by hand instead of running the wizard.\n" +
			"--plain (or DOMUS_PLAIN=1) switches to huh's accessibility mode: one\n" +
			"ANSI-free line prompt per question, screen-reader and dumb-terminal friendly.\n" +
			"Runs anywhere: without an existing project.yaml it starts from the built-in\n" +
			"defaults (image pins + shared infrastructure), and re-running edits the\n" +
			"existing file idempotently.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The user config is created first, idempotently; its failure
			// warns but never blocks — project.yaml is what this command is for.
			if path, err := root.userConfigPath(); err != nil {
				root.render.Warn("Could not determine the CLI config path: " + err.Error())
			} else if created, err := root.userCfg.EnsureAt(path); err != nil {
				root.render.Warn("Could not create the CLI config: " + err.Error())
			} else if created {
				root.render.Note("Created CLI config: " + path)
			}

			paths, err := root.initPaths()
			if err != nil {
				return err
			}

			// init needs a human at the keyboard; without one, point at the
			// hand-edit path instead of half-running a form UI.
			opts := root.wizardOptions()
			if !root.wizardAvailable(opts) {
				root.render.Warn("init needs an interactive terminal — nothing was written.")
				root.render.Note("Without one, create project.yaml by hand (see the README example or a")
				root.render.Note("previous project), then work the checklist it unlocks:")
				root.render.Blank()
				renderChecklist(root.render, root.stageResolver(paths, true).Check(cmd.Context()))
				return nil
			}

			_, err = runInitWizard(cmd.Context(), root, paths)
			if errors.Is(err, forms.ErrAborted) {
				// Decline or Ctrl+C: nothing was written — soft abort, not an error.
				root.render.Warn("Setup aborted — nothing written.")
				return nil
			}
			if err != nil {
				return err
			}

			// The receipt is the derived checklist; fast=true: init must
			// never SSH-dial to answer "what next".
			root.render.Blank()
			root.render.Note("Onboarding stages, derived from this project's files:")
			renderChecklist(root.render, root.stageResolver(paths, true).Check(cmd.Context()))
			root.render.Blank()
			root.render.Note("Continue the walk:  domus onboard")
			root.render.Note("Track this project in git — 'domus upgrade' refreshes managed")
			root.render.Note("files, and version control is how you review or revert that:")
			root.render.Note("  git init && git add -A && git commit")
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "deprecated compatibility flag; init edits existing project.yaml idempotently")
	return cmd
}

// runInitWizard is the interactive core of init: drive the form, write
// project.yaml, seed the safety .gitignore. The init command and the
// onboarding sequencer share it, so embedded and standalone cannot drift.
func runInitWizard(ctx context.Context, root *RootCommand, paths project.Paths) (*wizardResult, error) {
	res, err := runProjectWizard(ctx, paths, root.config, root.wizardOptions())
	if err != nil {
		return nil, err
	}

	root.render.Blank()
	root.render.Success("Wrote " + res.Path)

	// Seed the ignore rules BEFORE advising 'git init', so following
	// that advice can never commit age keys.
	if created, err := seedProjectGitIgnore(paths.ProjectRoot); err != nil {
		root.render.Warn("Could not seed .gitignore: " + err.Error())
	} else if created {
		root.render.Note("Created .gitignore (age keys and plaintext secrets stay out of git)")
	}
	return res, nil
}

// wizardAvailable gates the interactive commands: styled forms need a
// full TTY, accessible forms at least a terminal stdin. Otherwise they
// point at their scripted paths instead of half-running the UI.
func (c *RootCommand) wizardAvailable(opts forms.Options) bool {
	if ui.IsInteractive(c.in, c.out) {
		return true
	}
	return opts.Accessible && ui.IsTerminalReader(c.in)
}

// wizardOptions maps CLI presentation onto form options: the plain
// renderer opts into accessible line prompts; an explicit theme becomes the
// palette; auto leaves it empty so forms paint from the live terminal
// detection huh does.
func (c *RootCommand) wizardOptions() forms.Options {
	if c.render == nil || c.render.Plain() {
		return forms.Options{Accessible: true}
	}
	theme := c.cfg.GetString("theme")
	if !ui.ExplicitTheme(theme) {
		return forms.Options{}
	}
	// Only explicit themes get here; StylesFor ignores the bool for them.
	return forms.Options{Palette: ui.StylesFor(theme, false).Colors()}
}

// initPaths resolves init's target root. Unlike the other commands, init
// runs BEFORE a project marker exists, so ErrNotFound falls back to cwd —
// the wizard seeds from the built-in defaults (see project.DefaultBase).
// Any other discovery error surfaces rather than being masked as "fresh
// start".
func (c *RootCommand) initPaths() (project.Paths, error) {
	paths, err := c.projectPaths()
	if err == nil {
		return paths, nil
	}
	if !errors.Is(err, project.ErrNotFound) {
		return project.Paths{}, err
	}
	cwd, err := project.CurrentDir()
	if err != nil {
		return project.Paths{}, err
	}
	return project.At(cwd), nil
}

// projectGitIgnore keeps a naive "track everything" from leaking age
// identities or plaintext secrets. Encrypted secrets and .domus/state.json
// are deliberately NOT ignored — they belong in git.
const projectGitIgnore = `# Domus — age identities and plaintext secrets must never be
# committed. Encrypted deploy/env/secrets.*.enc.yaml and
# .domus/state.json ARE meant to be tracked; they are not ignored here.
.sops/
/secrets/
*.key
id_rsa*

# Local editor / OS noise
.env.local
*.swp
.DS_Store
__pycache__/
*.pyc

# Local overrides for generated env files (generated ones are committed)
.env.*.local
`

// seedProjectGitIgnore writes the safety .gitignore only when the project
// has none; an existing file is the user's and never touched.
func seedProjectGitIgnore(projectRoot string) (bool, error) {
	path := filepath.Join(projectRoot, ".gitignore")
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.WriteFile(path, []byte(projectGitIgnore), 0o644); err != nil {
		return false, fmt.Errorf("failed to write %s: %w", path, err)
	}
	return true, nil
}
