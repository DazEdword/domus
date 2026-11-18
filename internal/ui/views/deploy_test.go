package views

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/deploy"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
)

func TestRenderContainers(t *testing.T) {
	var out bytes.Buffer
	RenderContainers(ui.NewPlain(&out, nil), []compose.ContainerSummary{
		{Name: "testproject-auth-1", Service: "authelia", Status: "running", Ports: "9091"},
	})

	got := out.String()
	assert.Contains(t, got, "NAME")
	assert.Contains(t, got, "testproject-auth-1")
	assert.Contains(t, got, "authelia")
	assert.Contains(t, got, "running")
}

func TestRenderAccessInfoFromConfig(t *testing.T) {
	var out bytes.Buffer
	cfg := &config.Deployment{
		Name:        "dev",
		DisplayName: "development",
		AccessURLs: map[string]string{
			"Wiki":     "https://wiki.dev.test",
			"Authelia": "https://auth.dev.test",
		},
		AccessNote: "self-signed TLS",
	}
	RenderAccessInfo(ui.NewPlain(&out, nil), cfg)

	got := out.String()
	assert.Contains(t, got, "Environment: development")
	assert.Contains(t, got, "https://auth.dev.test")
	assert.Contains(t, got, "Note: self-signed TLS")

	// Labels render sorted.
	assert.Less(t, strings.Index(got, "Authelia"), strings.Index(got, "Wiki"))
}

func TestRenderAccessInfoWithoutURLsPointsToProjectConfig(t *testing.T) {
	var out bytes.Buffer
	RenderAccessInfo(ui.NewPlain(&out, nil), &config.Deployment{Name: "custom"})

	got := out.String()
	assert.Contains(t, got, "No access URLs configured")
	assert.Contains(t, got, "project.yaml")
	assert.NotContains(t, got, ".local", "no guessed fallback domains")
	assert.NotContains(t, got, "2443", "no guessed fallback ports")
	assert.NotContains(t, got, "dev.test", "no leaked defaults from other environments")
}

func TestRenderDeployOutcomeHealthyRemoteShowsTable(t *testing.T) {
	var out bytes.Buffer
	containers := []compose.ContainerSummary{
		{Name: "p-caddy-1", Service: "caddy", Status: "Up 5 minutes", Ports: "443"},
	}
	res := &deploy.UpResult{
		Deployment: &config.Deployment{Name: "prod", DisplayName: "production",
			AccessURLs: map[string]string{"Photos": "https://photos.example.com"}},
		Containers: containers,
		Health:     compose.Health(containers),
		Remote:     true,
	}

	RenderDeployOutcome(ui.NewPlain(&out, nil), res)

	got := out.String()
	assert.Contains(t, got, "p-caddy-1", "remote tails render the typed table now")
	assert.Contains(t, got, "All services healthy (1 container)")
	assert.Contains(t, got, "https://photos.example.com")
}

func TestRenderDeployOutcomeDegradedAdvertisesEscapeHatches(t *testing.T) {
	var out bytes.Buffer
	containers := []compose.ContainerSummary{
		{Name: "p-caddy-1", Service: "caddy", Status: "Up"},
		{Name: "p-immich-1", Service: "immich", Status: "Restarting (1) 2 seconds ago"},
		{Name: "p-rad-1", Service: "radicale", Status: "Exited (7) 1 minute ago"},
	}
	res := &deploy.UpResult{
		Deployment: &config.Deployment{Name: "prod"},
		Containers: containers,
		Health:     compose.Health(containers),
	}

	RenderDeployOutcome(ui.NewPlain(&out, nil), res)

	got := out.String()
	assert.Contains(t, got, "Services degraded")
	assert.Contains(t, got, "not running: immich")
	assert.Contains(t, got, "exited non-zero: radicale")
	// The escape hatch advertises itself when parsing is in doubt.
	assert.Contains(t, got, "domus deploy ps --raw -e prod")
	assert.Contains(t, got, "domus deploy logs radicale -e prod", "a failed service outranks an open one for the logs pointer")
}
