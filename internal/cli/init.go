package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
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
			// The CLI user config is the very first artifact of onboarding:
			// create it (idempotently) before anything else, so the user's
			// settings home is ready for later config-dependent runs. A
			// failure here is a warning, not a blocker — the wizard's
			// project.yaml matters more.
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
			if errors.Is(err, onboard.ErrAborted) {
				// Declining the write or hitting Ctrl+C both mean "nothing
				// happened" — the setup is soft-aborted, never an ERROR.
				root.render.Warn("Setup aborted — nothing written.")
				return nil
			}
			if err != nil {
				return err
			}

			// The receipt is the derived checklist — every stage's truth in
			// one view, hints pointing at the same commands the walk runs.
			// fast=true: an init must never SSH-dial to answer "what next".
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

// runInitWizard is the interactive core of `domus init`: drive the form,
// write project.yaml, and seed the safety .gitignore. Both the init
// command and the onboarding sequencer run it — one wizard, two entry
// points, so "embedded in the walk" can never behave differently from
// "run standalone".
func runInitWizard(ctx context.Context, root *RootCommand, paths project.Paths) (*onboard.Result, error) {
	res, err := onboard.Run(ctx, paths, root.config, root.wizardOptions())
	if err != nil {
		return nil, err
	}

	root.render.Blank()
	root.render.Success("Wrote " + res.Path)

	// The very first artifact a self-hosted project needs is a
	// working tree it can hand to git: seed the ignore rules BEFORE
	// advising 'git init', so age identities can never end up
	// committed by someone following that advice naively.
	if created, err := seedProjectGitIgnore(paths.ProjectRoot); err != nil {
		root.render.Warn("Could not seed .gitignore: " + err.Error())
	} else if created {
		root.render.Note("Created .gitignore (age keys and plaintext secrets stay out of git)")
	}
	return res, nil
}

// wizardAvailable reports whether a wizard can actually run for this
// invocation: styled forms require raw keypresses on a full TTY, accessible
// forms at least a terminal stdin to read answers from. The interactive
// commands (init, config set) gate on it and otherwise point at their
// scripted paths instead of half-running the UI.
func (c *RootCommand) wizardAvailable(opts forms.Options) bool {
	if ui.IsInteractive(c.in, c.out) {
		return true
	}
	return opts.Accessible && ui.IsTerminalReader(c.in)
}

// wizardOptions translates the CLI's presentation settings for the
// wizard: the plain renderer (--plain flag, DOMUS_PLAIN, NO_COLOR, or
// piped stdout — all resolved by ui.New) opts into huh's accessibility
// mode, and styled runs inherit the renderer's resolved palette so forms
// and line output share one color scheme.
func (c *RootCommand) wizardOptions() onboard.Options {
	plain := c.render == nil || c.render.Plain()
	if plain {
		return onboard.Options{Accessible: true}
	}
	colors := ui.StylesFor(c.cfg.GetString("theme")).Colors()
	return onboard.Options{Palette: onboard.Palette{
		Header:  colors.Header,
		Info:    colors.Info,
		Success: colors.Success,
		Warn:    colors.Warn,
		Error:   colors.Error,
		Dim:     colors.Dim,
	}}
}

// initPaths resolves the target root for init itself. Unlike every other
// command, init runs BEFORE a project marker exists, so a not-found result
// falls back to the current directory: onboard then seeds the new
// project.yaml from the built-in defaults (see onboard.DefaultBase). Any
// other discovery failure (permissions, unreadable cwd) surfaces rather
// than being masked as "fresh start". Pass --dir to choose the target root
// explicitly.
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

// projectGitIgnore is the seed .gitignore for a new project: the rules that
// keep a naive "track everything" from leaking age identities or plaintext
// secrets. Encrypted secrets (deploy/env/secrets.*.enc.yaml) and the
// scaffold baseline (.domus/state.json) are deliberately NOT ignored —
// they are the things worth committing.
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

// seedProjectGitIgnore writes the safety .gitignore when the project has
// none. An existing file is the user's (or the repo's own) and never
// touched; (created=false) is returned in that case.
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
