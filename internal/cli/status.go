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
		Long: `Report onboarding progress. One checklist row per onboarding stage: config, project,
generation (the deploy/ tree), and per environment keys, secrets,
host provisioning, deployment and first-startup bootstrap (the automated
steps, verified against the live stack).
Rows read:
  done        status as expected, nothing to action
  missing     requires action
  blocked     an upstream stage is missing, so this check was skipped
  unverified  the condition could not be ascertained
--strict exits non-zero when a required stage is missing or blocked,
for scripts and CI; the informational user-config row never fails.
-e narrows the environment-scoped rows to one environment. --fast
skips the probes that dial out — remote deployment listings over SSH
and the SMTP relay handshake; local checks are cheap and always run.`,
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
	cmd.Flags().BoolVar(&fast, "fast", false, "skip probes that dial out (remote deployment listing, bootstrap steps, the SMTP relay handshake; local checks always run)")
	return cmd
}
