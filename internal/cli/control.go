package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

func newControlCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("control", "Prepare and verify the control node (this machine) for the project")
	cmd.Long = "The control node is where the CLI runs: it seals vaults (sops + age),\n" +
		"provisions the target, and ships files (git, rsync). These\n" +
		"commands manage that toolchain through mise, against the pins in the\n" +
		"project's generated mise.toml (single source of truth)."
	cmd.AddCommand(
		newControlCheckCommand(root),
		newControlInstallCommand(root),
		newControlUninstallCommand(root),
	)
	return cmd
}

func newControlCheckCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Verify control node tooling.",
		Long: "Verify control node tooling against the project's generated mise.toml.\n" +
			"Managed tools resolve mise first, then the system PATH; a native\n" +
			"copy is reported as a shadow.\n" +
			"Warnings exit 0; missing tools or a missing mise.toml exit 1.\n",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.ControlCheck(cmd.Context(), root.session(paths))
		},
	}
}

func newControlInstallCommand(root *RootCommand) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the project's pinned control node toolchain via mise",
		Long:  "Install the project's pinned control node toolchain via mise",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.ControlInstall(cmd.Context(), root.session(paths), force)
		},
	}
	addForceFlag(cmd, &force, "reinstall pinned versions even when already present (mise-owned tools only)")
	return cmd
}

func newControlUninstallCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the mise toolchain this project pins (leaving system tools untouched).",
		Long:  "Remove the mise toolchain this project pins (leaving system tools untouched).",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.ControlUninstall(cmd.Context(), root.session(paths))
		},
	}
}
