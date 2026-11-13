package deploy

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/project"
)

// OtelService manages the observability (OTEL) stack for an environment.
// It is a distinct responsibility from the lifecycle verbs on Service —
// provisioning and tearing down monitoring infrastructure rather than the
// application stack — but shares the lifecycle service's transport, config
// resolution, and progress sink. Reach it through Service.Otel().
type OtelService struct {
	svc *Service
}

// Otel returns the observability-stack service bound to this deploy
// service's dependencies.
func (s *Service) Otel() *OtelService {
	return &OtelService{svc: s}
}

// Up starts the observability stack.
func (o *OtelService) Up(ctx context.Context, envName string) error {
	s := o.svc
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	s.prog().Step("Starting OTEL stack for " + envName)

	secrets, err := s.loadEnvVars(ctx, envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		s.prog().Step(fmt.Sprintf("Starting OTEL stack on (%s)", cfg.RemoteHost))
		args := append(remoteOtelArgs(cfg), "up", "-d")
		script := command.RemoteCommand(secrets, "docker", args...)
		if err := s.ssh(ctx, cfg, nil, script); err != nil {
			return err
		}
		s.prog().Success("OTEL stack started")
		s.prog().Step("Access Grafana via SSH tunnel:")
		s.prog().Note(fmt.Sprintf("  ssh -L 3000:localhost:3000 %s@%s", cfg.RemoteUser, cfg.RemoteHost))
		s.prog().Note("  Then open http://localhost:3000")
		return nil
	}

	cm, err := s.Compose("")
	if err != nil {
		return err
	}
	if err := cm.OtelUp(ctx, envName, secrets); err != nil {
		return err
	}

	s.prog().Success("OTEL stack started")
	s.prog().Step("Access Grafana locally:")
	s.prog().Note("  Open http://localhost:3000")
	return nil
}

// Down stops the observability stack.
func (o *OtelService) Down(ctx context.Context, envName string) error {
	s := o.svc
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	s.prog().Step("Stopping OTEL stack for " + envName)

	secrets, err := s.loadEnvVars(ctx, envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		s.prog().Step(fmt.Sprintf("Stopping OTEL stack on (%s)", cfg.RemoteHost))
		args := append(remoteOtelArgs(cfg), "down")
		script := command.RemoteCommand(secrets, "docker", args...)
		if err := s.ssh(ctx, cfg, nil, script); err != nil {
			return err
		}
		s.prog().Success("OTEL stack stopped")
		return nil
	}

	cm, err := s.Compose("")
	if err != nil {
		return err
	}
	if err := cm.OtelDown(ctx, envName, secrets, false); err != nil {
		return err
	}

	s.prog().Success("OTEL stack stopped")
	return nil
}

// Logs follows logs of a service in the observability stack.
func (o *OtelService) Logs(ctx context.Context, envName, service string) error {
	s := o.svc
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if service == "" {
		service = "grafana"
	}

	if s.useRemote(cfg) {
		args := append(remoteOtelArgs(cfg), "logs", "-f", "--tail=100", service)
		script := command.RemoteCommand(nil, "docker", args...)
		return s.ssh(ctx, cfg, nil, script)
	}

	args := []string{
		"compose",
		"-f", s.Paths.ComposeOtel(),
		"--env-file", s.Paths.EnvFile(envName),
		"logs", "-f", "--tail=100", service,
	}
	if err := s.Exec.RunStream(ctx, s.streamOpts(nil), "docker", args...); err != nil {
		return fmt.Errorf("docker logs failed: %w", err)
	}
	return nil
}

// remoteOtelArgs builds the docker compose arguments for the remote otel
// overlay. This is the single place remote otel file paths are expressed.
func remoteOtelArgs(cfg *config.Deployment) []string {
	return []string{
		"compose",
		"-f", filepath.Join(cfg.RemoteDir, project.ComposeOtelRel()),
		"--env-file", filepath.Join(cfg.RemoteDir, project.EnvFileRel(cfg.Name)),
	}
}
