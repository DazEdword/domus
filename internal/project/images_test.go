package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
)

func TestImageRepo(t *testing.T) {
	cases := []struct {
		ref, want string
	}{
		{"caddy:2.11.3", "docker.io/library/caddy"},
		{"authelia/authelia:4.39.28", "docker.io/authelia/authelia"},
		{"ghcr.io/dazedword/caddy-desec:2.11.3", "ghcr.io/dazedword/caddy-desec"},
		{"ghcr.io/toeverything/affine", "ghcr.io/toeverything/affine"}, // tagless base
		{"tensorchord/vchord-postgres:pg16-v1.1.1", "docker.io/tensorchord/vchord-postgres"},
		{"registry.local:5000/img:v1", "registry.local:5000/img"},                                                      // registry port kept
		{"alpine@sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "docker.io/library/alpine"}, // digest stripped
		{"0.27.4", "docker.io/library/0.27.4"},                                                                         // a bare version still normalizes
		{"not a ref!!", "not a ref!!"},                                                                                 // invalid ref: returned unchanged
		{"", ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, imageRepo(tc.ref), tc.ref)
	}
}

func TestPlanImagePinsWithBaseline(t *testing.T) {
	defaults := map[string]string{
		"caddy":    "caddy:2.11.9",
		"authelia": "authelia/authelia:4.39.28",
		"immich":   "ghcr.io/immich-app/immich-server:v3.4.3",
		"brandnew": "example/brandnew:1.2.3",
	}
	baseline := map[string]string{
		"caddy":    "caddy:2.11.3",
		"authelia": "authelia/authelia:4.39.20",
		"immich":   "ghcr.io/immich-app/immich-server:v3.3.3",
		// brandnew intentionally absent: it is a newly bundled service.
	}
	current := map[string]string{
		"caddy":    "caddy:2.11.3", // untouched default -> bump
		"authelia": "authelia/authelia:4.39.20",
		"immich":   "ghcr.io/custom-mirror/immich:v9", // customized override -> preserve
		// brandnew absent, not tracked -> add
	}
	changes, preserved := PlanImagePins(current, baseline, defaults)

	byKey := map[string]PinChange{}
	for _, c := range changes {
		byKey[c.Key] = c
	}
	assert.Equal(t, "caddy:2.11.9", byKey["caddy"].To)
	assert.Equal(t, "authelia/authelia:4.39.28", byKey["authelia"].To)
	assert.True(t, byKey["brandnew"].NewlySet, "new service adopted")
	assert.Empty(t, byKey["brandnew"].From)
	assert.NotContains(t, byKey, "immich", "an override must not be bumped")
	assert.Equal(t, []string{"immich"}, preserved)
	// changes are emitted sorted by key for a deterministic diff.
	var order []string
	for _, c := range changes {
		order = append(order, c.Key)
	}
	assert.Equal(t, []string{"authelia", "brandnew", "caddy"}, order)
}

func TestPlanImagePinsLegacyRespectsMirrorAndVersionOnly(t *testing.T) {
	defaults := map[string]string{
		"kitchenowl_web":  "tombursch/kitchenowl-web:v0.9.1",
		"affine_revision": "0.28.0",
		"caddy":           "caddy:2.11.9",
	}
	current := map[string]string{
		"kitchenowl_web":  "tombursch/kitchenowl-web:v0.7.10", // stock repo, legacy -> rescue bump
		"affine_revision": "0.27.4",                           // not an image ref -> leave for now
		"caddy":           "registry.example/caddy:2.11.3",    // mirrored -> respect
	}
	changes, preserved := PlanImagePins(current, nil, defaults) // nil baseline = legacy

	byKey := map[string]PinChange{}
	for _, c := range changes {
		byKey[c.Key] = c
	}
	assert.Equal(t, "tombursch/kitchenowl-web:v0.9.1", byKey["kitchenowl_web"].To, "same-repo legacy pin rescued")
	assert.NotContains(t, byKey, "affine_revision", "can't tell override from default without a baseline")
	assert.NotContains(t, byKey, "caddy", "a mirrored image is never rewritten")
	assert.Equal(t, []string{"affine_revision", "caddy"}, preserved)
}

func TestPlanImagePinsRemovalRespected(t *testing.T) {
	defaults := map[string]string{"caddy": "caddy:2.11.9"}
	baseline := map[string]string{"caddy": "caddy:2.11.3"}
	// Key was tracked once, then the operator deleted it: do not resurrect it.
	changes, preserved := PlanImagePins(map[string]string{}, baseline, defaults)
	assert.Empty(t, changes)
	assert.Empty(t, preserved)
}

func TestPlanImagePinsEmptyValueIsUnset(t *testing.T) {
	current := ImagesMap(config.Images{Caddy: "caddy:2.11.3"}) // vaultwarden: ""
	defaults := map[string]string{
		"caddy":       "caddy:2.11.3",
		"vaultwarden": "vaultwarden/server:1.38.0",
	}

	changes, preserved := PlanImagePins(current, nil, defaults) // legacy install, no baseline
	require.Len(t, changes, 1)
	assert.Equal(t, PinChange{Key: "vaultwarden", To: "vaultwarden/server:1.38.0", NewlySet: true}, changes[0])
	assert.Empty(t, preserved)

	// A pin the baseline tracked and the operator then blanked reads as a
	// removal, matching the deleted-key rule.
	tracked := map[string]string{"vaultwarden": "vaultwarden/server:1.34.0"}
	changes, preserved = PlanImagePins(current, tracked, defaults)
	assert.Empty(t, changes)
	assert.Empty(t, preserved)
}

func TestWriteImagePinsEditsOnlyTheImagesBlock(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("..", "..", "project.sample.yaml"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, sample, 0o600))

	require.NoError(t, WriteImagePins(path, []PinChange{
		{Key: "kitchenowl_web", From: "tombursch/kitchenowl-web:v0.9.1", To: "tombursch/kitchenowl-web:v9.9.9"},
		{Key: "caddy", From: "caddy:2.11.3", To: "caddy:9.9.9"},
	}))

	// Reload through the real loader: the bumps landed and the file still validates.
	proj, err := (&config.Manager{}).Load(path)
	require.NoError(t, err)
	assert.Equal(t, "caddy:9.9.9", proj.Shared.Images.Caddy)
	assert.Equal(t, "tombursch/kitchenowl-web:v9.9.9", proj.Shared.Images.KitchenOwlWeb)

	written, err := os.ReadFile(path)
	require.NoError(t, err)
	got := string(written)

	// Comments and prettier-shaped flow maps survive untouched.
	assert.Contains(t, got, "# Domus — project source of truth (SAMPLE).")
	assert.Contains(t, got, "# Service hostnames (<subdomain>.<domain>)")
	assert.Contains(t, got, "caddy: { memory: 128M, cpus: \"0.5\" }")

	// The edit is surgical: exactly two lines differ from the original, and both
	// are images-block lines.
	diff := differingLines(string(sample), got)
	assert.Len(t, diff, 2, "only the two targeted image lines changed: %v", diff)
	for _, line := range diff {
		assert.True(t,
			strings.Contains(line, "kitchenowl-web:v9.9.9") || strings.Contains(line, "caddy:9.9.9"),
			"unexpected changed line: %q", line)
	}
}

func TestWriteImagePinsAppendsMissingKey(t *testing.T) {
	src := "shared:\n  images:\n    caddy: caddy:2.11.3\n  timezone: Etc/UTC\n"
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))

	require.NoError(t, WriteImagePins(path, []PinChange{{Key: "brandnew", To: "example/brandnew:1.2.3", NewlySet: true}}))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t,
		"shared:\n  images:\n    caddy: caddy:2.11.3\n    brandnew: example/brandnew:1.2.3\n  timezone: Etc/UTC\n",
		string(got), "new key appended inside the images block at child indent")
}

func TestWriteImagePinsNoChangesIsNoOp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, []byte("shared:\n  images:\n    caddy: caddy:2.11.3\n"), 0o600))
	before, _ := os.ReadFile(path)
	require.NoError(t, WriteImagePins(path, nil))
	after, _ := os.ReadFile(path)
	assert.Equal(t, before, after, "no changes must not rewrite the file")
}

func TestWriteImagePinsCreatesMissingImagesBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, []byte("shared:\n  timezone: Etc/UTC\n"), 0o600))

	require.NoError(t, WriteImagePins(path, []PinChange{{Key: "caddy", To: "caddy:2.11.9", NewlySet: true}}))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "shared:\n  timezone: Etc/UTC\n  images:\n    caddy: caddy:2.11.9\n", string(got),
		"a manifest predating the mapping gets one appended at the shared block's tail")
}

func TestWriteImagePinsCreatesMissingSharedBlock(t *testing.T) {
	src := "# header comment\nenvironments:\n  dev:\n    name: dev\n"
	path := filepath.Join(t.TempDir(), "project.yaml")
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))

	require.NoError(t, WriteImagePins(path, []PinChange{
		{Key: "vaultwarden", To: "vaultwarden/server:1.38.0", NewlySet: true},
		{Key: "caddy", To: "caddy:2.11.9", NewlySet: true},
	}))

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	want := "# header comment\nshared:\n  images:\n    caddy: caddy:2.11.9\n    vaultwarden: vaultwarden/server:1.38.0\n" +
		"environments:\n  dev:\n    name: dev\n"
	assert.Equal(t, want, string(got), "the shared.images mapping is created after the header comments")
}

// differingLines returns the set of lines present in b but not a.
func differingLines(a, b string) []string {
	in := map[string]bool{}
	for _, l := range strings.Split(a, "\n") {
		in[l] = true
	}
	var out []string
	for _, l := range strings.Split(b, "\n") {
		if !in[l] {
			out = append(out, l)
		}
	}
	return out
}
