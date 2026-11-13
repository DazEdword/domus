package cli

import (
	"fmt"

	"github.com/dazedword/akalule-cloud/internal/backup"
	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/spf13/cobra"
)

func newBackupCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("backup", "Manage environment backups")

	run := &cobra.Command{
		Use:   "run",
		Short: "Run a backup for the environment",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			envName := root.envName()

			cfg, err := root.config.GetConfig(envName, paths.ProjectFile)
			if err != nil {
				return err
			}

			root.render.Step("Running Backup: " + envName)

			var bs *backup.BackupService
			if cfg.RemoteHost != "" {
				target := command.RemoteTarget{User: cfg.RemoteUser, Host: cfg.RemoteHost}
				root.render.Step(fmt.Sprintf("Connecting to remote machine (%s)", target))
				cm, cmErr := compose.NewManagerWithHost(paths.ProjectRoot, target.DockerHost())
				if cmErr != nil {
					return fmt.Errorf("failed to create compose manager: %w", cmErr)
				}
				bs, err = backup.NewBackupService(paths.ProjectRoot, backup.WithComposeManager(cm))
			} else {
				bs, err = backup.NewBackupService(paths.ProjectRoot)
			}
			if err != nil {
				return err
			}

			output, err := bs.Run(cmd.Context(), env.EnvName(envName))
			if err != nil {
				return err
			}
			if output != "" {
				fmt.Print(output)
			}

			root.render.Success("Backup completed: " + envName)
			return nil
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "List available backup snapshots",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			envName := root.envName()

			root.render.Step("Listing Backup Snapshots: " + envName)

			bs, err := backup.NewBackupService(paths.ProjectRoot)
			if err != nil {
				return err
			}
			output, err := bs.List(cmd.Context(), env.EnvName(envName))
			if err != nil {
				return err
			}
			if output != "" {
				fmt.Print(output)
			}

			root.render.Success("Snapshot list complete: " + envName)
			return nil
		},
	}

	verify := &cobra.Command{
		Use:   "verify",
		Short: "Verify backup integrity",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			envName := root.envName()

			root.render.Step("Verifying Backup Integrity: " + envName)

			bs, err := backup.NewBackupService(paths.ProjectRoot)
			if err != nil {
				return err
			}
			output, err := bs.Verify(cmd.Context(), env.EnvName(envName))
			if err != nil {
				return err
			}
			if output != "" {
				fmt.Print(output)
			}

			root.render.Success("Backup verification complete: " + envName)
			return nil
		},
	}

	cmd.AddCommand(run, list, verify)
	return cmd
}
