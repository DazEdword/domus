package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

func TestValidateDomain(t *testing.T) {
	for _, good := range []string{
		"example.com", "cloud.example.com", "dev.home", "a-b.example.co",
		"x1.example.io", "sub-1.sub-2.example.com", strings.Repeat("a", 63) + ".com",
	} {
		require.NoError(t, ValidateDomain(good), good)
	}
	for _, bad := range []string{
		"", " ", "EXAMPLE.COM", "example", "example.com.", ".example.com",
		"https://example.com", "example.com:443", "example.com/path", "*.example.com",
		"192.168.1.10", "bad slug.example", "-bad.example", "bad-.example",
		"a..b", "under_score.example.com", strings.Repeat("a", 64) + ".com",
		"cloud.example.com ",
	} {
		assert.Error(t, ValidateDomain(bad), "must reject %q", bad)
	}
}

func TestValidateTimezone(t *testing.T) {
	for _, bad := range []string{"", "Local", "Not/AZone", "/usr/share/zoneinfo/Etc/UTC", "..", "Europe Madrid"} {
		assert.Error(t, ValidateTimezone(bad), "must reject %q", bad)
	}
	// Loadable named zones depend on tzdata; "UTC" is special-cased by
	// the runtime itself, so that assertion is always live.
	assert.NoError(t, ValidateTimezone("UTC"))
	if _, err := time.LoadLocation("Europe/Madrid"); err != nil {
		t.Skip("no IANA tzdata on this host")
	}
	for _, good := range []string{"Etc/UTC", "Europe/Madrid", "America/Sao_Paulo"} {
		require.NoError(t, ValidateTimezone(good), good)
	}
}

func TestValidateEmail(t *testing.T) {
	for _, good := range []string{"a@d.test", "admin@cloud.example.org", "o+m@sub.example.co.uk"} {
		require.NoError(t, ValidateEmail(good), good)
	}
	for _, bad := range []string{"", "nope", "a@b", "a b@c.com", "@c.com", "a@@c.com",
		"a@c..com", "a b", strings.Repeat("x", 250) + "@d.com"} {
		assert.Error(t, ValidateEmail(bad), "must reject %q", bad)
	}
}

func TestValidateHost(t *testing.T) {
	for _, good := range []string{
		"smtp.gmail.com", "smtp.example.net", "mailpit", "localhost",
		"192.168.1.10", "127.0.0.1", "::1", "fe80::1", "mail-1.lan",
	} {
		require.NoError(t, ValidateHost(good), good)
	}
	for _, bad := range []string{
		"", " ", "SMTP.Gmail.COM", "smtp.gmail.com:587", "smtp gmail.com",
		"https://smtp.test", "smtp.test/path", "[::1]", "user@smtp.test",
		".smtp.test", "smtp.test.", "a..b", "-bad.test", "bad-.test",
		"under_score.test", strings.Repeat("a", 64) + ".test", "smtp.test ",
	} {
		assert.Error(t, ValidateHost(bad), "must reject %q", bad)
	}
}

func TestValidatePort(t *testing.T) {
	for _, good := range []string{"25", "465", "587", " 587 ", "2525", "65535"} {
		require.NoError(t, ValidatePort(good), good)
	}
	for _, bad := range []string{"", " ", "0", "-1", "65536", "99999", "smtp", "587a", "5 87"} {
		assert.Error(t, ValidatePort(bad), "must reject %q", bad)
	}
}

// TestSpecValidateGuardsSharedWithPrompts pins the doctrine: whatever the
// wizard prompts for must satisfy the SAME guards the generator runs.
func TestSpecValidateGuardsSharedWithPrompts(t *testing.T) {
	base := func() Spec {
		return Spec{
			ProjectSlug: "family", ProjectName: "Family", Domain: "cloud.example",
			AdminEmail: "admin@cloud.example", Hosting: HostingVPS,
			Users: []config.LLDAPUser{{ID: "mom"}},
		}
	}
	require.NoError(t, base().Validate())

	bad := base()
	bad.Domain = "192.168.1.10"
	assert.ErrorContains(t, bad.Validate(), "domain")

	bad = base()
	bad.Timezone = "Local"
	assert.ErrorContains(t, bad.Validate(), "timezone")

	// An empty timezone is the loader's documented default, not junk.
	bad = base()
	bad.Timezone = ""
	require.NoError(t, bad.Validate())

	bad = base()
	bad.AdminEmail = "nope"
	assert.ErrorContains(t, bad.Validate(), "admin email")

	bad = base()
	bad.SMTPHost = "smtp.test:587"
	bad.SMTPPort = 587
	assert.ErrorContains(t, bad.Validate(), "smtp host")
}

// TestDetectTimezone pins the contract, not the machine: whatever the
// detection offers must satisfy the prompt guard, and "Local" must never
// pass as an answer.
func TestDetectTimezone(t *testing.T) {
	zone, ok := DetectTimezone()
	t.Logf("detected: %q ok=%v", zone, ok)
	if !ok {
		return // the honest "no guess" answer is always allowed
	}
	require.NoError(t, ValidateTimezone(zone), "detected zone %q must load", zone)
	assert.NotEqual(t, "Local", zone)
}

// TestZoneNameFromLocaltime freezes the OS-symlink half of detection
// against a fixture tree: the symlink under zoneinfo answers with its
// zone name; everything else (plain file, out-of-tree link, unresolvable
// name) declines.
func TestZoneNameFromLocaltime(t *testing.T) {
	root := t.TempDir()
	zoneinfo := filepath.Join(root, "zoneinfo")
	require.NoError(t, os.MkdirAll(filepath.Join(zoneinfo, "Etc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(zoneinfo, "Etc", "UTC"), []byte("TZif"), 0o644))

	etc := filepath.Join(root, "etc")
	require.NoError(t, os.MkdirAll(etc, 0o755))
	linked := filepath.Join(etc, "localtime")
	require.NoError(t, os.Symlink(filepath.Join("..", "zoneinfo", "Etc", "UTC"), linked))
	assert.Equal(t, "Etc/UTC", mustZone(t, linked, zoneinfo))

	plain := filepath.Join(etc, "plain")
	require.NoError(t, os.WriteFile(plain, []byte("TZif"), 0o644))
	_, ok := zoneNameFromLocaltime(plain, zoneinfo)
	assert.False(t, ok, "a copied file carries no zone name")

	elsewhere := filepath.Join(root, "elsewhere")
	require.NoError(t, os.MkdirAll(elsewhere, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(elsewhere, "clock"), []byte("TZif"), 0o644))
	alien := filepath.Join(etc, "alien")
	require.NoError(t, os.Symlink(filepath.Join("..", "elsewhere", "clock"), alien))
	_, ok = zoneNameFromLocaltime(alien, zoneinfo)
	assert.False(t, ok, "a link out of the zoneinfo tree is not a zone name")

	garbage := filepath.Join(etc, "garbage")
	require.NoError(t, os.Symlink(filepath.Join("..", "zoneinfo", "Etc", "Nowhere"), garbage))
	_, ok = zoneNameFromLocaltime(garbage, zoneinfo)
	assert.False(t, ok, "a name tzdata cannot resolve is not detected")
}

func mustZone(t *testing.T, localtime, zoneinfo string) string {
	t.Helper()
	name, ok := zoneNameFromLocaltime(localtime, zoneinfo)
	require.True(t, ok, "symlinked zone must be detected")
	return name
}
