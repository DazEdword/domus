package project

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

func TestEstimateRAMFullStackTiers(t *testing.T) {
	// Small-tier cap sum (the vault included): 9472MB.
	est := EstimateRAM(nil, 0, false)
	assert.Equal(t, int64(1536), est.ByEntry[config.ServiceWiki])
	assert.Equal(t, int64(3072), est.ByEntry[config.ServicePhotos])
	assert.Equal(t, int64(1536), est.ByEntry["postgres"])
	assert.Equal(t, int64(512), est.ByEntry[config.ServicePasswords], "the vault ships with the stack")
	assert.Equal(t, int64(9472), est.TotalMB)

	// Large tier costs more.
	large := EstimateRAM(nil, 2, false)
	assert.Equal(t, int64(19392), large.TotalMB)
}

func TestEstimateRAMFollowsSelection(t *testing.T) {
	full := EstimateRAM(nil, 0, true)

	// Drive only: MariaDB, valkey, and restic remain.
	off := map[string]bool{"photos": false, "wiki": false, "accounting": false, "shopping": false, "calendar": false, "passwords": false}
	est := EstimateRAM(off, 0, true)
	assert.Contains(t, est.ByEntry, "seafile-db", "mariadb rides with drive")
	assert.NotContains(t, est.ByEntry, config.ServicePhotos)
	assert.Contains(t, est.ByEntry, "restic")
	assert.Equal(t, int64(3648), est.TotalMB)
	assert.Less(t, est.TotalMB, full.TotalMB)

	// Identity-only keeps postgres, caddy, authelia, and lldap.
	min := EstimateRAM(map[string]bool{"calendar": false, "photos": false, "drive": false, "wiki": false, "accounting": false, "shopping": false, "passwords": false}, 0, false)
	assert.NotContains(t, min.ByEntry, "valkey")
	assert.Contains(t, min.ByEntry, "postgres")
}

func TestAnswersRAMTracksLiveFields(t *testing.T) {
	a := NewAnswers(&config.Project{})
	assert.Equal(t, "small", a.RAM().TierName(), "the default 2-member family prices at the small tier")

	a.UserCount = 7
	a.SetService(config.ServiceDrive, false)
	est := a.RAM()
	assert.Equal(t, "large", est.TierName())
	assert.NotContains(t, est.ByEntry, "seafile-db")

	a.ResticRepository = "b2:bucket"
	assert.Contains(t, a.RAM().ByEntry, "restic")
}

func TestSummaryMemoryLine(t *testing.T) {
	a := NewAnswers(&config.Project{})
	summary := a.Summary()
	require.Contains(t, summary, "memory:")
	assert.Contains(t, summary, "caps")
	assert.Contains(t, summary, "small tier")
}

func TestSubdomainPromptsSkipDisabled(t *testing.T) {
	a := NewAnswers(&config.Project{})
	assert.False(t, a.SubdomainPromptHidden("drive"))

	a.SetService(config.ServiceDrive, false)
	a.SetService(config.ServiceCalendar, false)
	assert.True(t, a.SubdomainPromptHidden("drive"))
	assert.True(t, a.SubdomainPromptHidden("calendar"))
	assert.True(t, a.SubdomainPromptHidden("contacts"), "one switch owns both labels")
	assert.False(t, a.SubdomainPromptHidden("auth"), "mandatory services always get a hostname row")
	assert.False(t, a.SubdomainPromptHidden("photos"))
}
