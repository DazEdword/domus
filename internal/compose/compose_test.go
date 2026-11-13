package compose

import (
	"testing"

	"github.com/dazedword/akalule-cloud/internal/project"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToEnvSlice(t *testing.T) {
	got := toEnvSlice(map[string]string{"DOMAIN": "example.com", "TZ": "UTC"})
	require.Len(t, got, 2)
	assert.ElementsMatch(t, []string{"DOMAIN=example.com", "TZ=UTC"}, got)

	// An empty map yields an empty (non-nil) slice; callers only forward it
	// as a list of pairs, so nil vs empty is indistinguishable downstream.
	assert.Equal(t, []string{}, toEnvSlice(nil))
}

func TestRunningService(t *testing.T) {
	tests := []struct {
		name     string
		c        serviceStatus
		expected bool
	}{
		{"up", serviceStatus{"caddy", "Up 5 minutes"}, true},
		{"running", serviceStatus{"caddy", "running"}, true},
		{"healthy", serviceStatus{"authelia", "(healthy)"}, true},
		{"case-insensitive", serviceStatus{"caddy", "UP 2 seconds"}, true},
		{"exited regular service is not running", serviceStatus{"caddy", "Exited (0) 2 minutes ago"}, false},
		{"restarting is not running", serviceStatus{"caddy", "Restarting (1) 3 seconds"}, false},
		{"transient exited counts as done", serviceStatus{"postgres-init", "Exited (0) 2 minutes ago"}, true},
		{"transient failed exit also counts", serviceStatus{"affine-migration", "Exited (1) 2 minutes ago"}, true},
		{"transient still running does not count", serviceStatus{"postgres-init", "Up 2 seconds"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, runningService(tt.c))
		})
	}
}

func TestAllRunning(t *testing.T) {
	services := []string{"caddy", "authelia", "postgres", "postgres-init"}
	healthy := []serviceStatus{
		{"caddy", "Up 5 minutes"},
		{"authelia", "(healthy)"},
		{"postgres", "Up 5 minutes (healthy)"},
		{"postgres-init", "Exited (0) 2 minutes ago"},
	}

	tests := []struct {
		name       string
		services   []string
		containers []serviceStatus
		expected   bool
	}{
		{"all up", services, healthy, true},
		{"missing container for a service", services, healthy[:2], false},
		{"one service crashed", services,
			[]serviceStatus{{"caddy", "Up"}, {"authelia", "Exited (1)"}, {"postgres", "Up"}, {"postgres-init", "Exited (0)"}},
			false},
		{"transient service state never gates the verdict", services,
			[]serviceStatus{{"caddy", "Up"}, {"authelia", "Up"}, {"postgres", "Up"}},
			true},
		{"only transient services declared", []string{"postgres-init"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, allRunning(tt.services, tt.containers))
		})
	}
}

func TestFormatPorts(t *testing.T) {
	tests := []struct {
		name       string
		publishers api.PortPublishers
		expected   string
	}{
		{"single", api.PortPublishers{{URL: "0.0.0.0", PublishedPort: 443, TargetPort: 8443, Protocol: "tcp"}}, "0.0.0.0:443->8443/tcp"},
		{"multiple", api.PortPublishers{
			{URL: "0.0.0.0", PublishedPort: 80, TargetPort: 80, Protocol: "tcp"},
			{URL: "::", PublishedPort: 53, TargetPort: 53, Protocol: "udp"},
		}, "0.0.0.0:80->80/tcp, :::53->53/udp"},
		{"none", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, formatPorts(tt.publishers))
		})
	}
}

func TestBuildComposeFiles(t *testing.T) {
	root := t.TempDir()
	cm := &Manager{Paths: project.At(root)}
	files := cm.BuildComposeFiles("homelab")
	require.Len(t, files, 2)
	assert.Contains(t, files[0], "docker-compose.yml")
	assert.Contains(t, files[1], "docker-compose.homelab.yml")

	overlayFiles := cm.BuildComposeFilesWith("homelab", "/path/docker-compose.dev.restore.yml")
	require.Len(t, overlayFiles, 3)
	assert.Contains(t, overlayFiles[2], "docker-compose.dev.restore.yml")
}

func TestBuildComposeFilesForAllEnvs(t *testing.T) {
	root := t.TempDir()
	cm := &Manager{Paths: project.At(root)}

	for _, env := range []string{"dev", "prod", "homelab"} {
		t.Run(env, func(t *testing.T) {
			files := cm.BuildComposeFiles(env)
			require.Len(t, files, 2)
			assert.Contains(t, files[0], "docker-compose.yml")
			assert.Contains(t, files[1], "docker-compose."+env+".yml")

			overlayFiles := cm.BuildComposeFilesWith(env, "/path/docker-compose.dev.restore.yml")
			require.Len(t, overlayFiles, 3)
			assert.Contains(t, overlayFiles[2], "docker-compose.dev.restore.yml")
		})
	}
}
