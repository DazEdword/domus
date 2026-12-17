package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// The shared form machinery (themes, line prompts, the await race, the
// invisible-default input) lives in internal/forms and is pinned by its
// own tests. These cover what this package adds on top of it.

// TestRunCancelledContextAbortsEveryForm pins requirement #1: a cancelled
// context (SIGINT from main's signal.NotifyContext) aborts the wizard at
// the very next form boundary — no terminal IO, no writes.
func TestRunCancelledContextAbortsEveryForm(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	paths := project.At(t.TempDir())
	loader := stubLoader{proj: &config.Project{Shared: project.DefaultBase()}}

	res, err := runProjectWizard(ctx, paths, loader, forms.Options{Accessible: true})
	require.ErrorIs(t, err, forms.ErrAborted)
	assert.Nil(t, res)
	assert.NoFileExists(t, paths.ProjectFile, "a cancelled wizard never writes project.yaml")
}

// TestAccessibleSlugAnswerKeepsCurrent pins the project-specific layer on
// top of the shared required-input semantics: an empty line in a required
// slug prompt keeps the stored slug, a typed answer overrides, and a junk
// slug survives the line reader (huh's accessible runner returns whatever
// it last read) only to be refused by the belt-and-braces project.Spec guard —
// nothing invalid ever reaches project.yaml.
func TestAccessibleSlugAnswerKeepsCurrent(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{Accessible: true})}

	slug := "familycloud"
	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "familycloud", slug, "empty line must keep the pre-filled slug")

	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("better-slug\n")))
	assert.Equal(t, "better-slug", slug)

	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("Bad Slug!\n")))
	assert.Equal(t, "Bad Slug!", slug)
	err := project.Spec{ProjectSlug: slug, ProjectName: "x", Domain: "d.test",
		AdminEmail: "a@d.test", Hosting: project.HostingVPS,
		Users: []config.LLDAPUser{{ID: "mom"}}}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project slug")
}

func TestIdentityScreensValidateAndPrefill(t *testing.T) {
	orig := detectTimezone
	t.Cleanup(func() { detectTimezone = orig })
	detectTimezone = func() (string, bool) { return "Europe/Lisbon", true }

	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input: strings.NewReader(strings.Join([]string{
			"Test Cloud", // name
			"",           // slug keeps the generated one
			"",           // hosting keeps the default choice
			"cloud",      // domain: single label — refused, re-prompted
			"cloud.example.test",
			"",         // realm keeps the project name
			"",         // admin email — Enter keeps admin@cloud.example.test
			"",         // TLS email — Enter keeps the admin answer
			"",         // timezone — Enter keeps the detected zone
			"",         // standard hostnames
			"n",        // SMTP: defer — the mandatory relay, postponed with a warning
			"",         // user count keeps 2
			"Jane Doe", // display name leads, login is built from it
			"", "", "", // login keeps derived jane-doe; email keeps the admin pre-fill; admin pre-set Yes
			"Jane",
			"", "", "", // login keeps derived jane; email blank; admin off
			"",                        // restic empty: backups disabled
			"",                        // local backup mount (homelab asks; blank is fine)
			"192.168.1.2", "", "", "", // remote host, user/port/dir defaults
		}, "\n") + "\n"),
		Output: io.Discard,
	})}

	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	seedTimezone(a, &config.Project{Shared: project.DefaultBase()})
	flow := newProjectFlow(w, a, &config.Project{Shared: project.DefaultBase()})
	require.NoError(t, w.Wizard(flow.steps()...))

	assert.Equal(t, "cloud.example.test", a.Domain)
	assert.Equal(t, "admin@cloud.example.test", a.AdminEmail,
		"blank admin keeps the domain-derived suggestion")
	assert.Equal(t, "admin@cloud.example.test", a.AcmeEmail,
		"the admin answer IS the TLS registration suggestion")
	assert.Equal(t, "Europe/Lisbon", a.Timezone, "the machine zone rode through untouched")
	assert.False(t, a.SMTPEnabled, "the explicit 'n' deferral is honored")
	assert.Contains(t, a.Summary(), "smtp:       deferred — required",
		"the review never reads the relay as optional")

	assert.Equal(t, "jane-doe", a.Users[0].ID, "the login id is inferred from the display name")
	assert.Equal(t, "jane", a.Users[1].ID, "Jane alone infers jane")
	assert.True(t, a.Users[0].Admin, "the first member pre-sets Administrator: Yes")
	assert.False(t, a.Users[1].Admin, "and only the first")
	assert.Equal(t, "admin@cloud.example.test", a.Users[0].Email,
		"the admin email pre-fills the first member's mailbox")
	assert.Empty(t, a.Users[1].Email, "later members start blank")
	assert.False(t, a.NeedsAdminGrant(), "with the first member already admin there is nothing to grant")
}

// stubLoader serves a fixed project through the ConfigLoader seam so Run
// can be exercised without a checkout.
type stubLoader struct {
	proj *config.Project
	err  error
}

func (s stubLoader) Load(string) (*config.Project, error) { return s.proj, s.err }

func TestSeedTimezone(t *testing.T) {
	orig := detectTimezone
	t.Cleanup(func() { detectTimezone = orig })

	detectTimezone = func() (string, bool) { return "Europe/Lisbon", true }
	a := &project.Answers{Timezone: "Etc/UTC"}
	seedTimezone(a, &config.Project{Shared: project.DefaultBase()})
	assert.Equal(t, "Europe/Lisbon", a.Timezone, "detected zone prefills the fresh prompt")

	detectTimezone = func() (string, bool) { return "", false }
	a = &project.Answers{Timezone: "Etc/UTC"}
	seedTimezone(a, &config.Project{Shared: project.DefaultBase()})
	assert.Equal(t, "", a.Timezone, "no guess must not masquerade as an answer")

	a = &project.Answers{Timezone: "Asia/Tokyo"}
	seedTimezone(a, &config.Project{Shared: config.Shared{AppTimezone: "Asia/Tokyo"}})
	assert.Equal(t, "Asia/Tokyo", a.Timezone, "the file outranks the machine")
}

func TestMailSectionNeverCollectsThePassword(t *testing.T) {
	var out bytes.Buffer
	w := &projectWizard{
		Session: forms.New(context.Background(), forms.Options{
			Accessible: true,
			Input:      strings.NewReader("y\nsmtp.test\n587\nhello@cloud.test\n"),
			Output:     &out,
		}),
	}
	existing := &config.Project{Shared: project.DefaultBase()}
	a := project.NewAnswers(existing)
	a.SMTPEnabled = true
	a.SMTPPort = project.DefaultSMTPPort
	a.Domain = "cloud.test"
	f := newProjectFlow(w, a, existing)
	require.NoError(t, w.Wizard(f.mail()...))
	assert.Equal(t, "smtp.test", a.SMTPHost)
	assert.Contains(t, out.String(), "Keep the app password at hand",
		"the settings screen itself carries the later-stage handoff note")
	assert.Contains(t, out.String(), "domus secrets edit -e homelab")
	assert.NotContains(t, out.String(), "Paste", "no prompt ever asks the wizard for the password")
}

func TestGuardedInputRejectsUntilValid(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{Accessible: true})}

	domain := "start.example.test"
	require.NoError(t, w.guardedInput("Primary domain", &domain, project.ValidateDomain).
		RunAccessible(io.Discard, strings.NewReader("bad slug.example\n192.168.1.5\ncloud.example.com\n")))
	assert.Equal(t, "cloud.example.com", domain)

	// A blank answer keeps the pre-filled value — that is how an
	// auto-detected zone survives a plain Enter.
	require.NoError(t, w.guardedInput("Primary domain", &domain, project.ValidateDomain).
		RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "cloud.example.com", domain)

	empty := ""
	require.NoError(t, w.guardedInput("Primary domain", &empty, project.ValidateDomain).
		RunAccessible(io.Discard, strings.NewReader("garbage\n")))
	assert.Equal(t, "garbage", empty)
	assert.Error(t, project.ValidateDomain(empty))
}
