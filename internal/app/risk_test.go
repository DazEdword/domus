package app

import (
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRiskSession(replies ...string) (*Session, *recordingUI) {
	ui := &recordingUI{replies: replies}
	return &Session{EnvName: "dev", UI: ui}, ui
}

func prodCfg() *config.Deployment {
	return &config.Deployment{
		Name:        "prod",
		DisplayName: "production",
		RemoteUser:  "testuser",
		RemoteHost:  "2001:db8::1",
		RemoteDir:   remoteDir,
	}
}

func TestUpRiskRemoteProtected(t *testing.T) {
	r := UpRisk("prod", prodCfg(), true)
	assert.True(t, r.Prompt)
	assert.True(t, r.Protected)
	assert.Equal(t, "prod (production)", r.Title)
	assert.Equal(t, "deploy up (remote)", r.Operation)
	assert.Equal(t, "rsync --delete of project files; docker compose pull + up -d", r.Effect)
	assert.Equal(t, "testuser@2001:db8::1:"+remoteDir, r.Target)
	assert.Empty(t, r.Word)
}

func TestUpRiskLocalDevUnprompted(t *testing.T) {
	r := UpRisk("dev", &config.Deployment{Name: "dev"}, false)
	assert.False(t, r.Prompt)
	assert.False(t, r.Protected)
	assert.Equal(t, "deploy up (local)", r.Operation)
	assert.Empty(t, r.Target)
}

func TestDestroyRiskGatedEverywhereWithWord(t *testing.T) {
	r := DestroyRisk("dev", &config.Deployment{Name: "dev"})
	assert.True(t, r.Prompt, "destroy is destructive for every environment")
	assert.Equal(t, "destroy", r.Word)
	assert.False(t, r.Protected)
	assert.Equal(t, "all services stopped AND data volumes permanently deleted", r.Effect)

	rp := DestroyRisk("prod", prodCfg())
	assert.True(t, rp.Protected)
	assert.Equal(t, "prod (production)", rp.Title)
}

func TestSecretsRisksKeyOffProtectedEnv(t *testing.T) {
	ed := SecretsEditRisk("prod")
	assert.True(t, ed.Prompt)
	assert.True(t, ed.Protected)
	assert.Equal(t, "secrets edit", ed.Operation)
	assert.Equal(t, "plaintext secrets will be shown in your editor", ed.Effect)

	dd := SecretsDecryptRisk("dev")
	assert.False(t, dd.Prompt)
}

func TestApproveProtectedDeclines(t *testing.T) {
	sess, ui := newRiskSession("n")

	ok, err := sess.Approve(UpRisk("prod", prodCfg(), true), false)
	require.NoError(t, err)
	assert.False(t, ok)

	got := ui.output()
	assert.Contains(t, got, "WARN: Protected environment: prod (production)")
	assert.Contains(t, got, "  Operation: deploy up (remote)")
	assert.Contains(t, got, "  Target:    testuser@2001:db8::1:"+remoteDir)
	assert.Contains(t, got, "  Effect:    rsync --delete of project files; docker compose pull + up -d")
	assert.Contains(t, got, "WARN: Cancelled")
}

func TestApproveProtectedConfirmed(t *testing.T) {
	sess, ui := newRiskSession("y")

	ok, err := sess.Approve(UpRisk("prod", prodCfg(), true), false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, ui.output(), "WARN: Protected environment")
	assert.NotContains(t, ui.output(), "Cancelled")
}

func TestApproveForceSkipsEverything(t *testing.T) {
	sess, ui := newRiskSession()

	ok, err := sess.Approve(UpRisk("prod", prodCfg(), true), true)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, ui.output())
}

func TestApproveUnpromptedRiskRunsThrough(t *testing.T) {
	sess, ui := newRiskSession()

	ok, err := sess.Approve(UpRisk("dev", &config.Deployment{Name: "dev"}, false), false)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, ui.output())
}

func TestApproveTypedWord(t *testing.T) {
	cases := []struct {
		name   string
		reply  string
		wantOK bool
	}{
		{"exact word approves", "destroy", true},
		{"wrong word declines", "no", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sess, ui := newRiskSession(tc.reply)

			ok, err := sess.Approve(DestroyRisk("dev", &config.Deployment{Name: "dev"}), false)
			require.NoError(t, err)
			assert.Equal(t, tc.wantOK, ok)

			got := ui.output()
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
