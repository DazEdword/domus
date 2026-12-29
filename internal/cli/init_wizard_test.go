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

// A cancelled context aborts at the next form boundary without writing.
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

// Blank keeps or defers the suggestion; typed wins; junk reaches Validate.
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
			"",           // hosting
			"Test Cloud", // name
			"",           // slug
			"cloud",      // invalid domain
			"cloud.example.test",
			"",         // realm
			"",         // admin email
			"",         // TLS email
			"",         // timezone
			"y",        // advanced service configuration
			"",         // calendar on
			"cal",      // calendar hostname
			"",         // contacts hostname
			"",         // photos on
			"",         // photos hostname
			"",         // drive on
			"",         // drive hostname
			"",         // wiki on
			"",         // wiki hostname
			"",         // accounting on
			"",         // accounting hostname
			"n",        // shopping off
			"",         // passwords on (default)
			"",         // passwords hostname
			"",         // auth hostname
			"n",        // defer SMTP
			"",         // member count
			"Jane Doe", // display name
			"", "", "", // login, email, admin
			"Jane",
			"", "", "n", // login, email, admin off
			"",                        // restic
			"",                        // local backup
			"192.168.1.2", "", "", "", // remote host
			"", // write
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
	assert.False(t, a.ServiceOn("shopping"), "the explicit 'n' on the services page sticks")
	assert.True(t, a.ServiceOn("photos"), "blank answers keep every other service on")
	assert.Equal(t, "cal", subdomainRow(a, "calendar").Label, "the merged hostname edit sticks")
	assert.False(t, a.StandardHostnames)
	assert.Contains(t, string(flow.rendered), "calendar: cal")
	assert.Equal(t, "jane", a.Users[1].ID, "Jane alone builds jane")
	assert.True(t, a.Users[0].Admin, "the first member pre-sets Administrator: Yes")
	assert.False(t, a.Users[1].Admin, "and only the first")
	assert.Equal(t, "admin@cloud.example.test", a.Users[0].Email,
		"the admin mailbox fills the first member")
	assert.Empty(t, a.Users[1].Email, "later members start blank")
	assert.False(t, a.NeedsAdminGrant(), "with the first member already admin there is nothing to grant")
	assert.NotEmpty(t, flow.rendered, "the confirmed review validated a real render")
}

// A roster with no admin is caught after Resolve settles logins.
func TestAdminGrantQuestionRidesTheReviewPhase(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input: strings.NewReader(strings.Join([]string{
			"",               // hosting
			"Grant Test", "", // name, slug
			"grant.example.test", "", "", "", "", // domain, realm, admin, TLS, timezone
			"",                 // advanced service configuration defaults to No
			"n",                // defer SMTP
			"1",                // one member
			"Kid", "", "", "n", // name, login, email, no admin
			"", "", // restic, local backup
			"10.0.0.9", "", "", "", // remote host
			"y", // grant admin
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

func TestServiceConfigurationGateDefaultsToNo(t *testing.T) {
	var out bytes.Buffer
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input:      strings.NewReader("\n"),
		Output:     &out,
	})}
	existing := &config.Project{Shared: project.DefaultBase()}
	a := project.NewAnswers(existing)
	flow := newProjectFlow(w, a, existing)

	require.NoError(t, flow.serviceConfig())
	assert.False(t, flow.advanced, "blank Enter keeps the default No")
	assert.Contains(t, out.String(), "Service configuration")
	assert.Contains(t, out.String(), "Run advanced app configuration?")
	assert.Contains(t, out.String(), "[y/N]")
	assert.True(t, a.ServiceOn("photos"), "the simple path leaves every optional app on")
	assert.True(t, a.StandardHostnames, "the simple path keeps recommended hostnames")
}

func TestServiceConfigurationAccessibleMergesHostnames(t *testing.T) {
	var out bytes.Buffer
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input: strings.NewReader(strings.Join([]string{
			"y",     // advanced
			"",      // calendar on
			"cal",   // calendar hostname
			"",      // contacts hostname
			"n",     // photos off (hostname prompt skipped)
			"n",     // drive off
			"n",     // wiki off
			"n",     // accounting off
			"n",     // shopping off
			"",      // passwords on (default)
			"",      // passwords hostname
			"login", // auth hostname
		}, "\n") + "\n"),
		Output: &out,
	})}
	existing := &config.Project{Shared: project.DefaultBase()}
	a := project.NewAnswers(existing)
	flow := newProjectFlow(w, a, existing)

	require.NoError(t, flow.serviceConfig())
	assert.Equal(t, "cal", subdomainRow(a, "calendar").Label)
	assert.Equal(t, "login", subdomainRow(a, "auth").Label)
	assert.False(t, a.ServiceOn("photos"))
	assert.NotContains(t, out.String(), "Hostname for photos",
		"disabled apps skip their hostname prompts")
	// The vault ships on: its hostname row appears without an opt-in, and the
	// default needs no key in the manifest (absence there means on).
	assert.True(t, a.ServiceOn("passwords"))
	assert.Contains(t, out.String(), "Hostname for passwords")
	assert.NotContains(t, a.ToSpec(project.DefaultBase()).Services, "passwords",
		"a default-on app is not written to the manifest")
}

func TestServiceConfigurationAdvancedPrefillsExisting(t *testing.T) {
	existing := &config.Project{Shared: config.Shared{
		Subdomains: map[string]string{"drive": "files"},
		Services:   map[string]bool{"photos": false},
	}}
	var out bytes.Buffer
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input:      strings.NewReader("y\n" + strings.Repeat("\n", 15)),
		Output:     &out,
	})}
	a := project.NewAnswers(existing)
	flow := newProjectFlow(w, a, existing)

	require.NoError(t, flow.serviceConfig())
	assert.False(t, a.ServiceOn("photos"), "a blank confirm keeps a disabled app off")
	assert.Equal(t, "files", subdomainRow(a, "drive").Label, "a blank hostname keeps the custom label")
	assert.False(t, a.StandardHostnames)
	assert.Contains(t, out.String(), "Enable Photos? [no]")
	assert.Contains(t, out.String(), "Hostname for drive [files]")
	assert.Contains(t, out.String(), "small tier")
	assert.NotContains(t, out.String(), "Hostname for photos",
		"disabled apps skip their hostname prompts")
}

// EOF leaves phase guards to refuse instead of writing a blank project.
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

// stubLoader serves a fixed project through ConfigLoader.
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

	// A blank answer keeps the pre-filled value.
	require.NoError(t, w.guardedInput("Primary domain", &domain, project.ValidateDomain).
		RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "cloud.example.com", domain)

	empty := ""
	require.NoError(t, w.guardedInput("Primary domain", &empty, project.ValidateDomain).
		RunAccessible(io.Discard, strings.NewReader("garbage\n")))
	assert.Equal(t, "garbage", empty)
	assert.Error(t, project.ValidateDomain(empty))
}
