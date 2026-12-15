package views

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/dazedword/domus/internal/ui"
)

func sampleWelcome() Welcome {
	return Welcome{
		Title: "Welcome to Domus",
		Intro: []string{"The walk is derived, never recorded.", "", "Stopping is resuming."},
		Rows: []WelcomeRow{
			{Item: "Decide where it lives", Note: "homelab or VPS", Guide: "https://example.test/choose-hosting/"},
			{Item: "A domain", Guide: "https://example.test/prepare-a-domain/"},
		},
	}
}

func TestRenderWelcomePlain(t *testing.T) {
	var out bytes.Buffer
	RenderWelcome(ui.NewPlain(&out, nil), sampleWelcome())

	got := out.String()
	assert.Contains(t, got, "Welcome to Domus")
	assert.Contains(t, got, "The walk is derived, never recorded.")
	assert.Contains(t, got, "Stopping is resuming.", "the blank Intro entry separates blocks")
	assert.Contains(t, got, "Before you start")
	assert.Contains(t, got, "Decide where it lives\n  homelab or VPS\n  → https://example.test/choose-hosting/\n",
		"item, note, and guide each get their own line")
	assert.Contains(t, got, "A domain\n  → https://example.test/prepare-a-domain/\n",
		"an empty Note adds no extra line")
	assert.NotContains(t, got, "—", "no long dashes join the rows")
}

func TestRenderWelcomeEmptyRowsDrawNothingExtra(t *testing.T) {
	var out bytes.Buffer
	RenderWelcome(ui.NewPlain(&out, nil), Welcome{Title: "Hi", Intro: []string{"there"}})

	got := out.String()
	assert.Contains(t, got, "Hi")
	assert.NotContains(t, got, "Before you start", "no rows, no section header")
}
