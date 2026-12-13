package compose

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/dazedword/domus/internal/project"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/connhelper"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/moby/moby/client"
)

var transientServices = map[string]bool{
	"postgres-init":    true,
	"affine-migration": true,
}

type Manager struct {
	service api.Compose
	cli     command.Cli
	Paths   project.Paths
}

// NewManager creates a compose manager for the local Docker daemon.
func NewManager(root string) (*Manager, error) {
	return NewManagerWithHost(root, "")
}

// NewManagerWithHost creates a compose manager for a remote Docker daemon via the
// Docker CLI host connection (e.g. "ssh://user@host").
//
// Note: This approach will not work for any command that uses volumes or file-based
// configuration. The compose-go library resolves file paths (compose files, env files,
// volume mounts) against the local filesystem, which do not exist on the remote host.
// This causes volume binding failures and configuration errors when starting containers.
// For remote deployments involving volumes, use SSH-based execution instead.
//
// Remote ssh:// hosts are dialled through the Docker CLI connection helper,
// which spawns a fresh `ssh ... docker system dial-stdio` per HTTP connection.
// compose's Ps inspects every container of a project concurrently, so an
// unbounded per-host connection pool fans a single listing out into an ssh
// burst that trips sshd's MaxSessions/MaxStartups (mux channels refused, key
// exchanges reset, exit status 255). sshConnHelperOpts pins the helper pool
// to one connection, restoring the serialized behavior of the docker CLI.
func NewManagerWithHost(root, host string) (*Manager, error) {
	dockerCLI, err := command.NewDockerCli()
	if err != nil {
		return nil, fmt.Errorf("failed to create docker CLI: %w", err)
	}

	opts := &flags.ClientOptions{}
	var cliOpts []command.CLIOption
	if host != "" {
		opts.Hosts = []string{host}
		helperOpts, err := sshConnHelperOpts(host)
		if err != nil {
			return nil, err
		}
		if helperOpts != nil {
			cliOpts = append(cliOpts, command.WithAPIClientOptions(helperOpts...))
		}
	}

	if err := dockerCLI.Initialize(opts, cliOpts...); err != nil {
		return nil, fmt.Errorf("failed to initialize docker CLI: %w", err)
	}

	svc, err := compose.NewComposeService(dockerCLI)
	if err != nil {
		return nil, fmt.Errorf("failed to create compose service: %w", err)
	}

	return &Manager{service: svc, cli: dockerCLI, Paths: project.At(root)}, nil
}

func sshConnHelperOpts(host string) ([]client.Opt, error) {
	helper, err := connhelper.GetConnectionHelper(host)
	if err != nil {
		return nil, fmt.Errorf("invalid docker host %s: %w", host, err)
	}
	if helper == nil {
		return nil, nil
	}
	return []client.Opt{
		client.WithHTTPClient(&http.Client{
			Transport: &http.Transport{
				DialContext:     helper.Dialer,
				MaxConnsPerHost: 1,
			},
		}),
		client.WithHost(helper.Host),
		client.WithDialContext(helper.Dialer),
	}, nil
}

func (m *Manager) BuildComposeFiles(envName string) []string {
	return m.Paths.ComposeFiles(envName)
}

func (m *Manager) BuildComposeFilesWith(envName string, extraFiles ...string) []string {
	files := m.BuildComposeFiles(envName)
	return append(files, extraFiles...)
}

// toEnvSlice renders a vars map as docker/compose "KEY=VALUE" pairs.
func toEnvSlice(vars map[string]string) []string {
	out := make([]string, 0, len(vars))
	for k, v := range vars {
		out = append(out, fmt.Sprintf("%s=%s", k, v))
	}
	return out
}

func (m *Manager) loadProject(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) (*types.Project, error) {
	files := m.BuildComposeFilesWith(envName, extraFiles...)
	envFile := m.Paths.EnvFile(envName)

	proj, err := m.service.LoadProject(ctx, api.ProjectLoadOptions{
		ConfigPaths:       files,
		EnvFiles:          []string{envFile},
		ProjectOptionsFns: []cli.ProjectOptionsFn{cli.WithEnv(toEnvSlice(envVars))},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load compose project: %w", err)
	}

	return proj, nil
}

func (m *Manager) Up(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, proj, api.UpOptions{
		Create: api.CreateOptions{
			Services: proj.ServiceNames(),
			Inherit:  true,
		},
	})
}

func (m *Manager) UpServices(ctx context.Context, envName string, envVars map[string]string, services []string, extraFiles ...string) error {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, proj, api.UpOptions{
		Create: api.CreateOptions{
			Services:      services,
			Inherit:       true,
			RemoveOrphans: true,
		},
	})
}

func (m *Manager) Restart(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Restart(ctx, proj.Name, api.RestartOptions{
		Services: proj.ServiceNames(),
	})
}

func (m *Manager) Down(ctx context.Context, envName string, envVars map[string]string, withVolumes bool, extraFiles ...string) error {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Down(ctx, proj.Name, api.DownOptions{
		Volumes: withVolumes,
	})
}

func (m *Manager) Exec(ctx context.Context, envName string, service string, cmd []string, envVars map[string]string, extraFiles ...string) (string, error) {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return "", err
	}

	var stdout, stderr bytes.Buffer
	svc, err := compose.NewComposeService(
		m.cli,
		compose.WithOutputStream(&stdout),
		compose.WithErrorStream(&stderr),
	)
	if err != nil {
		return "", fmt.Errorf("failed to create compose service: %w", err)
	}

	_, err = svc.Exec(ctx, proj.Name, api.RunOptions{
		Service:     service,
		Command:     cmd,
		Tty:         false,
		Environment: toEnvSlice(envVars),
	})
	if err != nil {
		return stdout.String(), execError(err, stderr.String())
	}

	return stdout.String(), nil
}

func execError(err error, stderr string) error {
	if api.IsErrNotRunning(err) {
		return fmt.Errorf("%w — is the stack up? (domus deploy ps)", err)
	}
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

func (m *Manager) Pull(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Pull(ctx, proj, api.PullOptions{})
}

type ContainerSummary struct {
	Name    string
	Service string
	Status  string
	Ports   string
}

func (m *Manager) Ps(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) ([]ContainerSummary, error) {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return nil, err
	}

	// All: true — stopped and exited containers are part of the truth:
	// a crash-looping service that is currently *not running* would be
	// invisible otherwise, and every health consumer would call the
	// remaining list green.
	containers, err := m.service.Ps(ctx, proj.Name, api.PsOptions{
		All: true,
	})
	if err != nil {
		return nil, err
	}

	result := make([]ContainerSummary, 0, len(containers))
	for _, c := range containers {
		result = append(result, ContainerSummary{
			Name:    c.Name,
			Service: c.Service,
			Status:  c.Status,
			Ports:   formatPorts(c.Publishers),
		})
	}
	return result, nil
}

func formatPorts(publishers api.PortPublishers) string {
	var ports []string
	for _, p := range publishers {
		ports = append(ports, fmt.Sprintf("%s:%d->%d/%s", p.URL, p.PublishedPort, p.TargetPort, p.Protocol))
	}
	return strings.Join(ports, ", ")
}

func (m *Manager) OtelUp(ctx context.Context, envName string, envVars map[string]string) error {
	files := []string{m.Paths.ComposeOtel()}
	proj, err := m.loadProject(ctx, envName, envVars, files...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, proj, api.UpOptions{
		Create: api.CreateOptions{
			Services:      proj.ServiceNames(),
			Inherit:       true,
			RemoveOrphans: true,
		},
	})
}

// serviceStatus is the minimal view of a compose container needed to decide
// whether its service counts as running.
type serviceStatus struct {
	Service string
	Status  string
}

// runningService reports whether a container's status text counts as running
// for its service kind. Transient services (one-shot init/migration jobs)
// count only when they completed cleanly — exited (0); a non-zero exit is a
// failed deploy step, not a done one. Long-lived services count while
// up/healthy; an exited transient still satisfies its own predicate, which
// is the pre-existing classification kept deliberate.
func runningService(c serviceStatus) bool {
	lower := strings.ToLower(c.Status)
	if transientServices[c.Service] {
		return strings.Contains(lower, "exited (0)")
	}
	return strings.Contains(lower, "running") ||
		strings.Contains(lower, "healthy") ||
		strings.Contains(lower, "up")
}

// allRunning reports whether every non-transient service in services has at
// least one container whose status counts as running.
func allRunning(services []string, containers []serviceStatus) bool {
	running := make(map[string]bool)
	for _, c := range containers {
		if runningService(c) {
			running[c.Service] = true
		}
	}
	for _, svc := range services {
		if transientServices[svc] {
			continue
		}
		if !running[svc] {
			return false
		}
	}
	return true
}

// HealthStatus is the coarse verdict over a typed compose ps listing.
type HealthStatus uint8

const (
	// HealthNotDeployed: the listing is empty — nothing is deployed here
	// right now. Absence is a fact, not an unknown; it says nothing about
	// what this host used to run.
	HealthNotDeployed HealthStatus = iota
	// HealthRunning: every service present satisfies its own predicate.
	HealthRunning
	// HealthDegraded: something is down, restarting, failed, or still
	// un-finished.
	HealthDegraded
)

func (s HealthStatus) String() string {
	switch s {
	case HealthRunning:
		return "running"
	case HealthDegraded:
		return "degraded"
	}
	return "not-deployed"
}

// HealthReport is the classified outcome of one compose ps listing. Open
// lists services that never reached a satisfied state; Failed lists the
// subset whose containers exited non-zero — a crash loop is not merely
// "still waiting", and the row text should say so.
type HealthReport struct {
	Status HealthStatus
	Total  int      // containers seen
	Open   []string // services not running (sorted, deduplicated)
	Failed []string // services exited non-zero (sorted, deduplicated)
}

// Health classifies a typed compose ps listing using the same predicate
// the demo wait already relies on: transient one-shot services count when
// they exited (0), long-lived services count while up/healthy. Empty
// input is NotDeployed, never Running — that distinction is what keeps an
// undeployed environment from reading as a healthy one.
func Health(containers []ContainerSummary) HealthReport {
	rep := HealthReport{Status: HealthNotDeployed, Total: len(containers)}
	if len(containers) == 0 {
		return rep
	}

	var services []string
	ok := map[string]bool{}
	failed := map[string]bool{}
	for _, c := range containers {
		if !slices.Contains(services, c.Service) {
			services = append(services, c.Service)
		}
		if runningService(serviceStatus{Service: c.Service, Status: c.Status}) {
			ok[c.Service] = true
		}
		lower := strings.ToLower(c.Status)
		if strings.Contains(lower, "exited (") && !strings.Contains(lower, "exited (0)") {
			failed[c.Service] = true
		}
	}
	slices.Sort(services)

	// A service counts as satisfied if ANY of its containers passes its
	// own predicate — a fresh replica outranks a stale non-zero exit.
	// Among unsatisfied ones, a non-zero exit is named as failed;
	// everything else (down, restarting, unfinished one-shot) is open.
	for _, s := range services {
		if ok[s] {
			continue
		}
		if failed[s] {
			rep.Failed = append(rep.Failed, s)
		} else {
			rep.Open = append(rep.Open, s)
		}
	}
	if len(rep.Open) == 0 && len(rep.Failed) == 0 {
		rep.Status = HealthRunning
	} else {
		rep.Status = HealthDegraded
	}
	return rep
}

func (m *Manager) IsRunning(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) (bool, error) {
	proj, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return false, err
	}

	containers, err := m.service.Ps(ctx, proj.Name, api.PsOptions{
		All: true,
	})

	if err != nil {
		return false, err
	}

	if len(containers) == 0 {
		return false, nil
	}

	statuses := make([]serviceStatus, 0, len(containers))
	for _, c := range containers {
		statuses = append(statuses, serviceStatus{Service: c.Service, Status: c.Status})
	}

	return allRunning(proj.ServiceNames(), statuses), nil
}

func (m *Manager) OtelDown(ctx context.Context, envName string, envVars map[string]string, withVolumes bool) error {
	files := []string{m.Paths.ComposeOtel()}
	proj, err := m.loadProject(ctx, envName, envVars, files...)
	if err != nil {
		return err
	}

	return m.service.Down(ctx, proj.Name, api.DownOptions{
		Volumes: withVolumes,
	})
}
