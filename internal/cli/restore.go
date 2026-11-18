package cli

import (
	"errors"

	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newRestoreCommand(root *RootCommand) *cobra.Command {
	var (
		verifyFromEnv string
	)

	cmd := &cobra.Command{
		Use:   "restore [snapshot]",
		Short: "Restore an environment's own backup snapshot into its stack",
		Long: "Restore the --env/-e environment's snapshot into the SAME environment's\n" +
			"stack, OVERWRITING its PRIMARY volumes — its current data is replaced.\n" +
			"Each environment restores only its own backup; the resolved env (default\n" +
			"dev) is both source and destination.\n" +
			"An optional [snapshot] positional pins the restic snapshot to restore:\n" +
			"an exact ID or unambiguous prefix, verified to exist in the backup\n" +
			"before anything runs. Omit it to restore the latest snapshot.\n" +
			"The stack is always stopped first.\n" +
			"To exercise ANOTHER environment's backup WITHOUT touching live volumes,\n" +
			"use 'restore verify --from <env>', which restores into disposable\n" +
			"dev-only volumes.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := app.RestoreConfig(root.envName(), args)
			if err != nil {
				return err
			}
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.RunRestore(cmd.Context(), root.session(paths), cfg, app.NewRestoreService)
		},
	}

	verify := &cobra.Command{
		Use:   "verify --from <env> [snapshot]",
		Short: "Restore a backup into disposable dev volumes to verify it",
		Long: "One step past 'backup verify' (which only checks integrity): restore\n" +
			"--from's snapshot into dev's _restored volumes and bring the\n" +
			"stack up, so the data can be inspected served-by-the-app WITHOUT\n" +
			"touching dev's primary volumes. Destination is always dev. Tear the\n" +
			"sandbox down afterwards with 'restore verify destroy'.\n" +
			"An optional [snapshot] positional pins the restic snapshot (exact ID\n" +
			"or unambiguous prefix); omit it to restore the latest.\n" +
			"The global --env/-e flag is disabled here: the source is --from and\n" +
			"the destination is fixed to dev.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := root.rejectEnvFlag(); err != nil {
				return err
			}
			cfg, err := app.VerifyConfig(verifyFromEnv, args)
			if err != nil {
				return err
			}
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.RunRestore(cmd.Context(), root.session(paths), cfg, app.NewRestoreService)
		},
	}

	destroy := &cobra.Command{
		Use:   "destroy",
		Short: "Destroy the dev _restored verification volumes and stack",
		Long: "Stop the dev verification stack and delete ONLY volumes ending in\n" +
			"_restored (the secondary volumes 'restore verify' creates). dev's primary\n" +
			"volumes are never destroyed by this command.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := root.rejectEnvFlag(); err != nil {
				return err
			}
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.RunRestoreDestroy(cmd.Context(), root.session(paths), app.NewRestoreService)
		},
	}
	verify.AddCommand(destroy)

	verify.Flags().StringVar(&verifyFromEnv, "from", "", "source environment whose backup is verified (required)")
	_ = verify.MarkFlagRequired("from")

	cmd.AddCommand(verify)

	return cmd
}

// rejectEnvFlag disables --env/-e for 'restore verify': source is --from,
// destination is fixed to dev's _restored volumes.
func (c *RootCommand) rejectEnvFlag() error {
	if c.envExplicit() {
		return errors.New("--env/-e and DOMUS_ENV are disabled for 'restore verify' and 'restore verify destroy'; use --from (destination is always dev's _restored volumes)")
	}
	return nil
}
