package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/backup"
	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
)

// errRestoreAborted is returned when the user declines any restore gate.
var errRestoreAborted = errors.New("restore aborted")

// RestoreService is the workflow's view of the restore engine; tests
// inject a stub via the constructor parameter every restore flow takes.
type RestoreService interface {
	Plan(ctx context.Context, cfg backup.RestoreConfig) (*backup.RestorePlan, error)
	Restore(ctx context.Context, cfg backup.RestoreConfig) (*config.Deployment, error)
	PlanDestroy(ctx context.Context, suffix backup.VolumeSuffix) (*backup.DestroyTarget, error)
	Destroy(ctx context.Context, suffix backup.VolumeSuffix) ([]string, error)
}

// NewRestoreService wires the restore engine to the real docker daemon.
func NewRestoreService(paths project.Paths) (RestoreService, error) {
	runner := &command.Manager{Dir: paths.ProjectRoot}
	cm, err := compose.NewManager(paths.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("failed to create compose manager: %w", err)
	}
	return backup.NewRestoreService(runner, env.NewLoader(runner, paths.ProjectRoot), cm,
		file.NewFileManager(), paths.ProjectRoot), nil
}

// BackupRun drives one environment's restic backup, on the remote docker
// host when the environment has one.
func BackupRun(ctx context.Context, s *Session, envName string) error {
	cfg, err := (&config.Manager{}).GetConfig(envName, s.Paths.ProjectFile)
	if err != nil {
		return err
	}

	s.UI.Step("Running Backup: " + envName)

	var bs *backup.BackupService
	if cfg.RemoteHost != "" {
		target := command.RemoteTarget{User: cfg.RemoteUser, Host: cfg.RemoteHost}
		s.UI.Step(fmt.Sprintf("Connecting to remote machine (%s)", target))
		cm, cmErr := compose.NewManagerWithHost(s.Paths.ProjectRoot, target.DockerHost())
		if cmErr != nil {
			return fmt.Errorf("failed to create compose manager: %w", cmErr)
		}
		bs, err = backup.NewBackupService(s.Paths.ProjectRoot, backup.WithComposeManager(cm))
	} else {
		bs, err = backup.NewBackupService(s.Paths.ProjectRoot)
	}
	if err != nil {
		return err
	}

	output, err := bs.Run(ctx, env.EnvName(envName))
	if err != nil {
		return err
	}
	if output != "" {
		_, _ = fmt.Fprint(s.Streams.Out(), output)
	}

	s.UI.Success("Backup completed: " + envName)
	return nil
}

// BackupList prints the environment's snapshot list.
func BackupList(ctx context.Context, s *Session, envName string) error {
	s.UI.Step("Listing Backup Snapshots: " + envName)

	bs, err := backup.NewBackupService(s.Paths.ProjectRoot)
	if err != nil {
		return err
	}
	output, err := bs.List(ctx, env.EnvName(envName))
	if err != nil {
		return err
	}
	if output != "" {
		_, _ = fmt.Fprint(s.Streams.Out(), output)
	}

	s.UI.Success("Snapshot list complete: " + envName)
	return nil
}

// BackupVerify checks backup integrity (restic check + snapshot listing).
func BackupVerify(ctx context.Context, s *Session, envName string) error {
	s.UI.Step("Verifying Backup Integrity: " + envName)

	bs, err := backup.NewBackupService(s.Paths.ProjectRoot)
	if err != nil {
		return err
	}
	output, err := bs.Verify(ctx, env.EnvName(envName))
	if err != nil {
		return err
	}
	if output != "" {
		_, _ = fmt.Fprint(s.Streams.Out(), output)
	}

	s.UI.Success("Backup verification complete: " + envName)
	return nil
}

// RestoreConfig assembles the env-local primary-volume contract: -e names
// BOTH source and destination — each env restores only its own data.
func RestoreConfig(envName string, snapshotArgs []string) (backup.RestoreConfig, error) {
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

// VerifyConfig assembles the dev-only sandbox contract: destination and
// _restored suffix are chosen here, never taken from the user.
func VerifyConfig(from string, snapshotArgs []string) (backup.RestoreConfig, error) {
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

// RunRestore plans against the real host, renders the plan, runs the
// gates, then restores exactly the confirmed snapshot.
func RunRestore(ctx context.Context, s *Session, cfg backup.RestoreConfig,
	newService func(project.Paths) (RestoreService, error),
) error {
	rs, err := newService(s.Paths)
	if err != nil {
		return err
	}

	// Snapshot resolution can take seconds: narrate before the silence.
	s.UI.Step(fmt.Sprintf("Starting backup restore process (%s → %s): fetching snapshots from %s's backup...",
		cfg.From, cfg.Destination, cfg.From))

	plan, err := rs.Plan(ctx, cfg)
	if err != nil {
		return err
	}

	s.UI.ShowRestorePlan(plan)
	if err := confirmRestorePlan(s.UI, plan); err != nil {
		return err
	}

	// Restore exactly the snapshot the user just confirmed.
	cfg.SnapshotID = plan.Snapshot.ID
	destination, err := rs.Restore(ctx, cfg)
	if err != nil {
		return err
	}

	// The stack comes up as the destination: reuse its access summary.
	s.UI.ShowAccess(destination)
	return nil
}

// RunRestoreDestroy deletes only the _restored volumes; the suffix is
// fixed here and the engine refuses primary outright.
func RunRestoreDestroy(ctx context.Context, s *Session,
	newService func(project.Paths) (RestoreService, error),
) error {
	const suffix = backup.VolumeSuffixRestored
	rs, err := newService(s.Paths)
	if err != nil {
		return err
	}

	target, err := rs.PlanDestroy(ctx, suffix)
	if err != nil {
		return err
	}

	if len(target.Volumes) == 0 {
		s.UI.Warn(fmt.Sprintf("No _%s volumes on docker host %q (project %q, stack %s) — nothing to destroy",
			suffix, target.DockerHost, target.Project, target.Stack))
		return nil
	}

	s.UI.ShowDestroyPlan(target)
	if err := confirmDestroy(s.UI, target); err != nil {
		return err
	}

	removed, err := rs.Destroy(ctx, suffix)
	if err != nil {
		return err
	}
	s.UI.Success(fmt.Sprintf("Destroyed %d restore volume(s)", len(removed)))
	for _, name := range removed {
		s.UI.Note(name)
	}
	return nil
}

// confirmRestorePlan: yes/no, typed source env, plus a typed overwrite
// acknowledgement when primary volumes are at stake.
func confirmRestorePlan(ui UI, plan *backup.RestorePlan) error {
	ui.Warn("The destination stack is stopped first; every destination volume below is WIPED and refilled from the snapshot.")
	if plan.VolumeSuffix.IsPrimary() {
		ui.Warn(fmt.Sprintf("Restoring into the PRIMARY volumes: this destroys %s's current data, not a copy of it.", plan.Destination))
	}

	if err := confirmYesNo(ui, "Proceed with restore? [y/N] "); err != nil {
		return err
	}

	source := plan.Source.String()
	if err := confirmTyped(ui, fmt.Sprintf("Type the source environment (%s) to confirm: ", source), source); err != nil {
		return err
	}

	if plan.VolumeSuffix.IsPrimary() {
		dest := plan.Destination.String()
		return confirmTyped(ui, fmt.Sprintf("Type 'overwrite %s' to confirm wiping the primary volumes: ", dest), "overwrite "+dest)
	}
	return nil
}

// confirmDestroy runs the two destroy gates: yes/no plus the typed
// "destroy" keyword.
func confirmDestroy(ui UI, target *backup.DestroyTarget) error {
	if err := confirmYesNo(ui, fmt.Sprintf("Destroy %d restore volume(s) on docker host %q? This cannot be undone. [y/N] ",
		len(target.Volumes), target.DockerHost)); err != nil {
		return err
	}
	return confirmTyped(ui, "Type 'destroy' to confirm: ", "destroy")
}

// confirmYesNo/confirmTyped: declining either aborts with
// errRestoreAborted before any daemon work.
func confirmYesNo(ui UI, prompt string) error {
	ok, err := ui.ConfirmYesNo(prompt)
	if err != nil {
		return err
	}
	if !ok {
		return errRestoreAborted
	}
	return nil
}

func confirmTyped(ui UI, prompt, expected string) error {
	ok, err := ui.ConfirmText(prompt, expected)
	if err != nil {
		return err
	}
	if !ok {
		return errRestoreAborted
	}
	return nil
}
