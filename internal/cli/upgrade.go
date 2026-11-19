package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

// newUpgradeCommand builds `domus upgrade`: flags + app.Upgrade. The
// payload in this binary is the newest version of every managed file.
func newUpgradeCommand(root *RootCommand) *cobra.Command {
	var (
		check    bool
		force    bool
		adoptAll bool
		yes      bool
	)

	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Refresh tool-managed deploy files",
		Long: "Sync the project tree against the embedded payload of this CLI build:\n" +
			"re-render every environment, re-copy the static assets, retire files the\n" +
			"payload dropped, and record the new baseline in .domus/state.json.\n" +
			"Templates and payload files ship with the binary, so upgrading the CLI\n" +
			"and upgrading the project are the same act — run this after installing\n" +
			"a new release.\n" +
			"Managed files you hand-edited are KEPT: the incoming version is staged\n" +
			"as <file>.domus-new for diffing, and nothing else on disk moves.\n" +
			"--adopt-all records your edits as the baseline (you own those files\n" +
			"now); --force overwrites them with the payload (pair it with a git\n" +
			"commit — see the version-control warning, settable off via the\n" +
			"warnings.vcs user-config key).\n" +
			"--check reports staleness and drift without writing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.Upgrade(cmd.Context(), root.session(paths), app.UpgradeOptions{
				Check: check, Force: force, AdoptAll: adoptAll, Yes: yes,
			})
		},
	}
	addForceFlag(cmd, &force, "overwrite local edits to managed files instead of keeping them as conflicts")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the version-control warning without overwriting edits")
	cmd.Flags().BoolVar(&check, "check", false, "report scaffold staleness and drift without writing")
	cmd.Flags().BoolVar(&adoptAll, "adopt-all", false, "keep local edits to managed files as the new baseline")
	return cmd
}
