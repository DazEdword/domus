package deploy

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
)

// ComposeAPI abstracts the subset of compose.Manager used by the service.
type ComposeAPI interface {
	Up(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Pull(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Restart(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error
	Down(ctx context.Context, envName string, envVars map[string]string, withVolumes bool, extraFiles ...string) error
	Ps(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) ([]compose.ContainerSummary, error)
	Exec(ctx context.Context, envName string, service string, cmd []string, envVars map[string]string, extraFiles ...string) (string, error)
	OtelUp(ctx context.Context, envName string, envVars map[string]string) error
	OtelDown(ctx context.Context, envName string, envVars map[string]string, withVolumes bool) error
}

// Executor runs local commands with streamed IO.
type Executor interface {
	RunStream(ctx context.Context, opts command.StreamOptions, name string, args ...string) error
	RunWithOutput(ctx context.Context, name string, args ...string) (string, error)
}

// UpResult reports the outcome of a deploy so callers can present it: the
// resolved deployment config (access URLs), the typed container listing and
// the settled health verdict. Remote is true when the operation ran against
// a remote host; it no longer implies an empty listing — the tail dials the
// remote daemon for a typed ps exactly like Ps does.
type UpResult struct {
	Deployment *config.Deployment
	Containers []compose.ContainerSummary
	Health     compose.HealthReport
	Remote     bool
	// Domains is the through-the-edge verification pass: one check per
	// internal access URL, run only when Up waited for health. Empty
	// means the pass never ran (no wait, or no internal URLs) — callers
	// must read it as "no verdict", never as "all good".
	Domains []DomainCheck
}

// StatusResult is the typed payload of Ps and Health: the container list for
// the environment plus its health verdict. Both flavors (local and remote)
// fill it from the same listing.
type StatusResult struct {
	EnvName    string
	Containers []compose.ContainerSummary
	Health     compose.HealthReport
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

	// HTTPClient builds the client for the through-the-edge domain
	// verification (nil-safe: defaults to NewProbeClient, which relaxes
	// TLS only for `tls: internal` environments). Tests inject canned
	// transports so cold-path retries never wait on real time.
	HTTPClient func(cfg *config.Deployment) *http.Client

	// Wait blocks for the given duration (overridable in tests).
	Wait func(ctx context.Context, d time.Duration)

	// HealthInterval and HealthDeadline bound the tail polling of Up and
	// WaitHealthy: Ps every interval until the verdict is Running or the
	// deadline passes. Both degrade honestly at the deadline — the last
	// sample is reported, never a silent success.
	HealthInterval time.Duration
	HealthDeadline time.Duration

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
		HTTPClient: NewProbeClient,
		Wait: func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		},
		HealthInterval: defaultHealthInterval,
		HealthDeadline: defaultHealthDeadline,
	}
}

const (
	defaultHealthInterval = 5 * time.Second
	defaultHealthDeadline = 240 * time.Second
)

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
// --local flag / DOMUS_LOCAL (Viper-managed).
func (s *Service) useRemote(cfg *config.Deployment) bool {
	return UsesRemote(cfg, s.PreferLocal)
}

// UsesRemote reports whether operations targeting cfg should run on its
// remote host. preferLocal (the CLI's --local flag / DOMUS_LOCAL) is the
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

// loadEnvVars validates and loads the environment's vars, announcing
// progress — the prologue of user-facing verbs.
func (s *Service) loadEnvVars(ctx context.Context, envName string) (map[string]string, error) {
	vars, err := s.envVars(ctx, envName)
	if err != nil {
		return nil, err
	}
	s.prog().Success("Environment validated: " + envName)
	s.prog().Success("Environment variables loaded")
	return vars, nil
}

// envVars is the quiet half, for helpers that load vars repeatedly
// (exec per step): progress output belongs to verbs, not to every
// internal load — which runs while the walk's spinner owns the line.
func (s *Service) envVars(ctx context.Context, envName string) (map[string]string, error) {
	envCfg, err := s.Env.Load(ctx, env.EnvName(envName))
	if err != nil {
		return nil, err
	}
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

// Up deploys the specified environment, either locally or remotely.
// With wait, the fixed sleep gives way to bounded health polling: compose
// ps every HealthInterval until every service satisfies its own predicate
// or the deadline passes — then whatever the last sample said is what the
// caller presents.
func (s *Service) Up(ctx context.Context, envName string, wait bool) (*UpResult, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return nil, err
	}

	s.prog().Step("Deploying " + envName + " Environment")

	var res *UpResult
	if s.useRemote(cfg) {
		containers, report, err := s.deployRemote(ctx, cfg, wait)
		if err != nil {
			return nil, err
		}
		res = &UpResult{Deployment: cfg, Containers: containers, Health: report, Remote: true}
	} else {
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
			return nil, s.upFailure(ctx, cfg, err)
		}
		s.prog().Success("Services started")

		containers, report, err := s.awaitHealthy(ctx, cm, envName, secrets, wait)
		if err != nil {
			return nil, err
		}
		res = &UpResult{Deployment: cfg, Containers: containers, Health: report}
	}

	// Containers healthy is the process truth; the edge pass is the
	// family's truth. Only a waited deploy has a settled verdict to
	// verify — --no-wait returns before the stack is even promised green.
	if wait {
		res.Domains = s.VerifyDomains(ctx, cfg)
	}
	return res, nil
}

// exitedContainerRe matches compose's dependency-abort wording, e.g.
// "dependency failed to start: container kitchenowl_back exited (1)".
var exitedContainerRe = regexp.MustCompile(`container ([A-Za-z0-9_.-]+) exited \(\d+\)`)

// upFailure decorates a failed `compose up` with the crashed dependency's
// log tail. Compose reports THAT a container exited, never why, and CI logs
// without the traceback cost a debug cycle per failure. The fetch is
// best-effort: the original error is always preserved and returned verbatim
// when no container can be identified or its logs cannot be read.
func (s *Service) upFailure(ctx context.Context, cfg *config.Deployment, err error) error {
	m := exitedContainerRe.FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	name := m[1]
	script := "docker logs --tail 40 " + command.ShellQuote(name) + " 2>&1"

	var out string
	var fetchErr error
	if s.useRemote(cfg) {
		out, fetchErr = s.Remote.Output(ctx, s.target(cfg), script)
	} else {
		out, fetchErr = s.Exec.RunWithOutput(ctx, "sh", "-c", script)
	}
	if tail := strings.TrimSpace(out); tail != "" {
		return fmt.Errorf("%w\nlast logs from %s:\n%s", err, name, tail)
	}
	if fetchErr != nil {
		s.logger().Debug("up-failure log fetch failed", "container", name, "error", fetchErr)
	}
	return err
}

// awaitHealthy samples compose ps once (--no-wait) or polls it to the
// health deadline, exiting early the moment the verdict is Running. It
// loads nothing itself: env vars are passed in, so one decrypt serves
// every sample.
func (s *Service) awaitHealthy(ctx context.Context, cm ComposeAPI, envName string, secrets map[string]string, wait bool) ([]compose.ContainerSummary, compose.HealthReport, error) {
	if wait {
		s.prog().Step("Waiting for Services to Initialize")
	}

	interval := s.HealthInterval
	if interval <= 0 {
		interval = defaultHealthInterval
	}
	deadline := s.HealthDeadline
	if deadline <= 0 {
		deadline = defaultHealthDeadline
	}
	polls := 1
	if wait {
		polls = int(deadline/interval) + 1
	}

	var containers []compose.ContainerSummary
	var report compose.HealthReport
	var err error
	for i := 0; i < polls; i++ {
		containers, err = cm.Ps(ctx, envName, secrets)
		if err != nil {
			return nil, report, err
		}
		report = compose.Health(containers)
		if report.Status == compose.HealthRunning || !wait {
			return containers, report, nil
		}
		if i < polls-1 {
			s.Wait(ctx, interval)
			if ctx.Err() != nil {
				return containers, report, ctx.Err()
			}
		}
	}
	return containers, report, nil
}

func (s *Service) deployRemote(ctx context.Context, cfg *config.Deployment, wait bool) ([]compose.ContainerSummary, compose.HealthReport, error) {
	remoteAddr := s.target(cfg).String()
	s.prog().Step(fmt.Sprintf("Deploying to remote machine (%s)", remoteAddr))

	s.prog().Step(fmt.Sprintf("Syncing files to %s:%s", remoteAddr, cfg.RemoteDir))
	if err := s.rsync(ctx, cfg, s.syncArgs(), s.Paths.ProjectRoot+"/", cfg.RemoteDir+"/"); err != nil {
		return nil, compose.HealthReport{}, err
	}
	s.prog().Success("Files synced")

	envDir := command.RemoteCommand(nil, "mkdir", "-p", filepath.Join(cfg.RemoteDir, project.EnvDirRel()))
	if err := s.ssh(ctx, cfg, nil, envDir); err != nil {
		return nil, compose.HealthReport{}, err
	}

	encFile := s.Paths.SecretsFile(cfg.Name)
	if err := s.syncFile(ctx, cfg, encFile, "Encrypted secrets"); err != nil {
		return nil, compose.HealthReport{}, err
	}

	envFile := s.Paths.EnvFile(cfg.Name)
	if err := s.syncFile(ctx, cfg, envFile, "Env file"); err != nil {
		return nil, compose.HealthReport{}, err
	}

	secrets, err := s.loadEnvVars(ctx, cfg.Name)
	if err != nil {
		return nil, compose.HealthReport{}, err
	}

	s.prog().Step("Building/Pulling Docker Images")
	if err := s.remoteCompose(ctx, cfg, secrets, "pull"); err != nil {
		return nil, compose.HealthReport{}, err
	}
	s.prog().Success("Docker images updated")

	s.prog().Step(fmt.Sprintf("Starting services on (%s)", cfg.RemoteHost))
	if err := s.remoteCompose(ctx, cfg, secrets, "up", "-d"); err != nil {
		return nil, compose.HealthReport{}, s.upFailure(ctx, cfg, err)
	}
	s.prog().Success("Services started")

	// The tail used to stream a raw `compose ps` over SSH; health needs
	// structure, and the typed listing already reaches this daemon
	// through the SSH-dialed host (same path Ps uses). Rendered output
	// is the CLI's concern and now renders identically for both flavors;
	// `domus deploy ps --raw` keeps the unmediated view one flag away.
	cm, err := s.Compose(s.target(cfg).DockerHost())
	if err != nil {
		return nil, compose.HealthReport{}, err
	}
	return s.awaitHealthy(ctx, cm, cfg.Name, secrets, wait)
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
		"--exclude=.domus",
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

// ssh runs a secret-free shell script on the remote host. A TTY is
// requested when stdin is non-nil; the script is ssh argv, readable in
// process listings, so vault values must not come through here.
func (s *Service) ssh(ctx context.Context, cfg *config.Deployment, stdin io.Reader, script string) error {
	if err := s.Remote.RunStream(ctx, s.target(cfg), s.streamOpts(stdin), script); err != nil {
		s.logger().Error("ssh command failed", "host", cfg.RemoteHost, "error", err)
		return fmt.Errorf("ssh command failed on %s: %w", cfg.RemoteHost, err)
	}
	return nil
}

// sshPipeline streams a value-bearing script (command.SecretScript) into
// the remote shell's stdin: no argv, no file, no process listing.
func (s *Service) sshPipeline(ctx context.Context, cfg *config.Deployment, script string) error {
	if err := s.Remote.RunPipeline(ctx, s.target(cfg), s.streamOpts(nil), script); err != nil {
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

// remoteCompose runs one docker compose verb on the target. Loaded env
// vars ride the pipeline so compose never re-interpolates against a blank
// shell; an empty map means the payload is secret-free (the degraded
// read-only path), so argv is fine.
func (s *Service) remoteCompose(ctx context.Context, cfg *config.Deployment, envVars map[string]string, action ...string) error {
	args := append(s.remoteComposeArgs(cfg), action...)
	if len(envVars) == 0 {
		return s.ssh(ctx, cfg, nil, command.RemoteCommand(nil, "docker", args...))
	}
	return s.sshPipeline(ctx, cfg, command.SecretScript(envVars, "docker", args...))
}

// remoteEnvQuiet is the best-effort var load for read-only remote compose
// (ps, logs): those work from container labels alone, so an unavailable
// vault degrades to compose's own env-file reading instead of failing the
// view. Destructive and mutating verbs load hard at their call sites.
func (s *Service) remoteEnvQuiet(ctx context.Context, envName string) map[string]string {
	vars, err := s.envVars(ctx, envName)
	if err != nil {
		return nil
	}
	return vars
}

func (s *Service) streamOpts(stdin io.Reader) command.StreamOptions {
	return command.StreamOptions{
		Stdin:  stdin,
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}
}

// Health checks the health status of all services in the environment.
// Both flavors go through the typed listing — remote over the SSH-dialed
// daemon, the same path Ps takes — so one classifier answers everywhere:
// nothing streams raw compose text here anymore.
func (s *Service) Health(ctx context.Context, envName string) (*StatusResult, error) {
	s.prog().Step("Health Check - " + envName)

	res, err := s.Ps(ctx, envName)
	if err != nil {
		return nil, err
	}
	res.Health = compose.Health(res.Containers)
	return res, nil
}

// RawPs streams the unmediated `docker compose ps` — docker's own words,
// orphan warnings and all — local or over SSH. No parsing, no verdict:
// this is the escape hatch behind `domus deploy ps --raw`, for when
// domus's rendering deserves skepticism. It shows stopped containers too
// (--all), matching what the typed listing includes.
func (s *Service) RawPs(ctx context.Context, envName string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}
	if s.useRemote(cfg) {
		return s.remoteCompose(ctx, cfg, s.remoteEnvQuiet(ctx, envName), "ps", "--all")
	}
	args := append(s.localComposeArgs(envName), "ps", "--all")
	if err := s.Exec.RunStream(ctx, s.streamOpts(nil), "docker", args...); err != nil {
		return fmt.Errorf("compose ps failed: %w", err)
	}
	return nil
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
		return s.remoteCompose(ctx, cfg, s.remoteEnvQuiet(ctx, envName), args...)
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
		vars, err := s.envVars(ctx, envName)
		if err != nil {
			return err
		}
		if err := s.remoteCompose(ctx, cfg, vars, "down"); err != nil {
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
		vars, err := s.envVars(ctx, envName)
		if err != nil {
			return err
		}
		if err := s.remoteCompose(ctx, cfg, vars, "down", "--volumes"); err != nil {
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
	return &StatusResult{EnvName: envName, Containers: containers, Remote: s.useRemote(cfg)}, nil
}

// Restart restarts all services in the environment.
func (s *Service) Restart(ctx context.Context, envName string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		vars, err := s.envVars(ctx, envName)
		if err != nil {
			return err
		}
		return s.remoteCompose(ctx, cfg, vars, "restart")
	}

	cm, secrets, err := s.localStack(ctx, envName)
	if err != nil {
		return err
	}
	return cm.Restart(ctx, envName, secrets)
}

// ContainerExec runs one command inside a service container of the
// environment's stack and returns its stdout. Local environments exec
// through the compose manager; remote environments exec where the stack
// actually runs — over SSH, exactly like Shell does interactively. The
// command sees the container's own environment (secrets included), so
// callers pass only the argv, never secret material. Vars load quietly:
// this runs once per probe, and the walk's derivation must stay silent.
func (s *Service) ContainerExec(ctx context.Context, envName, service string, cmd []string) (string, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return "", err
	}
	secrets, err := s.envVars(ctx, envName)
	if err != nil {
		return "", err
	}

	if s.useRemote(cfg) {
		args := append(s.remoteComposeArgs(cfg), "exec", "-T", service)
		args = append(args, cmd...)
		// 2>&1: the remote shell's stderr otherwise vanishes into the
		// ssh client, and steps classify failures (restic's wording,
		// lldap's exit codes) from the merged stream — the same text the
		// local compose exec yields. Values ride the script payload.
		script := command.SecretScript(secrets, "docker", args...) + " 2>&1"
		out, err := s.Remote.OutputPipeline(ctx, s.target(cfg), script)
		if err != nil {
			if said := strings.TrimSpace(out); said != "" {
				return out, fmt.Errorf("exec on %s failed: %w: %s", cfg.RemoteHost, err, said)
			}
			return out, fmt.Errorf("exec on %s failed: %w", cfg.RemoteHost, err)
		}
		return out, nil
	}

	cm, err := s.Compose("")
	if err != nil {
		return "", err
	}
	return cm.Exec(ctx, envName, service, cmd, secrets)
}

// RestartService restarts exactly one compose service (brief downtime
// for that service only), local or over SSH like every other verb. The
// environment's vars ride the pipeline like they do for pull/up: without
// them compose re-interpolates the whole file against a blank shell and
// floods "variable is not set" warnings for every secret.
func (s *Service) RestartService(ctx context.Context, envName, service string) error {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return err
	}

	if s.useRemote(cfg) {
		vars, err := s.envVars(ctx, envName)
		if err != nil {
			return err
		}
		return s.remoteCompose(ctx, cfg, vars, "restart", service)
	}

	args := append(s.localComposeArgs(envName), "restart", service)
	if err := s.Exec.RunStream(ctx, s.streamOpts(nil), "docker", args...); err != nil {
		return fmt.Errorf("restarting %s failed: %w", service, err)
	}
	return nil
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
		return s.remoteShell(ctx, cfg, secrets, args)
	}

	args := append(s.localComposeArgs(envName), "exec", service, "sh")
	return s.Exec.RunStream(ctx, s.streamOpts(s.Streams.In()), "docker", args...)
}

// remoteShell opens the interactive session without putting values in an
// argv. Pipelining is unavailable here (the user's terminal owns stdin),
// so the export lines are Put onto the target's tmpfs — RAM-backed, 0600
// — and sourced by a secret-free wrapper that deletes the file on exit.
func (s *Service) remoteShell(ctx context.Context, cfg *config.Deployment, secrets map[string]string, composeArgs []string) error {
	if len(secrets) == 0 {
		// Nothing to stage: the invocation carries no values, argv is fine.
		return s.ssh(ctx, cfg, s.Streams.In(), command.RemoteCommand(nil, "docker", composeArgs...))
	}

	var nonce [4]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("generating session env name failed: %w", err)
	}
	f := remoteSecretPath(cfg.Name, nonce[:])
	if err := s.Remote.Put(ctx, s.target(cfg), f, strings.NewReader(command.ExportScript(secrets))); err != nil {
		s.logger().Error("ssh env staging failed", "host", cfg.RemoteHost, "error", err)
		return fmt.Errorf("staging session environment on %s failed: %w", cfg.RemoteHost, err)
	}

	q := command.ShellQuote(f)
	wrapper := fmt.Sprintf("trap 'rm -f %s' EXIT INT TERM; . %s; %s; exit $?",
		q, q, command.RemoteCommand(nil, "docker", composeArgs...))
	err := s.ssh(ctx, cfg, s.Streams.In(), wrapper)

	// Best-effort cleanup in case the connection died before the trap ran.
	if rmErr := s.Remote.Run(ctx, s.target(cfg), "rm -f "+q); rmErr != nil {
		s.logger().Warn("remote session env cleanup failed", "host", cfg.RemoteHost, "error", rmErr)
	}
	return err
}

// remoteSecretPath names one session's tmpfs staging file; the nonce
// isolates concurrent sessions' cleanup traps. envName is sanitized so no
// spelling can steer the write out of /dev/shm.
func remoteSecretPath(envName string, nonce []byte) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, envName)
	return fmt.Sprintf("/dev/shm/domus.%s.%x.env", safe, nonce)
}
