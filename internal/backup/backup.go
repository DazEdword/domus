package backup

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
)

type BackupService struct {
	Runner  command.Runner
	Env     EnvLoader
	Compose ComposeManager
	Logger  *slog.Logger
	Paths   project.Paths
}

type Option func(*BackupService)

func WithRunner(runner command.Runner) Option {
	return func(s *BackupService) {
		s.Runner = runner
	}
}

func WithEnvLoader(envLoader EnvLoader) Option {
	return func(s *BackupService) {
		s.Env = envLoader
	}
}

func WithComposeManager(compose ComposeManager) Option {
	return func(s *BackupService) {
		s.Compose = compose
	}
}

func WithLogger(logger *slog.Logger) Option {
	return func(s *BackupService) {
		s.Logger = logger
	}
}

func NewBackupService(root string, opts ...Option) (*BackupService, error) {
	runner := &command.Manager{Dir: root}
	cm, err := compose.NewManager(root)
	if err != nil {
		return nil, fmt.Errorf("failed to create compose manager: %w", err)
	}
	s := &BackupService{
		Runner:  runner,
		Env:     env.NewLoader(runner, root),
		Compose: cm,
		Logger:  slog.New(slog.NewTextHandler(os.Stderr, nil)),
		Paths:   project.At(root),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
}

func (s *BackupService) loadAndValidate(ctx context.Context, envName env.EnvName) (*env.EnvConfig, error) {
	if err := envName.Validate(); err != nil {
		return nil, err
	}

	cfg, err := s.Env.Load(ctx, envName)
	if err != nil {
		return nil, fmt.Errorf("failed to load environment config: %w", err)
	}

	if err := cfg.Restic.Validate(); err != nil {
		return nil, fmt.Errorf("%w for %s", err, envName)
	}

	return cfg, nil
}

// Run executes a backup and returns the restic output for the caller to
// render. The backup package prints nothing itself — presentation belongs
// to the CLI, matching the restore workflow's contract.
func (s *BackupService) Run(ctx context.Context, envName env.EnvName) (string, error) {
	cfg, err := s.loadAndValidate(ctx, envName)
	if err != nil {
		return "", err
	}

	s.Logger.Info("Running backup", "env", envName)

	output, err := s.Compose.Exec(ctx, string(envName), "restic-scheduler", []string{"/usr/local/bin/run-backup.sh"}, cfg.ToEnvVars())
	if err != nil {
		if env.ResticUninitialized(err.Error()) {
			return "", fmt.Errorf("backup failed: the restic repository has never been initialized — run 'domus deploy bootstrap -e %s' and confirm the backup-init step (docs/DEPLOYMENT.md: Backups): %w", envName, err)
		}
		return "", fmt.Errorf("backup failed: %w", err)
	}

	s.Logger.Info("Backup completed successfully", "env", envName)
	return output, nil
}

// List returns the raw snapshot listing for the caller to render.
func (s *BackupService) List(ctx context.Context, envName env.EnvName) (string, error) {
	cfg, err := s.loadAndValidate(ctx, envName)
	if err != nil {
		return "", err
	}

	envVars := cfg.Restic.ToEnv()
	output, err := s.Runner.RunWithEnvAndOutput(ctx, envVars, "restic", "-r", cfg.Restic.Repository, "snapshots")
	if err != nil {
		return "", err
	}

	return output, nil
}

// Verify checks repository integrity and returns the snapshot listing the
// verification ended with, for the caller to render.
func (s *BackupService) Verify(ctx context.Context, envName env.EnvName) (string, error) {
	cfg, err := s.loadAndValidate(ctx, envName)
	if err != nil {
		return "", err
	}

	s.Logger.Info("Verifying backup", "env", envName)

	envVars := cfg.Restic.ToEnv()

	s.Logger.Info("Checking repository integrity")
	if err := s.Runner.RunWithEnv(ctx, envVars, "restic", "-r", cfg.Restic.Repository, "check"); err != nil {
		return "", fmt.Errorf("repository check failed: %w", err)
	}
	s.Logger.Info("Repository integrity OK")

	s.Logger.Info("Listing snapshots")
	output, err := s.Runner.RunWithEnvAndOutput(ctx, envVars, "restic", "-r", cfg.Restic.Repository, "snapshots")
	if err != nil {
		return "", fmt.Errorf("failed to list snapshots: %w", err)
	}

	s.Logger.Info("Backup verification OK")
	return output, nil
}
