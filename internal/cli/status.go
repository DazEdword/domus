package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newStatusCommand(root *RootCommand) *cobra.Command {
	var strict, fast bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Report onboarding progress, derived from the artifacts themselves",
		Long: `Where was I? One checklist row per onboarding stage — config, project,
generation (the deploy/ tree), and per environment keys, secrets,
host provisioning, deployment and first-startup bootstrap — computed
fresh on every run from files and probes. Nothing about progress is
recorded anywhere, so the answer is true in any clone, at any
interruption point, under any binary, and 'starting over' is just
re-running the idempotent command a row hints at. Rows read:
  done        the condition holds
  missing     it does not — run the hint
  blocked     an upstream stage is missing, so this check was skipped
  unverified  no verdict available (the probe failed or this build
              does not check it) — never an error, never a lie
--strict exits non-zero when a required stage is missing or blocked,
for scripts and CI; the informational user-config row never fails.
-e narrows the environment-scoped rows to one environment. --fast
skips remote deployment probes — each one dials the remote Docker
daemon over SSH; local listings are cheap and always run.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.projectPaths()
			if err != nil {
				return err
			}
			return app.Status(cmd.Context(), root.session(paths), app.StatusOptions{Strict: strict, Fast: fast})
		},
	}
	cmd.Flags().BoolVar(&strict, "strict", false, "exit non-zero when a required stage is missing or blocked")
	cmd.Flags().BoolVar(&fast, "fast", false, "skip probes that dial remote environments (deployment listing and bootstrap steps; local checks always run)")
	return cmd
}
