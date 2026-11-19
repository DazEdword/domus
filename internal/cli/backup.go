package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newBackupCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("backup", "Manage environment backups")

	session := func() (*app.Session, error) {
		paths, err := root.requireProject()
		if err != nil {
			return nil, err
		}
		return root.session(paths), nil
	}

	run := &cobra.Command{
		Use:   "run",
		Short: "Run a backup for the environment",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return app.BackupRun(cmd.Context(), sess, root.envName())
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List available backup snapshots",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return app.BackupList(cmd.Context(), sess, root.envName())
		},
	}

	verify := &cobra.Command{
		Use:   "verify",
		Short: "Verify backup integrity",
		RunE: func(cmd *cobra.Command, _ []string) error {
			sess, err := session()
			if err != nil {
				return err
			}
			return app.BackupVerify(cmd.Context(), sess, root.envName())
		},
	}

	cmd.AddCommand(run, list, verify)
	return cmd
}
