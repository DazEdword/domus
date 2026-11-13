package compose

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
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
func NewManagerWithHost(root, host string) (*Manager, error) {
	dockerCLI, err := command.NewDockerCli()
	if err != nil {
		return nil, fmt.Errorf("failed to create docker CLI: %w", err)
	}

	opts := &flags.ClientOptions{}
	if host != "" {
		opts.Hosts = []string{host}
	}

	if err := dockerCLI.Initialize(opts); err != nil {
		return nil, fmt.Errorf("failed to initialize docker CLI: %w", err)
	}

	svc, err := compose.NewComposeService(dockerCLI)
	if err != nil {
		return nil, fmt.Errorf("failed to create compose service: %w", err)
	}

	return &Manager{service: svc, cli: dockerCLI, Paths: project.At(root)}, nil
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

	project, err := m.service.LoadProject(ctx, api.ProjectLoadOptions{
		ConfigPaths:       files,
		EnvFiles:          []string{envFile},
		ProjectOptionsFns: []cli.ProjectOptionsFn{cli.WithEnv(toEnvSlice(envVars))},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load compose project: %w", err)
	}

	return project, nil
}

func (m *Manager) Up(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{
			Services: project.ServiceNames(),
			Inherit:  true,
		},
	})
}

func (m *Manager) UpServices(ctx context.Context, envName string, envVars map[string]string, services []string, extraFiles ...string) error {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{
			Services:      services,
			Inherit:       true,
			RemoveOrphans: true,
		},
	})
}

func (m *Manager) Restart(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Restart(ctx, project.Name, api.RestartOptions{
		Services: project.ServiceNames(),
	})
}

func (m *Manager) Down(ctx context.Context, envName string, envVars map[string]string, withVolumes bool, extraFiles ...string) error {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Down(ctx, project.Name, api.DownOptions{
		Volumes: withVolumes,
	})
}

func (m *Manager) Exec(ctx context.Context, envName string, service string, cmd []string, envVars map[string]string, extraFiles ...string) (string, error) {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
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

	_, err = svc.Exec(ctx, project.Name, api.RunOptions{
		Service:     service,
		Command:     cmd,
		Tty:         false,
		Environment: toEnvSlice(envVars),
	})
	if err != nil {
		return stdout.String(), fmt.Errorf("%w: %s", err, stderr.String())
	}

	return stdout.String(), nil
}

func (m *Manager) Pull(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) error {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return err
	}

	return m.service.Pull(ctx, project, api.PullOptions{})
}

type ContainerSummary struct {
	Name    string
	Service string
	Status  string
	Ports   string
}

func (m *Manager) Ps(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) ([]ContainerSummary, error) {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return nil, err
	}

	containers, err := m.service.Ps(ctx, project.Name, api.PsOptions{})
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
	project, err := m.loadProject(ctx, envName, envVars, files...)
	if err != nil {
		return err
	}

	return m.service.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{
			Services:      project.ServiceNames(),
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
// count when they have completed (exited); long-lived services count only
// while up/healthy — an exited transient still satisfies its own predicate,
// which is the pre-existing classification, kept verbatim.
func runningService(c serviceStatus) bool {
	lower := strings.ToLower(c.Status)
	if transientServices[c.Service] {
		return strings.Contains(lower, "exited")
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

func (m *Manager) IsRunning(ctx context.Context, envName string, envVars map[string]string, extraFiles ...string) (bool, error) {
	project, err := m.loadProject(ctx, envName, envVars, extraFiles...)
	if err != nil {
		return false, err
	}

	containers, err := m.service.Ps(ctx, project.Name, api.PsOptions{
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

	return allRunning(project.ServiceNames(), statuses), nil
}

func (m *Manager) OtelDown(ctx context.Context, envName string, envVars map[string]string, withVolumes bool) error {
	files := []string{m.Paths.ComposeOtel()}
	project, err := m.loadProject(ctx, envName, envVars, files...)
	if err != nil {
		return err
	}

	return m.service.Down(ctx, project.Name, api.DownOptions{
		Volumes: withVolumes,
	})
}
