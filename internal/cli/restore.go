package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/akalule-cloud/internal/backup"
	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/file"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/dazedword/akalule-cloud/internal/ui"
	"github.com/docker/go-units"
	"github.com/spf13/cobra"
)

// errRestoreAborted is returned when the user declines any restore gate.
var errRestoreAborted = errors.New("restore aborted")

// restoreService is the CLI's view of the restore engine: the four
// operations the command orchestrates.
type restoreService interface {
	Plan(ctx context.Context, cfg backup.RestoreConfig) (*backup.RestorePlan, error)
	Restore(ctx context.Context, cfg backup.RestoreConfig) (*config.Deployment, error)
	PlanDestroy(ctx context.Context, suffix backup.VolumeSuffix) (*backup.DestroyTarget, error)
	Destroy(ctx context.Context, suffix backup.VolumeSuffix) ([]string, error)
}

// newRestoreService wires the restore engine to the real docker daemon.
// runRestore/runRestoreDestroy take it as a parameter, so tests pass a stub
// constructor without touching global state.
func newRestoreService(paths project.Paths) (restoreService, error) {
	runner := &command.Manager{Dir: paths.ProjectRoot}
	cm, err := compose.NewManager(paths.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to create compose manager: %w", err)
	}
	return backup.NewRestoreService(runner, env.NewLoader(runner, paths.ProjectRoot), cm,
		file.NewFileManager(), paths.ProjectRoot), nil
}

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
			cfg, err := restoreConfig(root.envName(), args)
			if err != nil {
				return err
			}
			return runRestore(cmd.Context(), root, cfg, newRestoreService)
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
			cfg, err := verifyConfig(verifyFromEnv, args)
			if err != nil {
				return err
			}
			return runRestore(cmd.Context(), root, cfg, newRestoreService)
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
			return runRestoreDestroy(cmd.Context(), root, backup.VolumeSuffixRestored, newRestoreService)
		},
	}
	verify.AddCommand(destroy)

	verify.Flags().StringVar(&verifyFromEnv, "from", "", "source environment whose backup is verified (required)")
	_ = verify.MarkFlagRequired("from")

	cmd.AddCommand(verify)

	return cmd
}

// restoreConfig assembles the env-local primary-volume restore contract: the
// environment resolved from --env/-e is BOTH the backup source and the restore
// destination — each env restores only its own data. The optional positional
// argument pins a snapshot ID.
func restoreConfig(envName string, snapshotArgs []string) (backup.RestoreConfig, error) {
	cfg := backup.RestoreConfig{
		Source:      env.SourceBackblaze,
		From:        env.EnvName(envName),
		Destination: env.EnvName(envName),
	}
	if len(snapshotArgs) > 0 {
		cfg.SnapshotID = snapshotArgs[0]
	}
	if err := cfg.Validate(); err != nil {
		return backup.RestoreConfig{}, err
	}
	return cfg, nil
}

// verifyConfig assembles the dev-only verification contract: the
// _restored suffix and the dev destination are chosen by the command, never
// taken from the user, so a wrong-mode restore cannot be requested here.
func verifyConfig(from string, snapshotArgs []string) (backup.RestoreConfig, error) {
	cfg := backup.RestoreConfig{
		Source:       env.SourceBackblaze,
		From:         env.EnvName(from),
		Destination:  env.EnvDev,
		VolumeSuffix: backup.VolumeSuffixRestored,
	}
	if len(snapshotArgs) > 0 {
		cfg.SnapshotID = snapshotArgs[0]
	}
	if err := cfg.Validate(); err != nil {
		return backup.RestoreConfig{}, err
	}
	return cfg, nil
}

// runRestore drives the restore orchestration: plan against the real host,
// render it, run the confirmation checks, then restore exactly the
// snapshot the user confirmed. newService builds the engine
func runRestore(ctx context.Context, root *RootCommand, cfg backup.RestoreConfig,
	newService func(project.Paths) (restoreService, error),
) error {
	paths, err := root.requireProject()
	if err != nil {
		return err
	}

	rs, err := newService(paths)
	if err != nil {
		return err
	}

	// Snapshot resolution contacts the remote backup repo and can take a
	// few seconds — say so before the silence, not after.
	root.render.Step(fmt.Sprintf("Starting backup restore process (%s → %s): fetching snapshots from %s's backup...",
		cfg.From, cfg.Destination, cfg.From))

	plan, err := rs.Plan(ctx, cfg)
	if err != nil {
		return err
	}

	renderRestorePlan(root.render, plan)
	if err := confirmRestorePlan(root.render, plan); err != nil {
		return err
	}

	// Restore exactly the snapshot the user just confirmed.
	cfg.SnapshotID = plan.Snapshot.ID
	destination, err := rs.Restore(ctx, cfg)
	if err != nil {
		return err
	}

	// The restored stack comes up as the destination, so print the
	// destination's access summary — reusing deploy's presenter so restore
	// never restates the URL list.
	renderAccessInfo(root.render, destination)
	return nil
}

// runRestoreDestroy deletes only the secondary volumes. The suffix comes from the command path (always
// _restored), never from the user, and the engine refuses the primary suffix
// outright, so live dev volumes can never be targeted here.
func runRestoreDestroy(ctx context.Context, root *RootCommand, suffix backup.VolumeSuffix,
	newService func(project.Paths) (restoreService, error),
) error {
	paths, err := root.requireProject()
	if err != nil {
		return err
	}
	rs, err := newService(paths)
	if err != nil {
		return err
	}

	target, err := rs.PlanDestroy(ctx, suffix)
	if err != nil {
		return err
	}

	if len(target.Volumes) == 0 {
		root.render.Warn(fmt.Sprintf("No _%s volumes on docker host %q (project %q, stack %s) — nothing to destroy",
			suffix, target.DockerHost, target.Project, target.Stack))
		return nil
	}

	renderDestroyPlan(root.render, target)
	if err := confirmDestroy(root.render, target); err != nil {
		return err
	}

	removed, err := rs.Destroy(ctx, suffix)
	if err != nil {
		return err
	}
	root.render.Success(fmt.Sprintf("Destroyed %d restore volume(s)", len(removed)))
	for _, name := range removed {
		root.render.Note(name)
	}
	return nil
}

// rejectEnvFlag disables the global --env/-e flag (and its AKALULE_ENV
// binding) for 'restore verify' and 'restore verify destroy': the sandbox's
// source is --from and its destination is fixed to dev's _restored volumes,
// so a global env must never steer either. One predicate with the rest of
// the CLI: root.envExplicit defines "was the env named by the caller?".
func (c *RootCommand) rejectEnvFlag() error {
	if c.envExplicit() {
		return errors.New("--env/-e and AKALULE_ENV are disabled for 'restore verify' and 'restore verify destroy'; use --from (destination is always dev's _restored volumes)")
	}
	return nil
}

// renderRestorePlan renders the plan the restore engine resolved against
// the real host: where it runs, which snapshot, which volumes at stake.
func renderRestorePlan(r ui.Renderer, plan *backup.RestorePlan) {
	r.Header(fmt.Sprintf("Restore plan: %s → %s", plan.Source, plan.Destination))
	r.Note(fmt.Sprintf("Where: docker host %q · stack: %s · project: %s", plan.DockerHost, plan.Destination, plan.Project))

	snapshot := fmt.Sprintf("snapshot %s (%s)", plan.Snapshot.ShortID(), plan.Snapshot.Time)
	if plan.Snapshot.Size != "" {
		snapshot += ", size " + plan.Snapshot.Size
	}
	r.Step(snapshot)

	mode := fmt.Sprintf("Target volumes carry the _%s suffix; %s's primary volumes stay untouched.", plan.VolumeSuffix, plan.Destination)
	if plan.VolumeSuffix.IsPrimary() {
		mode = fmt.Sprintf("Target volumes are %s's PRIMARY VOLUMES — %s's current data will be replaced.", plan.Destination, plan.Destination)
	}
	r.Note(mode)

	r.Table(ui.Table{
		Headers:   []string{"Destination volume", "On disk", "Status"},
		Rows:      volumeRows(plan.Volumes, "exists, WILL BE OVERWRITTEN"),
		StatusCol: ui.NoStatusCol,
	})
}

// confirmRestorePlan runs the restore gates: a yes/no, a typed source
// environment, and — when the destination's primary volumes are the target —
// a typed overwrite acknowledgement.
func confirmRestorePlan(r ui.Renderer, plan *backup.RestorePlan) error {
	r.Warn("The destination stack is stopped first; every destination volume below is WIPED and refilled from the snapshot.")
	if plan.VolumeSuffix.IsPrimary() {
		r.Warn(fmt.Sprintf("Restoring into the PRIMARY volumes: this destroys %s's current data, not a copy of it.", plan.Destination))
	}

	if err := confirmYesNo(r, "Proceed with restore? [y/N] "); err != nil {
		return err
	}

	source := plan.Source.String()
	if err := confirmTyped(r, fmt.Sprintf("Type the source environment (%s) to confirm: ", source), source); err != nil {
		return err
	}

	if plan.VolumeSuffix.IsPrimary() {
		dest := plan.Destination.String()
		return confirmTyped(r, fmt.Sprintf("Type 'overwrite %s' to confirm wiping the primary volumes: ", dest), "overwrite "+dest)
	}
	return nil
}

// renderDestroyPlan shows exactly which suffixed volumes the destroy will
// delete from which daemon.
func renderDestroyPlan(r ui.Renderer, target *backup.DestroyTarget) {
	r.Header(fmt.Sprintf("Destroy plan: %d volumes with suffix _%s", len(target.Volumes), target.Suffix))
	r.Warn(fmt.Sprintf("Where: docker host %q · stack: %s · project: %s", target.DockerHost, target.Stack, target.Project))
	r.Warn("These volumes are deleted permanently and cannot be recovered.")
	r.Note("Only suffixed volumes are listed; default (unsuffixed) volumes are never targeted.")

	r.Table(ui.Table{
		Headers:   []string{"Volume", "On disk", "Status"},
		Rows:      volumeRows(target.Volumes, "exists, WILL BE DELETED"),
		StatusCol: ui.NoStatusCol,
	})
}

// confirmDestroy runs the two destroy gates: yes/no plus the typed
// "destroy" keyword.
func confirmDestroy(r ui.Renderer, target *backup.DestroyTarget) error {
	if err := confirmYesNo(r, fmt.Sprintf("Destroy %d restore volume(s) on docker host %q? This cannot be undone. [y/N] ",
		len(target.Volumes), target.DockerHost)); err != nil {
		return err
	}
	return confirmTyped(r, "Type 'destroy' to confirm: ", "destroy")
}

// confirmYesNo and confirmTyped are the two confirmation gates. Declining
// either one aborts the operation with errRestoreAborted before any
// daemon work runs.
func confirmYesNo(r ui.Renderer, prompt string) error {
	ok, err := r.ConfirmYesNo(prompt)
	if err != nil {
		return err
	}
	if !ok {
		return errRestoreAborted
	}
	return nil
}

func confirmTyped(r ui.Renderer, prompt, expected string) error {
	ok, err := r.ConfirmText(prompt, expected)
	if err != nil {
		return err
	}
	if !ok {
		return errRestoreAborted
	}
	return nil
}

func volumeRows(states []backup.VolumeState, existsStatus string) [][]string {
	rows := make([][]string, 0, len(states))
	for _, v := range states {
		size := "—"
		status := "new, will be created"
		if v.Exists {
			size = units.BytesSize(float64(v.UsedBytes))
			status = existsStatus
		}
		rows = append(rows, []string{v.Name, size, status})
	}
	return rows
}
