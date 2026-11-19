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
		Long: "Where was I? One checklist row per onboarding stage — config, project,\n" +
			"generation (the deploy/ tree), and per environment keys, secrets,\n" +
			"deployment and first-startup bootstrap — computed\n" +
			"fresh on every run from files and probes. Nothing about progress is\n" +
			"recorded anywhere, so the answer is true in any clone, at any\n" +
			"interruption point, under any binary, and 'starting over' is just\n" +
			"re-running the idempotent command a row hints at. Rows read:\n" +
			"  done        the condition holds\n" +
			"  missing     it does not — run the hint\n" +
			"  blocked     an upstream stage is missing, so this check was skipped\n" +
			"  unverified  no verdict available (the probe failed or this build\n" +
			"              does not check it) — never an error, never a lie\n" +
			"--strict exits non-zero when a required stage is missing or blocked,\n" +
			"for scripts and CI; the informational user-config row never fails.\n" +
			"-e narrows the environment-scoped rows to one environment. --fast\n" +
			"skips remote deployment probes — each one dials the remote Docker\n" +
			"daemon over SSH; local listings are cheap and always run.",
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
	cmd.Flags().BoolVar(&fast, "fast", false, "skip deployment probes for remote environments (local listings always run)")
	return cmd
}
