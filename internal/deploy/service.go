package deploy

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/env"
	"github.com/dazedword/akalule-cloud/internal/project"
)

// ComposeAPI abstracts the subset of compose.Manager used by the service.
type ComposeAPI interface {
	Up(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Pull(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Restart(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Down(ctx context.Context, envName string, envVars map[string]string, withVolumes bool, extraFiles ...string) error
	Ps(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) ([]compose.ContainerSummary, error)
	OtelUp(ctx context.Context, envName string, envVars map[string]string) error
	OtelDown(ctx context.Context, envName string, envVars map[string]string, withVolumes bool) error
}

// Executor runs local commands with streamed IO.
type Executor interface {
	RunStream(ctx context.Context, opts command.StreamOptions, name string, args ...string) error
}

// UpResult reports the outcome of a deploy so callers can present it: the
// resolved deployment config (access URLs) and, for local deploys, the
// container status. Remote is true when the operation ran against a remote
// host and streamed its compose output directly, leaving Containers empty.
type UpResult struct {
	Deployment *config.Deployment
	Containers []compose.ContainerSummary
	Remote     bool
}

// StatusResult is the typed payload of Ps and Health: the container list for
// the environment. Remote is true when the health check streamed raw compose
// output over SSH instead of listing containers.
type StatusResult struct {
	EnvName    string
	Containers []compose.ContainerSummary
	Remote     bool
}

type Service struct {
	Paths    project.Paths
	Progress console.Progress
	Streams  console.Streams
	Log      *slog.Logger
	Exec     Executor
	Remote   command.RemoteExecutor
	Env      *env.Loader
	Config   *config.Manager

	// Compose creates a compose manager; host "" targets the local daemon.
	Compose func(host string) (ComposeAPI, error)

	// Wait blocks for the given duration (overridable in tests).
	Wait func(ctx context.Context, d time.Duration)

	// PreferLocal deploys locally even when a remote host is configured.
	PreferLocal bool
}

// NewService wires the service with production dependencies.
func NewService(paths project.Paths, progress console.Progress, streams console.Streams) *Service {
	if progress == nil {
		progress = console.Nop
	}
	exec := &command.Manager{Dir: paths.ProjectRoot}
	return &Service{
		Paths:    paths,
		Progress: progress,
		Streams:  streams,
		Exec:     exec,
		Remote:   &command.SSH{},
		Env:      env.NewLoader(exec, paths.ProjectRoot),
		Config:   &config.Manager{},
		Compose: func(host string) (ComposeAPI, error) {
			if host == "" {
				return compose.NewManager(paths.ProjectRoot)
			}
			return compose.NewManagerWithHost(paths.ProjectRoot, host)
		},
		Wait: func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		},
	}
}

func (s *Service) prog() console.Progress {
	if s.Progress != nil {
		return s.Progress
	}
	return console.Nop
}

func (s *Service) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// useRemote reports whether operations for this environment should run on the
// remote host. The single override is PreferLocal, which the CLI sets from the
// --local flag / AKALULE_LOCAL (Viper-managed).
func (s *Service) useRemote(cfg *config.Deployment) bool {
	return UsesRemote(cfg, s.PreferLocal)
}

// UsesRemote reports whether operations targeting cfg should run on its
// remote host. preferLocal (the CLI's --local flag / AKALULE_LOCAL) is the
// single override. Exposed as a pure domain predicate so callers that decide
// operation labels never reimplement the policy.
func UsesRemote(cfg *config.Deployment, preferLocal bool) bool {
	return cfg.RemoteHost != "" && !preferLocal
}

// ConfigFor returns the environment's resolved deployment config — typed
// facts (remote endpoint, display name, access URLs) that any calling layer
// can use to describe an operation before invoking it.
func (s *Service) ConfigFor(envName string) (*config.Deployment, error) {
	cfg, err := s.Config.GetConfig(envName, s.Paths.ProjectFile)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (s *Service) loadEnvVars(ctx context.Context, envName string) (map[string]string, error) {
	envCfg, err := s.Env.Load(ctx, env.EnvName(envName))
	if err != nil {
		return nil, err
	}
	s.prog().Success("Environment validated: " + envName)
	s.prog().Success("Environment variables loaded")
	return envCfg.ToEnvVars(), nil
}

// localStack loads the environment's vars and binds a compose manager to
// the local daemon — the shared prologue of the local branches below.
func (s *Service) localStack(ctx context.Context, envName string) (ComposeAPI, map[string]string, error) {
	secrets, err := s.loadEnvVars(ctx, envName)
	if err != nil {
		return nil, nil, err
	}
	cm, err := s.Compose("")
	if err != nil {
		return nil, nil, err
	}
	return cm, secrets, nil
}

// Up deploys the specified environment, either locally or remotely
func (s *Service) Up(ctx context.Context, envName string) (*UpResult, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return nil, err
	}

	s.prog().Step("Deploying " + envName + " Environment")

	if s.useRemote(cfg) {
		if err := s.deployRemote(ctx, cfg); err != nil {
			return nil, err
		}
		return &UpResult{Deployment: cfg, Remote: true}, nil
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return nil, err
	}

	s.prog().Step("Building/Pulling Docker Images")
	if err := cm.Pull(ctx, envName, secrets); err != nil {
		return nil, err
	}
	s.prog().Success("Docker images updated")

	s.prog().Step("Starting Services")
	if err := cm.Up(ctx, envName, secrets); err != nil {
		return nil, err
	}
	s.prog().Success("Services started")

	s.prog().Step("Waiting for Services to Initialize")
	s.Wait(ctx, 5*time.Second)

	containers, err := cm.Ps(ctx, envName, secrets)
	if err != nil {
		return nil, err
	}
	return &UpResult{Deployment: cfg, Containers: containers}, nil
}

func (s *Service) deployRemote(ctx context.Context, cfg *config.Deployment) error {
	remoteAddr := fmt.Sprintf("%s@%s", cfg.RemoteUser, cfg.RemoteHost)
	s.prog().Step(fmt.Sprintf("Deploying to remote machine (%s)", remoteAddr))

	s.prog().Step(fmt.Sprintf("Syncing files to %s:%s", remoteAddr, cfg.RemoteDir))
	if err := s.rsync(ctx, cfg, s.syncArgs(), s.Paths.ProjectRoot+"/", cfg.RemoteDir+"/"); err != nil {
		return err
	}
	s.prog().Success("Files synced")

	// One directory guarantee for both file syncs below.
	if err := s.ssh(ctx, cfg, nil, "mkdir -p "+filepath.Join(cfg.RemoteDir, project.EnvDirRel())); err != nil {
		return err
	}

	encFile := s.Paths.SecretsFile(cfg.Name)
	if err := s.syncFile(ctx, cfg, encFile, "Encrypted secrets"); err != nil {
		return err
	}

	envFile := s.Paths.EnvFile(cfg.Name)
	if err := s.syncFile(ctx, cfg, envFile, "Env file"); err != nil {
		return err
	}

	secrets, err := s.loadEnvVars(ctx, cfg.Name)
	if err != nil {
		return err
	}

	s.prog().Step("Building/Pulling Docker Images")
	if err := s.remoteCompose(ctx, cfg, secrets, "pull"); err != nil {
		return err
	}
	s.prog().Success("Docker images updated")

	s.prog().Step(fmt.Sprintf("Starting services on (%s)", cfg.RemoteHost))
	if err := s.remoteCompose(ctx, cfg, secrets, "up", "-d"); err != nil {
		return err
	}
	s.prog().Success("Services started")

	s.prog().Step("Waiting for Services to Initialize")
	s.Wait(ctx, 5*time.Second)

	if err := s.remoteCompose(ctx, cfg, secrets, "ps"); err != nil {
		return err
	}
	return nil
}

// syncFile rsyncs one local file into the remote deploy/env directory,
// reporting under the given label.
func (s *Service) syncFile(ctx context.Context, cfg *config.Deployment, src, label string) error {
	s.prog().Step("Syncing " + strings.ToLower(label))
	if err := s.rsync(ctx, cfg, nil, src, cfg.RemoteDir+"/deploy/env/"); err != nil {
		return err
	}
	s.prog().Success(label + " synced")
	return nil
}

func (s *Service) syncArgs() []string {
	return []string{
		"--delete",
		"--exclude=.git",
		"--exclude=.venv",
		"--exclude=.opencode",
		"--exclude=.akalule",
		"--exclude=deploy/vps",
		"--exclude=secrets",
		"--exclude=.sops",
		"--exclude=.env*",
		"--exclude=*.md",
		"--exclude=NOTES.md",
		"--exclude=AGENTS.md",
	}
}

// target maps a deployment config to its remote SSH endpoint.
func (s *Service) target(cfg *config.Deployment) command.RemoteTarget {
	return command.RemoteTarget{
		User: cfg.RemoteUser,
		Host: cfg.RemoteHost,
		Port: cfg.RemotePort,
	}
}

func (s *Service) rsync(ctx context.Context, cfg *config.Deployment, extra []string, src, dstRel string) error {
	if err := s.Remote.RsyncTo(ctx, s.target(cfg), s.streamOpts(nil), src, dstRel, extra...); err != nil {
		s.logger().Error("rsync failed", "src", src, "dst", dstRel, "error", err)
		return fmt.Errorf("rsync failed: %s -> %s: %w", src, dstRel, err)
	}
	return nil
}

// ssh runs a raw shell script on the remote host. A TTY is requested when
// stdin is non-nil. The script may embed plaintext environment values (secrets
// travel as a quoted prefix built by command.RemoteCommand), so it is never
// logged or wrapped into the returned error.
func (s *Service) ssh(ctx context.Context, cfg *config.Deployment, stdin io.Reader, script string) error {
	if err := s.Remote.RunStream(ctx, s.target(cfg), s.streamOpts(stdin), script); err != nil {
		s.logger().Error("ssh command failed", "host", cfg.RemoteHost, "error", err)
		return fmt.Errorf("ssh command failed on %s: %w", cfg.RemoteHost, err)
	}
	return nil
}

func (s *Service) remoteComposeArgs(cfg *config.Deployment) []string {
	return []string{
		"compose",
		"-f", filepath.Join(cfg.RemoteDir, project.ComposeBaseRel()),
		"-f", filepath.Join(cfg.RemoteDir, project.ComposeFileRel(cfg.Name)),
		"--env-file", filepath.Join(cfg.RemoteDir, project.EnvFileRel(cfg.Name)),
	}
}

func (s *Service) remoteCompose(ctx context.Context, cfg *config.Deployment, envVars map[string]string, action ...string) error {
	args := append(s.remoteComposeArgs(cfg), action...)
	script := command.RemoteCommand(envVars, "docker", args...)
	return s.ssh(ctx, cfg, nil, script)
}

func (s *Service) streamOpts(stdin io.Reader) command.StreamOptions {
	return command.StreamOptions{
		Stdin:  stdin,
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}
}

// Health checks the health status of all services in the environment. The
// remote path streams compose output directly and returns no containers.
func (s *Service) Health(ctx context.Context, envName string) (*StatusResult, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return nil, err
	}

	s.prog().Step("Health Check - " + envName)

	if s.useRemote(cfg) {
		if err := s.remoteCompose(ctx, cfg, nil, "ps"); err != nil {
			return nil, err
		}
		return &StatusResult{EnvName: envName, Remote: true}, nil
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return nil, err
	}
	containers, err := cm.Ps(ctx, envName, secrets)
	if err != nil {
		return nil, err
	}
	return &StatusResult{EnvName: envName, Containers: containers}, nil
}

// Logs displays logs for a specific service or all services.
func (s *Service) Logs(ctx context.Context, envName, service string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		args := []string{"logs", "-f", "--tail=100"}
		if service != "" {
			args = append(args, service)
		}
		return s.remoteCompose(ctx, cfg, nil, args...)
	}

	args := append(s.localComposeArgs(envName), "logs", "-f", "--tail=100")
	if service != "" {
		args = append(args, service)
	}
	if err := s.Exec.RunStream(ctx, s.streamOpts(nil), "docker", args...); err != nil {
		return fmt.Errorf("docker logs failed: %w", err)
	}
	return nil
}

func (s *Service) localComposeArgs(envName string) []string {
	return []string{
		"compose",
		"-f", s.Paths.ComposeBase(),
		"-f", s.Paths.ComposeFile(envName),
		"--env-file", s.Paths.EnvFile(envName),
	}
}

// Down stops all services, preserving data. Confirmation for protected
// environments is a calling-layer concern.
func (s *Service) Down(ctx context.Context, envName string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	s.prog().Step("Bringing down " + envName + " Environment")

	if s.useRemote(cfg) {
		if err := s.remoteCompose(ctx, cfg, nil, "down"); err != nil {
			return err
		}
		s.prog().Success("Environment brought down")
		return nil
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return err
	}
	if err := cm.Down(ctx, envName, secrets, false); err != nil {
		return err
	}
	s.prog().Success("Environment brought down")
	return nil
}

// Destroy stops and removes all services and data.
func (s *Service) Destroy(ctx context.Context, envName string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		if err := s.remoteCompose(ctx, cfg, nil, "down", "--volumes"); err != nil {
			return err
		}
		s.prog().Success("Environment destroyed")
		return nil
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return err
	}
	if err := cm.Down(ctx, envName, secrets, true); err != nil {
		return err
	}
	s.prog().Success("Environment destroyed")
	return nil
}

// Ps displays the status of all services as a typed result.
func (s *Service) Ps(ctx context.Context, envName string) (*StatusResult, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return nil, err
	}

	s.prog().Step("Service status: " + envName)

	secrets, err := s.loadEnvVars(ctx, envName)
	if err != nil {
		return nil, err
	}

	var cm ComposeAPI
	if s.useRemote(cfg) {
		cm, err = s.Compose(s.target(cfg).DockerHost())
	} else {
		cm, err = s.Compose("")
	}
	if err != nil {
		return nil, err
	}

	containers, err := cm.Ps(ctx, envName, secrets)
	if err != nil {
		return nil, err
	}
	return &StatusResult{EnvName: envName, Containers: containers}, nil
}

// Restart restarts all services in the environment.
func (s *Service) Restart(ctx context.Context, envName string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		return s.remoteCompose(ctx, cfg, nil, "restart")
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return err
	}
	return cm.Restart(ctx, envName, secrets)
}

// Validate checks the docker-compose configuration for the environment.
func (s *Service) Validate(ctx context.Context, envName string) error {
	s.prog().Step("Validating compose: " + envName)

	args := append(s.localComposeArgs(envName), "config", "--quiet")
	if err := s.Exec.RunStream(ctx, s.streamOpts(nil), "docker", args...); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	s.prog().Success("Validation successful")
	return nil
}

// Shell opens an interactive shell in a service container.
func (s *Service) Shell(ctx context.Context, envName, service string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if service == "" {
		service = "authelia"
	}

	secrets, err := s.loadEnvVars(ctx, envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		args := append(s.remoteComposeArgs(cfg), "exec", service, "sh")
		script := command.RemoteCommand(secrets, "docker", args...)
		return s.ssh(ctx, cfg, s.Streams.In(), script)
	}

	args := append(s.localComposeArgs(envName), "exec", service, "sh")
	return s.Exec.RunStream(ctx, s.streamOpts(s.Streams.In()), "docker", args...)
}
