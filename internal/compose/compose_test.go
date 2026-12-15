package compose

import (
	"errors"
	"testing"

	"github.com/dazedword/domus/internal/project"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecErrorPhrases(t *testing.T) {
	t.Run("a stopped stack names the remedy", func(t *testing.T) {
		err := execError(&api.ServiceNotRunningError{Service: "lldap"}, "")
		assert.Contains(t, err.Error(), `service "lldap" is not running — is the stack up? (domus deploy ps)`)
		assert.ErrorIs(t, err, api.ErrNotRunning, "the typed chain survives the phrasing")
	})

	t.Run("stderr joins when it spoke", func(t *testing.T) {
		base := errors.New("exit status 3")
		err := execError(base, "\nlogin rejected\n")
		assert.Equal(t, "exit status 3: login rejected", err.Error(),
			"the merged text is what the lldap/restic probes classify")
	})

	t.Run("silence leaves no dangling tail", func(t *testing.T) {
		base := errors.New("exit status 3")
		err := execError(base, "   ")
		assert.Equal(t, "exit status 3", err.Error())
		assert.ErrorIs(t, err, base)
	})
}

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
		{"transient exited clean counts as done", serviceStatus{"postgres-init", "Exited (0) 2 minutes ago"}, true},
		{"transient failed exit does NOT count", serviceStatus{"affine-migration", "Exited (1) 2 minutes ago"}, false},
		{"transient exit 137 does not count", serviceStatus{"postgres-init", "Exited (137) About a minute ago"}, false},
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

func TestHealth(t *testing.T) {
	c := func(service, status string) ContainerSummary {
		return ContainerSummary{Name: "p-" + service + "-1", Service: service, Status: status}
	}

	cases := []struct {
		name       string
		containers []ContainerSummary
		wantStatus HealthStatus
		wantOpen   []string
		wantFailed []string
	}{
		{
			name:       "empty listing is not-deployed, never running",
			containers: nil,
			wantStatus: HealthNotDeployed,
		},
		{
			name: "all up and healthy",
			containers: []ContainerSummary{
				c("caddy", "Up 5 minutes"),
				c("authelia", "Up 5 minutes (healthy)"),
				c("postgres-init", "Exited (0) 2 minutes ago"),
			},
			wantStatus: HealthRunning,
		},
		{
			name: "one service down is degraded",
			containers: []ContainerSummary{
				c("caddy", "Up"),
				c("immich", "Exited (1) 3 seconds ago"),
			},
			wantStatus: HealthDegraded,
			wantFailed: []string{"immich"},
		},
		{
			name: "crash loop reads as open, not failed",
			containers: []ContainerSummary{
				c("caddy", "Up"),
				c("firefly", "Restarting (1) 2 seconds ago"),
			},
			wantStatus: HealthDegraded,
			wantOpen:   []string{"firefly"},
		},
		{
			name: "a transient job still running is open work",
			containers: []ContainerSummary{
				c("authelia", "Up (healthy)"),
				c("affine-migration", "Up 14 seconds"),
			},
			wantStatus: HealthDegraded,
			wantOpen:   []string{"affine-migration"},
		},
		{
			name: "transient exited clean satisfies",
			containers: []ContainerSummary{
				c("authelia", "Up (healthy)"),
				c("affine-migration", "Exited (0) 2 seconds ago"),
			},
			wantStatus: HealthRunning,
		},
		{
			name: "multi-container services dedupe",
			containers: []ContainerSummary{
				c("caddy", "Up"),
				c("caddy", "Exited (1) 5 minutes ago"),
			},
			wantStatus: HealthRunning, // one running satisfies the service
		},
		{
			name: "failed and open are separated per service",
			containers: []ContainerSummary{
				c("postgres-init", "Exited (0) 1 minute ago"),
				c("radicale", "Exited (7) 1 minute ago"),
				c("immich", "Restarting (1) 1 second ago"),
			},
			wantStatus: HealthDegraded,
			wantOpen:   []string{"immich"},
			wantFailed: []string{"radicale"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := Health(tc.containers)
			assert.Equal(t, tc.wantStatus, rep.Status)
			assert.Equal(t, tc.wantOpen, rep.Open)
			assert.Equal(t, tc.wantFailed, rep.Failed)
			assert.Equal(t, len(tc.containers), rep.Total)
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
