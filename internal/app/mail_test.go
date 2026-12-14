package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/notifications"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capturingMailUI records the typed summary the relay verify renders on
// top of recordingUI's line capture.
type capturingMailUI struct {
	recordingUI

	summaries []MailVerifySummary
}

func (u *capturingMailUI) ShowMailVerify(_ string, res MailVerifySummary) {
	u.summaries = append(u.summaries, res)
}

// mailProjectYAML: the three shapes the mail flow distinguishes — the
// mailpit capture box, an environment that deferred the relay, and one
// with coordinates but (in tests) no vault to decrypt.
const mailProjectYAML = `shared:
  subdomains: {}
environments:
  dev:
    name: dev
    compose:
      mailpit: true
  bare:
    name: bare
  relay:
    name: relay
    smtp:
      host: smtp.test.example
      port: 587
      user: hello@test.example
`

// fakeProber replays a scripted handshake report and captures the relay
// it was handed, so tests can pin what the credentials assembly passes
// down (password included, never rendered onward).
type fakeProber struct {
	rep notifications.Report
	err error
	got notifications.Relay
}

func (f *fakeProber) Verify(_ context.Context, r notifications.Relay) (notifications.Report, error) {
	f.got = r
	if f.err != nil {
		return notifications.Report{}, f.err
	}
	return f.rep, nil
}

func mailSession(t *testing.T) (*Session, *capturingMailUI) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte(mailProjectYAML), 0o600))
	ui := &capturingMailUI{}
	return &Session{Paths: project.At(root), UI: ui}, ui
}

func TestMailServiceRelayFor(t *testing.T) {
	m := &mailService{load: func(context.Context, env.EnvName) (*env.EnvConfig, error) {
		return &env.EnvConfig{SMTP: env.SMTPConfig{
			Host: "smtp.test", Port: "465", User: "hello@test", Password: "s3cr3t", Insecure: "true",
		}}, nil
	}}
	relay, err := m.relayFor(context.Background(), "relay")
	require.NoError(t, err)
	assert.Equal(t, notifications.Relay{Host: "smtp.test", Port: 465, User: "hello@test",
		Password: "s3cr3t", Insecure: true}, relay,
		"the vault's password and the insecure flag reach the prober intact")

	badPort := &mailService{load: func(context.Context, env.EnvName) (*env.EnvConfig, error) {
		return &env.EnvConfig{SMTP: env.SMTPConfig{Host: "smtp.test", Port: "smtp"}}, nil
	}}
	_, err = badPort.relayFor(context.Background(), "relay")
	require.ErrorContains(t, err, "not a port")
}

func TestMailVerifyFlowRendersTheVerifiedLadder(t *testing.T) {
	sess, ui := mailSession(t)
	cfg, err := sess.DeployService().ConfigFor("relay")
	require.NoError(t, err)

	rep := notifications.NewReport(notifications.Relay{Host: "smtp.test.example", Port: 587, User: "hello@test.example"})
	for _, s := range []notifications.Step{notifications.Resolve, notifications.Connect,
		notifications.Secure, notifications.Capabilities, notifications.Authenticate} {
		rep.Set(s, notifications.Passed, "ok")
	}
	fake := &fakeProber{rep: rep}
	m := &mailService{load: func(context.Context, env.EnvName) (*env.EnvConfig, error) {
		return &env.EnvConfig{SMTP: env.SMTPConfig{
			Host: "smtp.test.example", Port: "587", User: "hello@test.example", Password: "vault-secret",
		}}, nil
	}, prober: fake}

	require.NoError(t, mailVerifyFlow(context.Background(), ui, "relay", cfg, m))
	require.Len(t, ui.summaries, 1)
	assert.True(t, ui.summaries[0].Verified)
	assert.Equal(t, "smtp.test.example:587", ui.summaries[0].Endpoint)
	require.Len(t, ui.summaries[0].Rows, 5)
	assert.NotContains(t, fmt.Sprint(ui.summaries), "vault-secret",
		"the summary renders the verdict, never the credential")
	// The password flows to the prober that needs it — and nowhere else.
	assert.Equal(t, "vault-secret", fake.got.Password)
}

func TestMailVerifyBranches(t *testing.T) {
	s, ui := mailSession(t)

	t.Run("mailpit answers without a dial", func(t *testing.T) {
		require.NoError(t, MailVerify(context.Background(), s, "dev"))
		assert.Contains(t, ui.output(), "Mailpit is this environment's relay")
		assert.Empty(t, ui.summaries, "nothing was handshaked, nothing rendered")
	})

	t.Run("a deferred relay names the wizard", func(t *testing.T) {
		require.NoError(t, MailVerify(context.Background(), s, "bare"))
		out := ui.output()
		assert.Contains(t, out, "WARN: No SMTP relay is configured for bare",
			"the deferral must speak up, not stay silent")
		assert.Contains(t, out, "domus init", "the guidance names the completing command")
		assert.Contains(t, out, DocsSMTP, "and the guide")
		assert.Empty(t, ui.summaries)
	})

	t.Run("a relay with no vault reads no verdict, never a guess", func(t *testing.T) {
		require.NoError(t, MailVerify(context.Background(), s, "relay"))
		assert.Contains(t, ui.output(), "WARN: Relay probe reached no verdict",
			"the unverified verdict is stated, not swallowed")
		assert.Empty(t, ui.summaries, "no ladder ran, no ladder renders")
	})

	t.Run("an unknown environment is a hard error", func(t *testing.T) {
		require.Error(t, MailVerify(context.Background(), s, "ghost"))
	})
}

func TestMailProbeFastSkipsTheDial(t *testing.T) {
	s, _ := mailSession(t)
	rep, err := mailProbe(s, true)(context.Background(), "relay")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not probed (fast)")
	assert.False(t, rep.Passed())
}

func TestMailRowsFlattenTheFullLadder(t *testing.T) {
	rep := notifications.NewReport(notifications.Relay{Host: "smtp.test", Port: 587, User: "hello@test"})
	rep.Set(notifications.Resolve, notifications.Passed, "1.2.3.4")
	rep.Set(notifications.Connect, notifications.Failed, "connection refused")
	rep.SetAbove(notifications.Connect, "no connection")

	rows := mailRows(rep)
	require.Len(t, rows, 5, "the table renders every rung, answers and all")
	assert.Equal(t, "resolve", rows[0].Rung)
	assert.Equal(t, "passed", rows[0].State)
	assert.Equal(t, "authenticate", rows[4].Rung, "ladder order survives")
	assert.Equal(t, "skipped", rows[4].State)
}
