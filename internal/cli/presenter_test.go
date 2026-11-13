package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/compose"
	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderContainers(t *testing.T) {
	var out bytes.Buffer
	renderContainers(ui.NewPlain(&out, nil), []compose.ContainerSummary{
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
	renderAccessInfo(ui.NewPlain(&out, nil), cfg)

	got := out.String()
	assert.Contains(t, got, "Environment: development")
	assert.Contains(t, got, "https://auth.dev.test")
	assert.Contains(t, got, "Note: self-signed TLS")

	// Labels are rendered sorted: Authelia before Wiki.
	assert.Less(t, strings.Index(got, "Authelia"), strings.Index(got, "Wiki"))
}

func TestRenderAccessInfoWithoutURLsPointsToProjectConfig(t *testing.T) {
	var out bytes.Buffer
	renderAccessInfo(ui.NewPlain(&out, nil), &config.Deployment{Name: "custom"})

	got := out.String()
	assert.Contains(t, got, "No access URLs configured")
	assert.Contains(t, got, "project.yaml")
	assert.NotContains(t, got, ".local", "no guessed fallback domains")
	assert.NotContains(t, got, "2443", "no guessed fallback ports")
	assert.NotContains(t, got, "dev.test", "no leaked defaults from other environments")
}

func TestDeployDestroyDeclinesAtTypedWord(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "nope\n", "deploy", "destroy", "--dir", root, "-e", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "This will delete all dev data!")
	assert.Contains(t, out, "Type 'destroy' to confirm:")
	assert.Contains(t, out, "WARN: Cancelled")
}

func TestDeployUpDevSkipsConfirmation(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "deploy", "up", "--dir", root, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load env file")
}
