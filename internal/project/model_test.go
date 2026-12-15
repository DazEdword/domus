package project

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

func TestAnswersUseExistingHostingValues(t *testing.T) {
	existing := &config.Project{
		Shared: config.Shared{
			Branding:    config.Branding{ProjectSlug: "cloud", ProjectName: "Family Cloud"},
			AppTimezone: "Europe/Berlin",
			Subdomains:  DefaultSubdomains(),
		},
		Environments: map[string]config.Deployment{
			"dev":  {Domain: "dev.home"},
			"prod": {Domain: "cloud.example", Realm: "Stale Realm", AdminEmail: "admin@cloud.example", RemoteHost: "203.0.113.10", RemoteUser: "deploy", RemotePort: "2222"},
		},
	}

	a := NewAnswers(existing)
	assert.Equal(t, "Family Cloud", a.Realm, "realm seeds from the project name, not from an environment")
	a.Hosting = HostingVPS
	a.Source = "prod"
	a.ApplySource(existing)

	assert.Equal(t, "cloud.example", a.Domain)
	assert.Equal(t, "Family Cloud", a.ProjectName, "an existing project.yaml still prefills its own name")
	assert.Equal(t, "Family Cloud", a.Realm, "ApplySource never stomps the realm")
	assert.Equal(t, "admin@cloud.example", a.AdminEmail)
	assert.Equal(t, "203.0.113.10", a.RemoteHost)
	assert.Equal(t, "2222", a.RemotePort)
	assert.Equal(t, "Europe/Berlin", a.Timezone)
}

func TestAnswersNeverOfferDevBackups(t *testing.T) {
	a := &Answers{Hosting: HostingVPS}
	assert.False(t, a.ShowLocalBackup())
	a.Hosting = HostingHomelab
	assert.True(t, a.ShowLocalBackup())
}

// The tests below cover the Answers behavior surface the huh engine (now
// the terminal path of init) delegates to: normalization, roster building,
// and the admin-grant question.

// TestGenerateRealmTracksTheNameUntilOverridden pins the branding rule:
// the realm starts equal to the project name, follows renames while it
// still matches the old name, and a hand-tuned realm survives renames —
// the same contract as the slug.
func TestGenerateRealmTracksTheNameUntilOverridden(t *testing.T) {
	t.Run("fresh project derives the realm", func(t *testing.T) {
		a := &Answers{ProjectName: "Family Cloud"}
		a.GenerateRealm("")
		assert.Equal(t, "Family Cloud", a.Realm)
	})
	t.Run("a derived realm follows a rename", func(t *testing.T) {
		a := &Answers{ProjectName: "New Cloud", Realm: "Old Cloud"}
		a.GenerateRealm("Old Cloud")
		assert.Equal(t, "New Cloud", a.Realm)
	})
	t.Run("a hand-tuned realm survives a rename", func(t *testing.T) {
		a := &Answers{ProjectName: "Renamed", Realm: "Homelab"}
		a.GenerateRealm("Old Name")
		assert.Equal(t, "Homelab", a.Realm)
	})
	t.Run("an unchanged name keeps the realm", func(t *testing.T) {
		a := &Answers{ProjectName: "Family Cloud", Realm: "Family Cloud"}
		a.GenerateRealm("Family Cloud")
		assert.Equal(t, "Family Cloud", a.Realm)
	})
}

func TestNormalizeFillsDerivedValues(t *testing.T) {
	a := &Answers{
		Hosting:          HostingVPS,
		ProjectSlug:      "cloud",
		Domain:           "cloud.test",
		SMTPEnabled:      true,
		SMTPHost:         " smtp.test ",
		SMTPPort:         "junk",
		ResticRepository: " NONE ",
		RemotePort:       "22s",
	}
	a.Normalize()

	assert.Equal(t, "admin@cloud.test", a.AdminEmail)
	assert.Equal(t, "admin@cloud.test", a.AcmeEmail)
	assert.Equal(t, config.DefaultTimezone, a.Timezone)
	assert.Equal(t, 1, a.UserCount, "empty roster floors at one member")
	assert.Equal(t, "smtp.test", a.SMTPHost)
	assert.Equal(t, "587", a.SMTPPort)
	assert.Equal(t, "hello@cloud.test", a.SMTPUser)
	assert.Equal(t, "", a.ResticRepository, "the none sentinel folds case- and space-insensitively")
	assert.Equal(t, "", a.LocalBackupMount, "a VPS never keeps a local copy")
	assert.Equal(t, "22", a.RemotePort, "junk ports normalize to the SSH default")
	assert.Equal(t, "root", a.RemoteUser)
	assert.Equal(t, "/opt/cloud", a.RemoteDir)
}

func TestNormalizeHomelabKeepsLocalBackupMount(t *testing.T) {
	a := &Answers{Hosting: HostingHomelab, ResticRepository: "b2:x", UserCount: 2}
	a.Normalize()
	assert.Equal(t, "/srv/backups", a.LocalBackupMount)
}

// TestGenerateSlugTracksTheNameUntilOverridden pins the derivation rule:
// generating is the default, overriding is permanent.
func TestGenerateSlugTracksTheNameUntilOverridden(t *testing.T) {
	t.Run("fresh project derives the slug", func(t *testing.T) {
		a := &Answers{ProjectName: "Family Cloud"}
		a.GenerateSlug("")
		assert.Equal(t, "family-cloud", a.ProjectSlug)
	})
	t.Run("a generated slug follows a rename", func(t *testing.T) {
		a := &Answers{ProjectName: "New Cloud", ProjectSlug: "old-cloud"}
		a.GenerateSlug("Old Cloud")
		assert.Equal(t, "new-cloud", a.ProjectSlug)
	})
	t.Run("a hand-tuned slug survives a rename", func(t *testing.T) {
		a := &Answers{ProjectName: "Renamed", ProjectSlug: "familycloud"}
		a.GenerateSlug("Old Name")
		assert.Equal(t, "familycloud", a.ProjectSlug)
	})
	t.Run("an unchanged name keeps the slug", func(t *testing.T) {
		a := &Answers{ProjectName: "Family Cloud", ProjectSlug: "family-cloud"}
		a.GenerateSlug("Family Cloud")
		assert.Equal(t, "family-cloud", a.ProjectSlug)
	})
}

func TestGenerateIDTracksTheNameUntilOverridden(t *testing.T) {
	t.Run("Jane Doe infers jane-doe", func(t *testing.T) {
		u := &UserAnswer{Name: "Jane Doe"}
		u.GenerateID("")
		assert.Equal(t, "jane-doe", u.ID)
	})
	t.Run("Jane alone infers jane", func(t *testing.T) {
		u := &UserAnswer{Name: "Jane"}
		u.GenerateID("")
		assert.Equal(t, "jane", u.ID)
	})
	t.Run("a generated login follows a rename", func(t *testing.T) {
		u := &UserAnswer{Name: "Jane Appleseed", ID: "jane-doe"}
		u.GenerateID("Jane Doe")
		assert.Equal(t, "jane-appleseed", u.ID)
	})
	t.Run("a hand-typed login survives a rename", func(t *testing.T) {
		u := &UserAnswer{Name: "Renamed", ID: "jd"}
		u.GenerateID("Jane Doe")
		assert.Equal(t, "jd", u.ID)
	})
	t.Run("a cleared name empties the suggestion", func(t *testing.T) {
		u := &UserAnswer{Name: "", ID: "jane-doe"}
		u.GenerateID("Jane Doe")
		assert.Equal(t, "", u.ID, "the prompt then insists on an answer")
	})
}

func TestNormalizeDerivesMissingSlug(t *testing.T) {
	a := &Answers{Hosting: HostingVPS, ProjectName: "New Cloud", Domain: "cloud.test", UserCount: 1}
	a.Normalize()
	assert.Equal(t, "new-cloud", a.ProjectSlug)
	assert.Equal(t, "/opt/new-cloud", a.RemoteDir, "the derived slug feeds every default")

	taken := &Answers{Hosting: HostingVPS, ProjectName: "New Cloud", ProjectSlug: "familycloud", Domain: "cloud.test", UserCount: 1}
	taken.Normalize()
	assert.Equal(t, "familycloud", taken.ProjectSlug, "Normalize never overrides a stored slug")
}

func TestUsersListSkipsEmptySlotsAndRebuildsEmails(t *testing.T) {
	a := &Answers{
		Domain:    "cloud.test",
		UserCount: 3,
		Users: []UserAnswer{
			{ID: "mom", Admin: true},
			{ID: "  "},
			{ID: "kid", Name: "Kid", Email: "kid@elsewhere.test"},
		},
	}
	users := a.UsersList()
	require.Len(t, users, 2)
	assert.Equal(t, "mom", users[0].DisplayName, "display name falls back to the id")
	assert.Equal(t, "mom@cloud.test", users[0].Email, "empty emails rebuild from id + domain")
	assert.Equal(t, []string{"admin", "family"}, users[0].Groups)
	assert.Equal(t, "kid@elsewhere.test", users[1].Email, "explicit emails are kept")
	assert.Equal(t, []string{"family"}, users[1].Groups)
}

func TestUsersListAdminGrantAppliesOnlyWithoutAdmin(t *testing.T) {
	none := &Answers{
		Domain:     "cloud.test",
		UserCount:  1,
		Users:      []UserAnswer{{ID: "mom"}, {ID: "dad"}},
		GrantAdmin: true,
	}
	users := none.UsersList()
	require.Len(t, users, 1)
	assert.Equal(t, []string{"admin", "family"}, users[0].Groups, "the review grant lands on the first user")

	taken := &Answers{
		Domain:     "cloud.test",
		UserCount:  2,
		Users:      []UserAnswer{{ID: "mom"}, {ID: "dad", Admin: true}},
		GrantAdmin: true,
	}
	takenUsers := taken.UsersList()
	require.Len(t, takenUsers, 2)
	assert.Equal(t, []string{"family"}, takenUsers[0].Groups, "grant is ignored when someone already admins")
}

func TestUsersListKeepSnapshotStripsCredentials(t *testing.T) {
	a := &Answers{
		KeepUsers: true,
		SeedUsers: []config.LLDAPUser{{ID: "ann", Password: "s3cret", Avatar: "ann.png", Groups: []string{"admin"}}},
	}
	users := a.UsersList()
	require.Len(t, users, 1)
	assert.Equal(t, "", users[0].Password)
	assert.Equal(t, "", users[0].Avatar)
	assert.Equal(t, "s3cret", a.SeedUsers[0].Password, "snapshot copies; never mutates the seed")
}

func TestVisibleUserCountClampsToSlots(t *testing.T) {
	assert.Equal(t, 1, (&Answers{}).VisibleUserCount())
	assert.Equal(t, MaxUsers, (&Answers{UserCount: 30}).VisibleUserCount())
}

func TestNeedsAdminGrantQuestion(t *testing.T) {
	a := &Answers{Domain: "cloud.test", UserCount: 1, Users: []UserAnswer{{ID: "mom"}, {ID: "dad"}}}
	require.True(t, a.NeedsAdminGrant())
	assert.Contains(t, a.AdminGrantPrompt(), `"mom"`)

	a.Users[0].Admin = true
	assert.False(t, a.NeedsAdminGrant(), "an explicit admin skips the question")
}

// --- characterization tests: pin the behavior the hosting/constants
// refactor touches, BEFORE the refactor changes its shape ---

func TestHostingEnvNameMapping(t *testing.T) {
	// One mapping now serves wizard defaulting, the summary line, and the
	// generated environment key — and it must agree with the canonical env
	// names every other package uses.
	assert.Equal(t, "homelab", HostingHomelab.EnvName())
	assert.Equal(t, "prod", HostingVPS.EnvName())

	proj, err := testSpec(HostingHomelab).Project()
	require.NoError(t, err)
	require.Contains(t, proj.Environments, HostingHomelab.EnvName())

	proj, err = testSpec(HostingVPS).Project()
	require.NoError(t, err)
	require.Contains(t, proj.Environments, HostingVPS.EnvName())
}

func TestDefaultHostingChoicePrefersPersonalizedFile(t *testing.T) {
	cases := []struct {
		name string
		envs map[string]config.Deployment
		want int
	}{
		{"fresh sample ships both", map[string]config.Deployment{"dev": {}, "homelab": {}, "prod": {}}, 0},
		{"homelab-only stays homelab", map[string]config.Deployment{"dev": {}, "homelab": {}}, 0},
		{"prod-only is personalized", map[string]config.Deployment{"dev": {}, "prod": {}}, 1},
		{"dev-only keeps historical default", map[string]config.Deployment{"dev": {}}, 0},
		{"no environments", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, defaultHostingChoice(&config.Project{Environments: tc.envs}))
		})
	}
}

func TestHostingFromChoiceMapsMenuIndices(t *testing.T) {
	for i, opt := range HostingOptions {
		assert.Equal(t, opt.Hosting, HostingFromChoice(i))
	}
	assert.Equal(t, HostingHomelab, HostingFromChoice(-1), "out of range falls back")
	assert.Equal(t, HostingHomelab, HostingFromChoice(99), "out of range falls back")
}

func TestToSpecSMTPBranches(t *testing.T) {
	enabled := &Answers{
		Hosting: HostingVPS, ProjectSlug: "cloud", Domain: "cloud.test",
		SMTPEnabled: true, SMTPHost: " smtp.test ", SMTPPort: "junk", SMTPUser: "hi@test",
		UserCount: 1, Users: []UserAnswer{{ID: "mom", Admin: true}},
	}
	spec := enabled.ToSpec(testBase())
	assert.Equal(t, "smtp.test", spec.SMTPHost)
	assert.Equal(t, 587, spec.SMTPPort, "junk ports fall back through Normalize before parsing")
	assert.Equal(t, "hi@test", spec.SMTPUser)

	disabled := &Answers{
		Hosting: HostingVPS, ProjectSlug: "cloud", Domain: "cloud.test",
		UserCount: 1, Users: []UserAnswer{{ID: "mom", Admin: true}},
	}
	spec = disabled.ToSpec(testBase())
	assert.Equal(t, "", spec.SMTPHost, "a deferred relay stays blank in the spec")
	assert.Equal(t, 0, spec.SMTPPort)
}

// The relay is mandatory, and the model carries that: a fresh wizard
// starts on the configure path, and a source environment that simply has
// no relay yet does NOT answer "defer" on the human's behalf.
func TestNewAnswersDefaultsTheRelayOn(t *testing.T) {
	existing := &config.Project{
		Shared: config.Shared{Branding: config.Branding{ProjectName: "Home", ProjectSlug: "home"}},
		Environments: map[string]config.Deployment{
			"homelab": {Name: "homelab", Domain: "cloud.test"},
		},
	}
	a := NewAnswers(existing)
	assert.True(t, a.SMTPEnabled, "outbound mail is required: the default is to configure it")

	a.ApplySource(existing)
	assert.True(t, a.SMTPEnabled, "a source env without a relay does not silently defer")

	// A usable relay keeps the answer yes and prefills the coordinates.
	seeded := &config.Project{
		Shared: existing.Shared,
		Environments: map[string]config.Deployment{
			"homelab": {Name: "homelab", Domain: "cloud.test",
				SMTP: config.SMTPConfig{Host: "smtp.test", Port: 587, User: "hi@test"}},
		},
	}
	a = NewAnswers(seeded)
	a.ApplySource(seeded)
	assert.True(t, a.SMTPEnabled)
	assert.Equal(t, "smtp.test", a.SMTPHost)
	assert.Equal(t, "587", a.SMTPPort)
	assert.Equal(t, "hi@test", a.SMTPUser)
}

// The review line for a deferred relay never reads like an absence: it
// states the requirement the deferral left open.
func TestDeferredRelaySummary(t *testing.T) {
	a := &Answers{Hosting: HostingVPS, Source: "prod", ProjectSlug: "cloud",
		Domain: "cloud.test", UserCount: 1, Users: []UserAnswer{{ID: "mom", Admin: true}}}
	a.Normalize()
	assert.Contains(t, a.Summary(), "smtp:       deferred — required")

	a.SMTPEnabled, a.SMTPHost, a.SMTPUser = true, "smtp.test", "hi@test"
	a.Normalize()
	assert.Contains(t, a.Summary(), "smtp:       smtp.test")
}

// TestSubdomainRowsFollowCanonicalCatalog pins the catalog↔rows contract that
// replaces the former duplicated DefaultSubdomains map: rows carry exactly
// the canonical services, in order, each defaulting its label to the key.
func TestSubdomainRowsFollowCanonicalCatalog(t *testing.T) {
	rows := subdomainRows(nil)
	require.Len(t, rows, len(canonicalServices))
	for i, key := range canonicalServices {
		assert.Equal(t, key, rows[i].Service, "rows keep catalog order")
		assert.Equal(t, key, rows[i].Label, "labels default to the service key")
	}

	custom := subdomainRows(map[string]string{"drive": "files"})
	require.Len(t, custom, len(canonicalServices))
	for _, row := range custom {
		want := row.Service
		if row.Service == "drive" {
			want = "files"
		}
		assert.Equal(t, want, row.Label)
	}
	// The derived map agrees with the catalog it was built from.
	assert.Len(t, DefaultSubdomains(), len(canonicalServices))
}

func TestSetUserCountFromInputFloorsJunk(t *testing.T) {
	a := &Answers{}
	a.SetUserCountFromInput(" 3 ")
	assert.Equal(t, 3, a.UserCount)
	a.SetUserCountFromInput("junk")
	assert.Equal(t, 1, a.UserCount, "non-numeric input floors at one member")
	a.SetUserCountFromInput("0")
	assert.Equal(t, 1, a.UserCount, "sub-1 floors at one member")
	a.SetUserCountFromInput("")
	assert.Equal(t, 1, a.UserCount)
}

func TestAdminGrantPromptSafeWithEmptyRoster(t *testing.T) {
	a := &Answers{Domain: "cloud.test", UserCount: 1, Users: []UserAnswer{{ID: ""}}}
	require.Empty(t, a.UsersList())
	assert.Contains(t, a.AdminGrantPrompt(), "first user", "no panic when every slot was declined")
}

func TestSummaryCoversKeyLines(t *testing.T) {
	a := &Answers{
		Hosting:          HostingVPS,
		Source:           "prod",
		ProjectSlug:      "cloud",
		Domain:           "cloud.test",
		AdminEmail:       "admin@cloud.test",
		UserCount:        1,
		Users:            []UserAnswer{{ID: "mom", Admin: true}},
		ResticRepository: "b2:cloud",
		RemoteUser:       "root",
		RemoteHost:       "203.0.113.10",
		RemotePort:       "22",
		RemoteDir:        "/opt/cloud",
	}
	s := a.Summary()
	assert.Contains(t, s, "project:    cloud")
	assert.Contains(t, s, "hosting:    vps -> environments dev + prod")
	assert.Contains(t, s, "based on:   prod (project.yaml)")
	assert.Contains(t, s, "domain:     cloud.test")
	assert.Contains(t, s, "backups:    b2:cloud")

	human := *a
	human.ProjectName = "Family Cloud"
	assert.Contains(t, human.Summary(), "project:    cloud — Family Cloud")
}
