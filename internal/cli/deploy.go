package cli

import (
	"github.com/dazedword/domus/internal/app"
	"github.com/spf13/cobra"
)

// newDeployCommand assembles the deploy group: one builder per verb,
// flags + one app call. Bodies and gates live in internal/app.
func newDeployCommand(root *RootCommand) *cobra.Command {
	cmd := groupCmd("deploy", "Deploy and manage Domus environments")
	cmd.AddCommand(
		newDeployUpCommand(root),
		newDeployDownCommand(root),
		newDeployDestroyCommand(root),
		newDeployLogsCommand(root),
		newDeployHealthCommand(root),
		newDeployPsCommand(root),
		newDeployShellCommand(root),
		newDeployRestartCommand(root),
		newDeployValidateCommand(root),
		newDeploySetupCommand(root),
		newDeployBootstrapCommand(root),
		newOtelCommand(root),
	)
	return cmd
}

func newDeployUpCommand(root *RootCommand) *cobra.Command {
	var upForce, upNoWait bool
	up := &cobra.Command{
		Use:   "up",
		Short: "Build/pull images and start the environment (local or remote)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.projectPaths()
			if err != nil {
				return err
			}
			_, err = app.DeployUp(cmd.Context(), root.session(paths), root.envName(), app.DeployUpOptions{
				Wait: !upNoWait, Force: upForce,
			})
			return err
		},
	}
	addForceFlag(up, &upForce, "skip the protected-environment confirmation")
	up.Flags().BoolVar(&upNoWait, "no-wait", false, "return after compose up without polling for healthy containers")
	return up
}

func newDeployDownCommand(root *RootCommand) *cobra.Command {
	var downForce bool
	down := &cobra.Command{
		Use:   "down",
		Short: "Stop all services, preserving data",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.DeployDown(cmd.Context(), root.session(paths), root.envName(), downForce)
		},
	}
	addForceFlag(down, &downForce, "skip the protected-environment confirmation")
	return down
}

func newDeployDestroyCommand(root *RootCommand) *cobra.Command {
	var destroyForce bool
	destroy := &cobra.Command{
		Use:   "destroy",
		Short: "Stop and remove all services and data",
		Long: "Stop and remove all services AND permanently delete the environment's\n" +
			"data volumes. Every environment is gated, including dev: the prompt\n" +
			"requires typing the word 'destroy'. --force/-y skips that too and\n" +
			"deletes immediately — use it only where the data is disposable or a\n" +
			"verified backup exists ('domus backup verify').",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.DeployDestroy(cmd.Context(), root.session(paths), root.envName(), destroyForce)
		},
	}
	addForceFlag(destroy, &destroyForce, "skip the typed-word confirmation and delete immediately (data loss is irreversible)")
	return destroy
}

func newDeployLogsCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "logs [service]",
		Short: "Follow logs for a service or all services",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Logs(cmd.Context(), root.envName(), firstArg(args))
		},
	}
}

func newDeployHealthCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "health",
		Short: "Check the health status of all services (exits non-zero when not running)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.Health(cmd.Context(), root.session(paths), root.envName())
		},
	}
}

func newDeployPsCommand(root *RootCommand) *cobra.Command {
	var psRaw bool
	ps := &cobra.Command{
		Use:   "ps",
		Short: "Show the status of all services",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.DeployPs(cmd.Context(), root.session(paths), root.envName(), psRaw)
		},
	}
	ps.Flags().BoolVar(&psRaw, "raw", false, "stream unmediated 'docker compose ps' output (local or over SSH) instead of the parsed table")
	return ps
}

func newDeployShellCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "shell [service]",
		Short: "Open an interactive shell in a service container",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Shell(cmd.Context(), root.envName(), firstArg(args))
		},
	}
}

func newDeployRestartCommand(root *RootCommand) *cobra.Command {
	var restartForce bool
	restart := &cobra.Command{
		Use:   "restart",
		Short: "Restart all services",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.DeployRestart(cmd.Context(), root.session(paths), root.envName(), restartForce)
		},
	}
	addForceFlag(restart, &restartForce, "skip the protected-environment confirmation")
	return restart
}

func newDeployValidateCommand(root *RootCommand) *cobra.Command {
	return &cobra.Command{
		Use:   "validate",
		Short: "Validate the docker-compose configuration",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Validate(cmd.Context(), root.envName())
		},
	}
}

func newDeploySetupCommand(root *RootCommand) *cobra.Command {
	// setup scaffolds before the stack exists; bootstrap is after (see
	// bootstrap's help). This command owns the scaffolding side.
	return &cobra.Command{
		Use:   "setup",
		Short: "Scaffold a new environment (directories, age keys, templates)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Explicit means -e/--env OR DOMUS_ENV, same as everywhere.
			if !root.envExplicit() {
				return errEnvRequired
			}
			paths, err := root.projectPaths()
			if err != nil {
				return err
			}
			sess := root.session(paths)
			res, err := app.EnvSetup(cmd.Context(), sess, root.envName())
			if err != nil {
				return err
			}
			// The receipt VERIFIES against the derived checklist; it
			// never asserts success.
			app.SetupReceipt(cmd.Context(), sess, res)
			return nil
		},
	}
}

func newDeployBootstrapCommand(root *RootCommand) *cobra.Command {
	var bootstrapStep string
	var bootstrapCheck bool
	var bootstrapYes bool
	var bootstrapForce bool
	bootstrap := &cobra.Command{
		Use:   "bootstrap",
		Short: "First-startup app initialization for a running stack (setup is before; bootstrap is after)",
		Long: "A healthy `deploy up` leaves the stack started but not usable: the directory must be\n" +
			"seeded, the backup repository created, the photos admin signed up, and the mail promise\n" +
			"unproven. This registry lists those steps in order and automates the mechanical ones —\n" +
			"every Run is create-if-not-exists, so re-running converges and never rewrites state.\n" +
			"The stage is onboarding-scoped: `deploy up` never invokes it, and on a settled stack\n" +
			"probes read done and a run converges nothing. Guidance steps (SSO portals, restore\n" +
			"proofs) stay human rows until their probes exist.\n" +
			"--check prints the same table for scripts; guidance-only rows never fail it\n" +
			"(no verdict exists to fail on). --step narrows to one step. --yes runs the open\n" +
			"automatable steps without the offer; protected environments still gate --yes.\n" +
			"Passwords are asked once and never stored.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, err := root.requireProject()
			if err != nil {
				return err
			}
			return app.Bootstrap(cmd.Context(), root.session(paths), root.envName(), app.BootstrapOptions{
				Step: bootstrapStep, Check: bootstrapCheck,
				Run: bootstrapYes, Force: bootstrapForce,
			})
		},
	}
	bootstrap.Flags().StringVar(&bootstrapStep, "step", "", "limit the table to one step id")
	bootstrap.Flags().BoolVar(&bootstrapCheck, "check", false, "print the table only — no offers (CI-safe; guidance never fails)")
	bootstrap.Flags().BoolVar(&bootstrapYes, "yes", false, "run every open automatable step without the offer (gates stay interactive)")
	addForceFlag(bootstrap, &bootstrapForce, "skip the protected-environment confirmation")
	return bootstrap
}

// newOtelCommand builds the OTEL stack group: shared transport, separate
// lifecycle.
func newOtelCommand(root *RootCommand) *cobra.Command {
	otel := groupCmd("otel", "Manage the observability (OTEL) stack")

	otelUp := &cobra.Command{
		Use:   "up",
		Short: "Start the OTEL stack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Otel().Up(cmd.Context(), root.envName())
		},
	}

	otelDown := &cobra.Command{
		Use:   "down",
		Short: "Stop the OTEL stack",
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Otel().Down(cmd.Context(), root.envName())
		},
	}

	otelLogs := &cobra.Command{
		Use:   "logs [service]",
		Short: "Follow OTEL stack logs (default: grafana)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			return svc.Otel().Logs(cmd.Context(), root.envName(), firstArg(args))
		},
	}

	otel.AddCommand(otelUp, otelDown, otelLogs)
	return otel
}
