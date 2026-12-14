package onboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/notifications"
	"github.com/dazedword/domus/internal/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newMailResolver builds the audit fixture (dev = mailpit, homelab =
// real relay block) with the mail seam wired to a scripted verdict.
func newMailResolver(t *testing.T, probe MailProbe) *Resolver {
	t.Helper()
	r := NewResolver(project.At(auditFixture(t)), "")
	r.LookPath = lookAll
	r.Control = fakeControl{rep: controlAllReady()}
	r.MailProbe = probe
	return r
}

// fullLadder lays out a complete report whose authenticate rung carries
// the interesting verdict; the rungs below it are all passed.
func fullLadder(auth notifications.Finding) notifications.Report {
	rep := notifications.NewReport(notifications.Relay{Host: "smtp.example", Port: 587, User: "hello@example"})
	for _, s := range []notifications.Step{notifications.Resolve, notifications.Connect,
		notifications.Secure, notifications.Capabilities} {
		rep.Set(s, notifications.Passed, "fine")
	}
	rep.Set(notifications.Authenticate, auth.Status, auth.Detail)
	return rep
}

func TestCheckMailVerdicts(t *testing.T) {
	def := byID[Mail]

	t.Run("mailpit is done without a dial", func(t *testing.T) {
		calls := 0
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			calls++
			return notifications.Report{}, nil
		})
		row := r.checkMail(context.Background(), def, "dev")
		assert.Equal(t, Done, row.Status)
		assert.Equal(t, "mailpit captures this environment's mail", row.Detail)
		assert.Zero(t, calls, "the capture box is the relay; nothing to dial")
	})

	t.Run("verified relay is done, naming its identity", func(t *testing.T) {
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			return fullLadder(notifications.Finding{
				Step: notifications.Authenticate, Status: notifications.Passed, Detail: "relay accepted hello@example"}), nil
		})
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Done, row.Status)
		assert.Contains(t, row.Detail, "relay verified: smtp.example:587")
		assert.Contains(t, row.Detail, "relay accepts hello@example")
		assert.Empty(t, row.Hint)
	})

	t.Run("refused credentials are missing with the vault hint", func(t *testing.T) {
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			return fullLadder(notifications.Finding{
				Step:   notifications.Authenticate,
				Status: notifications.Failed,
				Detail: "relay refused the credentials (535 invalid)",
			}), nil
		})
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "authenticate: relay refused the credentials")
		assert.Equal(t, "domus secrets edit -e homelab", row.Hint)
		assert.True(t, Failed(row), "a broken relay must fail --strict")
	})

	t.Run("a broken address is missing with the wizard hint", func(t *testing.T) {
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			rep := notifications.NewReport(notifications.Relay{Host: "smtp.exmple", Port: 587})
			rep.Set(notifications.Resolve, notifications.Failed, "nothing answers for smtp.exmple")
			rep.SetAbove(notifications.Resolve, "does not resolve")
			return rep, nil
		})
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Missing, row.Status)
		assert.Contains(t, row.Detail, "resolve: nothing answers")
		assert.Equal(t, "domus init", row.Hint)
	})

	t.Run("a probe that cannot speak is unverified, hintless", func(t *testing.T) {
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			return notifications.Report{}, errors.New("the relay did not answer")
		})
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "probe unavailable")
		assert.Empty(t, row.Hint, "no verdict, no advertised command")
	})

	t.Run("unwired build reports no verdict", func(t *testing.T) {
		r := newMailResolver(t, nil)
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Unverified, row.Status)
		assert.Contains(t, row.Detail, "not checked by this build")
	})

	t.Run("un-entered environments defer their dial", func(t *testing.T) {
		r := newMailResolver(t, func(context.Context, string) (notifications.Report, error) {
			return fullLadder(notifications.Finding{Step: notifications.Authenticate, Status: notifications.Passed}), nil
		})
		r.Active = func(e string) bool { return e == "dev" }
		row := r.checkMail(context.Background(), def, "homelab")
		assert.Equal(t, Deferred, row.Status)
		assert.Empty(t, row.Hint)
	})
}

// The unconfigured half is pure project.yaml fact: Missing with the
// wizard hint, stated even before the walk enters — no dial happened.
func TestCheckMailUnconfiguredIsMissing(t *testing.T) {
	root := writeProjectYAML(t, `shared:
  branding:
    project_name: Bare Home
    project_slug: barehome
  subdomains: {}
environments:
  homelab:
    name: homelab
`)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "deploy", "env"), 0o755))

	r := NewResolver(project.At(root), "")
	r.LookPath = lookAll
	r.Control = fakeControl{rep: controlAllReady()}
	row := r.checkMail(context.Background(), byID[Mail], "homelab")
	assert.Equal(t, Missing, row.Status)
	assert.Contains(t, row.Detail, "no SMTP relay")
	assert.Contains(t, row.Detail, "password resets")
	assert.Equal(t, "domus init", row.Hint)
}

// A project that does not load yields no verdict, not a fabricated
// missing row.
func TestCheckMailNoProject(t *testing.T) {
	root := writeProjectYAML(t, "environments:\n  dev:\n broken: {[\n")
	r := NewResolver(project.At(root), missingUserCfg(t))
	row := r.checkMail(context.Background(), byID[Mail], "dev")
	assert.Equal(t, Unverified, row.Status)
	assert.Contains(t, row.Detail, "config unavailable")
}
