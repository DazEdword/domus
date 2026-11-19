package cli

import (
	"context"
	"errors"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui/views"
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
			ensureUserConfig(root)

			paths, err := root.initPaths()
			if err != nil {
				return err
			}

			// init needs a human; without one, print the hand-edit path.
			opts := root.wizardOptions()
			if !root.wizardAvailable(opts) {
				root.render.Warn("init needs an interactive terminal — nothing was written.")
				root.render.Note("Without one, create project.yaml by hand (see the README example or a")
				root.render.Note("previous project), then work the checklist it unlocks:")
				root.render.Blank()
				renderDerivedChecklist(cmd.Context(), root, paths)
				return nil
			}

			_, err = runInitWizard(cmd.Context(), root, paths)
			if errors.Is(err, forms.ErrAborted) {
				// Decline or Ctrl+C: nothing written — soft abort, not an error.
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
			renderDerivedChecklist(cmd.Context(), root, paths)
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

// ensureUserConfig creates the CLI config file idempotently before init's
// real work; failure warns but never blocks.
func ensureUserConfig(root *RootCommand) {
	path, err := root.userConfigPath()
	if err != nil {
		root.render.Warn("Could not determine the CLI config path: " + err.Error())
		return
	}
	created, err := root.userCfg.EnsureAt(path)
	if err != nil {
		root.render.Warn("Could not create the CLI config: " + err.Error())
		return
	}
	if created {
		root.render.Note("Created CLI config: " + path)
	}
}

// renderDerivedChecklist draws the fast-derived checklist — shared by
// init's no-TTY guidance path and the post-wizard receipt: the same
// question ("what is true now?") answered and rendered the same way.
func renderDerivedChecklist(ctx context.Context, root *RootCommand, paths project.Paths) {
	views.RenderChecklist(root.render, app.NewResolver(root.session(paths), true).Check(ctx))
}

// runInitWizard drives the form, writes project.yaml, seeds the safety
// .gitignore. The init command and the walk share it.
func runInitWizard(ctx context.Context, root *RootCommand, paths project.Paths) (*wizardResult, error) {
	res, err := runProjectWizard(ctx, paths, root.config, root.wizardOptions())
	if err != nil {
		return nil, err
	}

	root.render.Blank()
	root.render.Success("Wrote " + res.Path)

	// Seed ignores BEFORE advising 'git init', so following it can
	// never commit age keys.
	if created, err := project.SeedGitIgnore(paths.ProjectRoot); err != nil {
		root.render.Warn("Could not seed .gitignore: " + err.Error())
	} else if created {
		root.render.Note("Created .gitignore (age keys and plaintext secrets stay out of git)")
	}
	return res, nil
}

// initPaths resolves init's target root: ErrNotFound falls back to cwd
// (the wizard seeds from defaults); other discovery errors surface.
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
