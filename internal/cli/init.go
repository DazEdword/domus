package cli

import (
	"context"
	"errors"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
	"github.com/spf13/cobra"
)

func newInitCommand(root *RootCommand) *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate the fundamental project.yaml (first onboarding step, before deploy setup)",
		Long: `Interactive setup that writes project.yaml — the source of truth every other
command consumes. Name your project — the machine slug is generated from
the name you give (prefilled, editable) — choose a
hosting model (homelab or VPS), your domain, mail, family users, and
backups; existing project.yaml values load into the forms, so
re-running means review, not re-typing. Ctrl+C cancels anytime — nothing is
written. Requires an interactive terminal; without one the command prints how to
create project.yaml by hand instead of running the wizard.
--plain (or DOMUS_PLAIN=1) switches to huh's accessibility mode: one
ANSI-free line prompt per question, screen-reader and dumb-terminal friendly.
Runs anywhere: without an existing project.yaml it starts from the built-in
defaults (image pins + shared infrastructure), and re-running edits the
existing file idempotently.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.initPaths()
			if err != nil {
				return err
			}

			// init needs a human; without one, print the hand-edit path.
			opts := root.wizardOptions()
			if !root.wizardAvailable(opts) {
				root.render.Warn("init needs an interactive terminal — nothing was written.")
				root.render.Note("Without one, create project.yaml by hand (see the README example or a")
				root.render.Note("previous project), then continue the walk:")
				root.render.Blank()
				renderHandoff(root)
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

			// The receipt is the handoff, never a derivation: init writes
			// project.yaml and points at the surfaces that answer "what is
			// true now" — the walk and the status report.
			root.render.Blank()
			renderHandoff(root)
			root.render.Note("Track this project in git — 'domus upgrade' refreshes managed")
			root.render.Note("files, and version control is how you review or revert that:")
			root.render.Note("  git init && git add -A && git commit")
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "deprecated compatibility flag; init edits existing project.yaml idempotently")
	return cmd
}

// renderHandoff is init's closing guidance: the commands that own the
// checklist, named in their own words. No derivation runs here — stage
// verdicts belong to 'domus onboard' and 'domus status', never to the
// wizard that feeds them.
func renderHandoff(root *RootCommand) {
	root.render.Note("The project manifest has been crated successfully!")
	root.render.Note("Continue the onboarding journey by running:  domus onboard")
	root.render.Note("Read the onboarding checklist without starting the onboarding process with:  domus status")
	root.render.Note("Guides for everything ahead, start to finish:  " + app.DocsGettingStarted)
	root.render.Blank()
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
		root.render.Note("Created .gitignore (make sure age keys and plaintext secrets stay out of git!)")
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
