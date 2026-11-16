package cli

import (
	"context"
	"fmt"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui"
	"github.com/spf13/cobra"
)

// renderBootstrapTable prints the step registry — STATE, STEP,
// GUIDANCE — the deliverable of the bootstrap command: the human
// checklist for a stack that is up but not yet usable. stepID narrows to
// a single step ("" = all). Returns the registry's automatable count and
// how many rows matched the filter.
func renderBootstrapTable(ctx context.Context, r ui.Renderer, envName, stepID string) (automatable, matched int, err error) {
	registered := deploy.Steps()
	for _, s := range registered {
		if s.Auto {
			automatable++
		}
	}

	var shown []deploy.Step
	for _, s := range registered {
		if stepID != "" && s.ID != stepID {
			continue
		}
		shown = append(shown, s)
	}
	if stepID != "" && len(shown) == 0 {
		return automatable, 0, fmt.Errorf("unknown bootstrap step %q — see 'domus deploy bootstrap --check -e %s'", stepID, envName)
	}

	r.Blank()
	r.Header(fmt.Sprintf("Bootstrap: %s — %d first-startup steps (%d automatable in this build)",
		envName, len(registered), automatable))

	rows := make([][]string, 0, len(shown))
	for _, s := range shown {
		// Phase 0: no probe exists, so classification cannot fail;
		// StepDeps will carry access URLs and the vault once probes land.
		status, err := s.Status(ctx, deploy.StepDeps{EnvName: envName})
		if err != nil {
			r.Warn(fmt.Sprintf("%s: probe failed — %v", s.ID, err))
			continue
		}
		rows = append(rows, []string{status.String(), s.Service + "/" + s.ID + " — " + s.Title, s.Guidance})
	}
	r.Table(ui.Table{
		Headers:   []string{"STATE", "STEP", "GUIDANCE"},
		Rows:      rows,
		StatusCol: 0,
	})
	return automatable, len(shown), nil
}

// performDeployUp is `domus deploy up`'s body AND the walk's Deployment
// action — one place where the service wiring, the protected-environment
// gate, the run and its receipt meet. completed=false reports a declined
// risk gate (approve has already rendered its own note) with no error:
// the command ends softly, the walk converts to onboard.ErrDeclined.
// The walk always passes force=false: --yes accepts its offers and never
// swallows a gate.
func performDeployUp(ctx context.Context, root *RootCommand, paths project.Paths, envName string, wait, force bool) (completed bool, err error) {
	svc := deploy.NewService(paths, root.progress(), root.streams())
	svc.PreferLocal = root.cfg.GetBool("local")
	root.warnStaleScaffold(svc.Paths)

	cfg, err := svc.ConfigFor(envName)
	if err != nil {
		return false, err
	}
	ok, err := root.approve(upRisk(envName, cfg, deploy.UsesRemote(cfg, svc.PreferLocal)), force)
	if err != nil || !ok {
		return false, err
	}
	res, err := svc.Up(ctx, envName, wait)
	if err != nil {
		return false, err
	}
	RenderDeployOutcome(root.render, res)
	return true, nil
}

// performEnvSetup scaffolds one environment's keys and vault — the body
// of `domus deploy setup` and of the walk's Keys action alike. The
// command keeps the verification receipt to itself: the walk renders the
// same checklist at its own rhythm.
func performEnvSetup(ctx context.Context, root *RootCommand, paths project.Paths, envName string) (*deploy.SetupResult, error) {
	svc := deploy.NewSetupService(paths, root.progress(), root.streams())
	root.warnStaleScaffold(paths)
	return svc.Setup(ctx, envName)
}

// newDeployCommand assembles the deploy group from one builder per verb
// (the pattern newOtelCommand established): each command's flags, risk
// gate and body read as one small unit, and the assembly here is a
// table of names, nothing more.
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
			_, err = performDeployUp(cmd.Context(), root, paths, root.envName(), !upNoWait, upForce)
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
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			envName := root.envName()
			cfg, err := svc.ConfigFor(envName)
			if err != nil {
				return err
			}
			ok, err := root.approve(downRisk(envName, cfg), downForce)
			if err != nil || !ok {
				return err
			}
			return svc.Down(cmd.Context(), envName)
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			envName := root.envName()
			cfg, err := svc.ConfigFor(envName)
			if err != nil {
				return err
			}
			r := destroyRisk(envName, cfg)
			root.render.Warn("This will delete all " + envName + " data!")
			if destroyForce {
				root.renderRiskDetails(r)
				return svc.Destroy(cmd.Context(), envName)
			}
			ok, err := root.approve(r, false)
			if err != nil || !ok {
				return err
			}
			return svc.Destroy(cmd.Context(), envName)
		},
	}
	addForceFlag(destroy, &destroyForce, "skip the confirmation prompt")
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
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			envName := root.envName()
			res, err := svc.Health(cmd.Context(), envName)
			if err != nil {
				return err
			}
			// Local and remote render identically: the remote listing
			// dials the daemon through the same SSH transport Ps uses.
			renderContainers(root.render, res.Containers)
			renderHealth(root.render, res.Health, envName)
			// Like `env generate --check`, the verdict doubles as the
			// exit code: scripts and CI can gate on health directly.
			if res.Health.Status != compose.HealthRunning {
				return fmt.Errorf("environment %s is %s", envName, res.Health.Status)
			}
			return nil
		},
	}
}

func newDeployPsCommand(root *RootCommand) *cobra.Command {
	var psRaw bool
	ps := &cobra.Command{
		Use:   "ps",
		Short: "Show the status of all services",
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			if psRaw {
				// The escape hatch: docker's own words, unparsed.
				return svc.RawPs(cmd.Context(), root.envName())
			}
			res, err := svc.Ps(cmd.Context(), root.envName())
			if err != nil {
				return err
			}
			renderContainers(root.render, res.Containers)
			return nil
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
			svc, err := root.deployService()
			if err != nil {
				return err
			}
			envName := root.envName()
			cfg, err := svc.ConfigFor(envName)
			if err != nil {
				return err
			}
			ok, err := root.approve(restartRisk(envName, cfg), restartForce)
			if err != nil || !ok {
				return err
			}
			return svc.Restart(cmd.Context(), envName)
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
	// The line the two words risk blurring — setup scaffolds files
	// before the stack exists; bootstrap initializes app state after the
	// stack is up — is stated in bootstrap's help; this command owns the
	// scaffolding side.
	return &cobra.Command{
		Use:   "setup",
		Short: "Scaffold a new environment (directories, age keys, templates)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Explicit means the -e/--env flag OR DOMUS_ENV — the same
			// contract envName applies everywhere else, so an operator who
			// pins the env var is not failed for "not typing it".
			if !root.envExplicit() {
				return errEnvRequired
			}
			paths, err := root.projectPaths()
			if err != nil {
				return err
			}
			res, err := performEnvSetup(cmd.Context(), root, paths, root.envName())
			if err != nil {
				return err
			}

			// The old static "Next steps" block asserted success; the
			// shared checklist VERIFIES it — an operator who never fills
			// DESEC_TOKEN sees the open secrets row immediately, with the
			// command that would surface it.
			root.render.Blank()
			root.render.Success("Environment setup complete for " + res.EnvName)
			root.render.Note("Verified against the files this run wrote:")
			rep := root.stageResolver(paths, true).Check(cmd.Context())
			renderChecklist(root.render, rep.ForEnv(res.EnvName))
			root.render.Blank()
			root.render.Note("Continue: domus onboard -e " + res.EnvName)
			return nil
		},
	}
}

func newDeployBootstrapCommand(root *RootCommand) *cobra.Command {
	var bootstrapStep string
	var bootstrapCheck bool
	bootstrap := &cobra.Command{
		Use:   "bootstrap",
		Short: "First-startup app initialization for a running stack (setup is before; bootstrap is after)",
		Long: "A healthy `deploy up` leaves the stack started but not usable: directory admins\n" +
			"must set passwords, object stores need their first account, workspaces and\n" +
			"backup repositories must be created, and the mail promise is unproven. This\n" +
			"registry lists those steps in order, with exact entry points and vault keys.\n" +
			"Phase 0 ships them as guidance — none are automatable yet, and that honest\n" +
			"state is what the onboarding checklist shows; as automation lands, steps flip\n" +
			"to open/done here and in domus status without anything else changing.\n" +
			"--check prints the same table for scripts; guidance-only steps never fail it\n" +
			"(no verdict exists to fail on). --step narrows to one step.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := root.requireProject(); err != nil {
				return err
			}
			envName := root.envName()

			automatable, matched, err := renderBootstrapTable(cmd.Context(), root.render, envName, bootstrapStep)
			if err != nil {
				return err
			}
			if bootstrapCheck || matched == 0 {
				return nil
			}
			if automatable == 0 {
				root.render.Note("No steps are automatable yet — the table above is the checklist.")
				return nil
			}
			// The invariant, enforced by code rather than comment: a step
			// flips Auto only in the same change that lands its runner.
			// Until such a change exists this line is unreachable, and
			// when one exists this error is the bug report it replaces.
			return fmt.Errorf("%d bootstrap step(s) report Auto without a wired runner — bug in this domus build", automatable)
		},
	}
	bootstrap.Flags().StringVar(&bootstrapStep, "step", "", "limit the table to one step id")
	bootstrap.Flags().BoolVar(&bootstrapCheck, "check", false, "print the table only — no offers (CI-safe; guidance never fails)")
	return bootstrap
}

// newOtelCommand builds the observability-stack subcommand group. The OTEL
// stack shares the deploy service's transport but is a separate lifecycle
// concern, so it owns its own group builder.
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
