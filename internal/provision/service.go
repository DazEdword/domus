package provision

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/dazedword/akalule-cloud/internal/command"
	"github.com/dazedword/akalule-cloud/internal/console"
	"github.com/dazedword/akalule-cloud/internal/project"
)

// Executor runs local commands with streamed IO.
type Executor interface {
	RunStream(ctx context.Context, opts command.StreamOptions, name string, args ...string) error
}

// Plan is the provisioning summary a caller needs to describe the run before
// approving it: which target, whether it bootstraps, and the prerequisite
// hint. Presentation (headers, prompts) belongs to the calling layer.
type Plan struct {
	Target      string // "vps" | "homelab"
	DisplayName string // "VPS" / "homelab server"
	Bootstrap   bool
	Hint        string // prerequisite notice, e.g. root SSH requirement
}

// Service runs Ansible provisioning playbooks for supported targets.
type Service struct {
	Paths   project.Paths
	Exec    Executor
	Streams console.Streams
}

// NewService wires the service with production dependencies.
func NewService(paths project.Paths, streams console.Streams) *Service {
	return &Service{
		Paths:   paths,
		Exec:    &command.Manager{Dir: paths.ProjectRoot},
		Streams: streams,
	}
}

type target struct {
	name       string
	ansibleDir string
	playbook   string
	bootstrap  string
}

func (s *Service) targetConfig(name string) (target, error) {
	switch name {
	case "vps":
		dir := filepath.Join(s.Paths.DeployDir, "provision", "vps", "ansible")
		return target{
			name:       "VPS",
			ansibleDir: dir,
			playbook:   filepath.Join(dir, "roles", "vps", "playbook.yml"),
			bootstrap:  "ansible_user=root ansible_port=22",
		}, nil
	case "homelab":
		dir := filepath.Join(s.Paths.DeployDir, "provision", "homelab", "ansible")
		return target{
			name:       "homelab server",
			ansibleDir: dir,
			playbook:   filepath.Join(dir, "playbook.yml"),
			bootstrap:  "ansible_user=ed ansible_port=22",
		}, nil
	default:
		return target{}, fmt.Errorf("unknown provisioning target: %s (must be vps or homelab)", name)
	}
}

// Plan describes the run without touching disk: what target and mode the
// caller is about to approve.
func (s *Service) Plan(name string, bootstrap bool) (Plan, error) {
	t, err := s.targetConfig(name)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Target:      name,
		DisplayName: t.name,
		Bootstrap:   bootstrap,
		Hint:        "Requires root SSH on port 22",
	}, nil
}

// Run executes the provisioning playbook for the named target.
func (s *Service) Run(ctx context.Context, name string, bootstrap bool) error {
	t, err := s.targetConfig(name)
	if err != nil {
		return err
	}

	inventory := filepath.Join(t.ansibleDir, "inventory.ini")
	args := []string{"-i", inventory, t.playbook}
	if bootstrap {
		args = append(args, "--extra-vars", t.bootstrap)
	}

	return s.Exec.RunStream(ctx, command.StreamOptions{
		Stdin:  s.Streams.In(),
		Stdout: s.Streams.Out(),
		Stderr: s.Streams.Err(),
	}, "ansible-playbook", args...)
}
