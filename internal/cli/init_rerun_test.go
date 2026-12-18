package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// TestAccessibleRerunKeepsExistingAnswers drives the whole wizard with
// nothing but Enter presses against an existing project.yaml: every answer
// in the file must survive untouched.
// TestCountAnswerFloorsAndCaps pins the string mirror: the prompt refuses
// junk and out-of-cap numbers, and the fallbacks behind it floor and
// clamp without a terminal.
func TestCountAnswerFloorsAndCaps(t *testing.T) {
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{Accessible: true})}
	existing := &config.Project{Shared: project.DefaultBase()}
	f := newProjectFlow(w, project.NewAnswers(existing), existing)

	assert.NoError(t, f.validateCount(""))
	assert.NoError(t, f.validateCount("3"))
	assert.Error(t, f.validateCount("junk"))
	assert.Error(t, f.validateCount("13"), "the cap the model enforces is the cap the prompt refuses")

	f.count = "junk"
	assert.Equal(t, 1, f.visibleCount(), "junk floors at one member")
	f.count = "99"
	assert.Equal(t, project.MaxUsers, f.visibleCount())
}

func TestAccessibleRerunKeepsExistingAnswers(t *testing.T) {
	existing := &config.Project{
		Shared: config.Shared{
			Branding:    config.Branding{ProjectName: "Family Cloud", ProjectSlug: "familycloud"},
			AppTimezone: "Europe/Madrid",
			Subdomains:  project.DefaultSubdomains(),
		},
		Environments: map[string]config.Deployment{
			"homelab": {
				Domain: "cloud.example.org", AdminEmail: "mom@example.org", ACMEEmail: "certs@example.org",
				SMTP:       config.SMTPConfig{Host: "smtp.fastmail.com", Port: 465, User: "hello@example.org"},
				LLDAP:      config.LLDAPConfig{Users: []config.LLDAPUser{{ID: "mom", DisplayName: "Mom", Email: "mom@example.org", Groups: []string{"admin", "family"}}}},
				Restic:     config.ResticConfig{Repository: "b2:family"},
				Compose:    config.ComposeConfig{LocalBackupMount: "/mnt/backup"},
				RemoteHost: "203.0.113.7", RemoteUser: "deploy", RemotePort: "2222", RemoteDir: "/opt/familycloud",
			},
		},
	}

	var out strings.Builder
	w := &projectWizard{Session: forms.New(context.Background(), forms.Options{
		Accessible: true,
		Input:      strings.NewReader(strings.Repeat("\n", 22)),
		Output:     &out,
	})}
	a := project.NewAnswers(existing)
	seedTimezone(a, existing)
	flow := newProjectFlow(w, a, existing)
	require.NoError(t, flow.run())

	assert.Equal(t, "Family Cloud", a.ProjectName)
	assert.Equal(t, "familycloud", a.ProjectSlug)
	assert.Equal(t, "cloud.example.org", a.Domain, "blank Enter keeps the file's domain")
	assert.Equal(t, "mom@example.org", a.AdminEmail)
	assert.Equal(t, "certs@example.org", a.AcmeEmail)
	assert.Equal(t, "Europe/Madrid", a.Timezone)
	assert.Equal(t, "smtp.fastmail.com", a.SMTPHost)
	assert.Equal(t, "465", a.SMTPPort)
	assert.Equal(t, "b2:family", a.ResticRepository)
	assert.Equal(t, "/mnt/backup", a.LocalBackupMount)
	assert.Equal(t, "203.0.113.7", a.RemoteHost)
	assert.Equal(t, "deploy", a.RemoteUser)
	assert.Equal(t, "2222", a.RemotePort)
	require.Len(t, a.UsersList(), 1, "the seeded roster rides through")
	assert.Equal(t, "mom", a.UsersList()[0].ID)

	prompts := out.String()
	assert.Contains(t, prompts, "Primary domain [cloud.example.org]",
		"plain prompts show the value a blank Enter keeps")
	assert.Contains(t, prompts, "Where will this family cloud live? [homelab]")
	assert.Contains(t, prompts, "The choice decides DNS, TLS, and backups",
		"plain titles carry what styled forms show as Description")
	assert.Contains(t, prompts, "homelab: your own hardware in your local network (current)")
	assert.NotContains(t, prompts, "vps: remote cloud server (current)")
	assert.Contains(t, prompts, "How many family members will use domus? [1]",
		"the count answer is typed, not menu-picked")
	assert.NotContains(t, prompts, "12. twelve")
	assert.Contains(t, prompts, "Keep the existing user list (1 user)?", "plural follows the count")
}
