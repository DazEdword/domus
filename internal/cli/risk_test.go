package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRiskRoot(t *testing.T, in io.Reader, out io.Writer) *RootCommand {
	t.Helper()
	root := NewRootCommand(NewViper(), VersionInfo{Version: "test"})
	root.in, root.out = in, out
	root.render = ui.NewPlain(out, in)
	return root
}

// testRemoteDir mirrors the remote_dir used by the cli test fixtures
// (fakeProject in cli_test.go and prodCfg below); assertions build their
// expectations from it.
const testRemoteDir = "/opt/testproject"

func prodCfg() *config.Deployment {
	return &config.Deployment{
		Name:        "prod",
		DisplayName: "production",
		RemoteUser:  "testuser",
		RemoteHost:  "2001:db8::1",
		RemoteDir:   testRemoteDir,
	}
}

func TestUpRiskRemoteProtected(t *testing.T) {
	r := upRisk("prod", prodCfg(), true)
	assert.True(t, r.prompt)
	assert.True(t, r.protected)
	assert.Equal(t, "prod (production)", r.title)
	assert.Equal(t, "deploy up (remote)", r.operation)
	assert.Equal(t, "rsync --delete of project files; docker compose pull + up -d", r.effect)
	assert.Equal(t, "testuser@2001:db8::1:"+testRemoteDir, r.target)
	assert.Empty(t, r.word)
}

func TestUpRiskLocalDevUnprompted(t *testing.T) {
	r := upRisk("dev", &config.Deployment{Name: "dev"}, false)
	assert.False(t, r.prompt)
	assert.False(t, r.protected)
	assert.Equal(t, "deploy up (local)", r.operation)
	assert.Empty(t, r.target)
}

func TestDestroyRiskGatedEverywhereWithWord(t *testing.T) {
	r := destroyRisk("dev", &config.Deployment{Name: "dev"})
	assert.True(t, r.prompt, "destroy is destructive for every environment")
	assert.Equal(t, "destroy", r.word)
	assert.False(t, r.protected)
	assert.Equal(t, "all services stopped AND data volumes permanently deleted", r.effect)

	rp := destroyRisk("prod", prodCfg())
	assert.True(t, rp.protected)
	assert.Equal(t, "prod (production)", rp.title)
}

func TestSecretsRisksKeyOffProtectedEnv(t *testing.T) {
	ed := secretsEditRisk("prod")
	assert.True(t, ed.prompt)
	assert.True(t, ed.protected)
	assert.Equal(t, "secrets edit", ed.operation)
	assert.Equal(t, "plaintext secrets will be shown in your editor", ed.effect)

	dd := secretsDecryptRisk("dev")
	assert.False(t, dd.prompt)
}

func TestApproveProtectedDeclines(t *testing.T) {
	var out bytes.Buffer
	root := newRiskRoot(t, strings.NewReader("n\n"), &out)

	ok, err := root.approve(upRisk("prod", prodCfg(), true), false)
	require.NoError(t, err)
	assert.False(t, ok)

	got := out.String()
	assert.Contains(t, got, "WARN: Protected environment: prod (production)")
	assert.Contains(t, got, "  Operation: deploy up (remote)")
	assert.Contains(t, got, "  Target:    testuser@2001:db8::1:"+testRemoteDir)
	assert.Contains(t, got, "  Effect:    rsync --delete of project files; docker compose pull + up -d")
	assert.Contains(t, got, "WARN: Cancelled")
}

func TestApproveProtectedConfirmed(t *testing.T) {
	var out bytes.Buffer
	root := newRiskRoot(t, strings.NewReader("y\n"), &out)

	ok, err := root.approve(upRisk("prod", prodCfg(), true), false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, out.String(), "WARN: Protected environment")
	assert.NotContains(t, out.String(), "Cancelled")
}

func TestApproveForceSkipsEverything(t *testing.T) {
	var out bytes.Buffer
	root := newRiskRoot(t, strings.NewReader(""), &out)

	ok, err := root.approve(upRisk("prod", prodCfg(), true), true)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, out.String())
}

func TestApproveUnpromptedRiskRunsThrough(t *testing.T) {
	var out bytes.Buffer
	root := newRiskRoot(t, strings.NewReader(""), &out)

	ok, err := root.approve(upRisk("dev", &config.Deployment{Name: "dev"}, false), false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, out.String())
}

func TestApproveTypedWord(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		wantOK bool
	}{
		{"exact word approves", "destroy\n", true},
		{"wrong word declines", "no\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			root := newRiskRoot(t, strings.NewReader(tc.input), &out)

			ok, err := root.approve(destroyRisk("dev", &config.Deployment{Name: "dev"}), false)
			require.NoError(t, err)
			assert.Equal(t, tc.wantOK, ok)

			got := out.String()
			assert.Contains(t, got, "Type 'destroy' to confirm:")
			// Unprotected risks skip the details block.
			assert.NotContains(t, got, "Protected environment")
			if tc.wantOK {
				assert.NotContains(t, got, "Cancelled")
			} else {
				assert.Contains(t, got, "WARN: Cancelled")
			}
		})
	}
}
