package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"charm.land/huh/v2"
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

// TestSuggestionInputKeepsAndDerives pins the prompt-layer half of the
// derive-from-blank contract: a blank keeps a pre-filled answer, a typed
// answer overrides, junk survives the line reader (huh's accessible
// runner returns whatever it last read) only to be refused by the
// belt-and-braces project.Spec guard — and a blank on an empty field is
// nothing until Resolve applies the live suggestion.
func TestSuggestionInputKeepsAndDerives(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{Accessible: true})}
	slug := func(a *project.Answers) *huh.Input {
		return w.suggestionInput("Project slug", &a.ProjectSlug, a.DefaultSlug, a, project.ValidateSlug)
	}

	seeded := &project.Answers{ProjectName: "Family Cloud", ProjectSlug: "familycloud"}
	require.NoError(t, slug(seeded).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "familycloud", seeded.ProjectSlug, "empty line must keep the pre-filled slug")

	require.NoError(t, slug(seeded).RunAccessible(io.Discard, strings.NewReader("better-slug\n")))
	assert.Equal(t, "better-slug", seeded.ProjectSlug)

	require.NoError(t, slug(seeded).RunAccessible(io.Discard, strings.NewReader("Bad Slug!\n")))
	assert.Equal(t, "Bad Slug!", seeded.ProjectSlug)
	err := project.Spec{ProjectSlug: seeded.ProjectSlug, ProjectName: "x", Domain: "d.test",
		AdminEmail: "a@d.test", Hosting: project.HostingVPS,
		Users: []config.LLDAPUser{{ID: "mom"}}}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project slug")

	fresh := &project.Answers{ProjectName: "Family Cloud"}
	require.NoError(t, slug(fresh).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Empty(t, fresh.ProjectSlug, "a blank answer takes nothing yet")
	fresh.Resolve()
	assert.Equal(t, "family-cloud", fresh.ProjectSlug, "the commit boundary applies the suggestion")
}

func TestIdentityScreensValidateAndPrefill(t *testing.T) {
	orig := detectTimezone
	t.Cleanup(func() { detectTimezone = orig })
	detectTimezone = func() (string, bool) { return "Europe/Lisbon", true }

	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input: strings.NewReader(strings.Join([]string{
			"",           // hosting: the select keeps the pre-set model
			"Test Cloud", // name
			"",           // slug accepts the generated suggestion
			"cloud",      // domain: single label — refused, re-prompted
			"cloud.example.test",
			"",         // realm keeps the project name
			"",         // admin email — Enter accepts admin@cloud.example.test
			"",         // TLS email — Enter accepts the admin answer
			"",         // timezone — Enter keeps the detected zone
			"",         // standard hostnames
			"n",        // SMTP: defer — the mandatory relay, postponed with a warning
			"",         // member count: the select keeps 2
			"Jane Doe", // display name leads, login is suggested from it
			"", "", "", // login accepts jane-doe; email accepts the admin pre-fill; admin pre-set Yes
			"Jane",
			"", "", "n", // login accepts jane; email blank; admin off
			"",                        // restic empty: backups disabled
			"",                        // local backup mount (homelab asks; blank is fine)
			"192.168.1.2", "", "", "", // remote host, user/port/dir defaults
			"", // review: write (no admin grant needed)
		}, "\n") + "\n"),
		Output: io.Discard,
	})}

	a := project.NewAnswers(&config.Project{Shared: project.DefaultBase()})
	seedTimezone(a, &config.Project{Shared: project.DefaultBase()})
	flow := newProjectFlow(w, a, &config.Project{Shared: project.DefaultBase()})
	require.NoError(t, flow.run())

	assert.Equal(t, "cloud.example.test", a.Domain)
	assert.Equal(t, "Test Cloud", a.Realm, "the blank realm took the project-name suggestion")
	assert.Equal(t, "admin@cloud.example.test", a.AdminEmail,
		"blank admin accepts the domain-derived suggestion")
	assert.Equal(t, "admin@cloud.example.test", a.AcmeEmail,
		"the admin answer IS the TLS registration suggestion")
	assert.Equal(t, "Europe/Lisbon", a.Timezone, "the machine zone rode through untouched")
	assert.False(t, a.SMTPEnabled, "the explicit 'n' deferral is honored")
	assert.Contains(t, a.Summary(), "smtp:       deferred — required",
		"the review never reads the relay as optional")

	assert.Equal(t, "jane-doe", a.Users[0].ID, "the login id is built from the display name")
	assert.Equal(t, "jane", a.Users[1].ID, "Jane alone builds jane")
	assert.True(t, a.Users[0].Admin, "the first member pre-sets Administrator: Yes")
	assert.False(t, a.Users[1].Admin, "and only the first")
	assert.Equal(t, "admin@cloud.example.test", a.Users[0].Email,
		"the admin mailbox fills the first member")
	assert.Empty(t, a.Users[1].Email, "later members start blank")
	assert.False(t, a.NeedsAdminGrant(), "with the first member already admin there is nothing to grant")
	assert.NotEmpty(t, flow.rendered, "the confirmed review validated a real render")
}

// TestAdminGrantQuestionRidesTheReviewPhase pins the phase move: a roster
// whose every member declined the Administrator confirm is caught after
// Resolve settled the logins, and the grant answer lands on the first one.
func TestAdminGrantQuestionRidesTheReviewPhase(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input: strings.NewReader(strings.Join([]string{
			"",               // hosting
			"Grant Test", "", // name, slug suggestion
			"grant.example.test", "", "", "", "", // domain, realm/admin/acme/timezone suggestions
			"",                 // standard hostnames
			"n",                // defer SMTP
			"1",                // one member (select: option "1")
			"Kid", "", "", "n", // name; login and email suggestions; NO admin
			"", "", // restic, local mount
			"10.0.0.9", "", "", "", // remote host; user/port/dir defaults
			"y", // review: grant admin to the first login
			"",  // write
		}, "\n") + "\n"),
		Output: io.Discard,
	})}
	existing := &config.Project{Shared: project.DefaultBase()}
	a := project.NewAnswers(existing)
	flow := newProjectFlow(w, a, existing)
	require.NoError(t, flow.run())

	require.Equal(t, "kid", a.Users[0].ID, "the grant prompt named a settled login")
	assert.True(t, a.GrantAdmin, "the review asked, the answer stuck")
	users := a.UsersList()
	require.Len(t, users, 1)
	assert.Contains(t, users[0].Groups, "admin", "the grant reaches the built roster")
}

// TestEOFLeavesThePhaseGuardsToRefuse pins the dead-terminal path across
// whole phases: line prompts answer EOF with the current value, so an
// unanswered required field surfaces as the inter-phase guard refusing to
// settle — never as a silently blank project.yaml.
func TestEOFLeavesThePhaseGuardsToRefuse(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input:      strings.NewReader(""),
		Output:     io.Discard,
	})}
	existing := &config.Project{Shared: project.DefaultBase()}
	flow := newProjectFlow(w, project.NewAnswers(existing), existing)

	err := flow.run()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "input closed while answering")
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
