package main

import (
	"runtime/debug"
	"testing"

	"github.com/dazedword/domus/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stampedInfo(version string, settings map[string]string) *debug.BuildInfo {
	info := &debug.BuildInfo{Main: debug.Module{Version: version}}
	for key, value := range settings {
		info.Settings = append(info.Settings, debug.BuildSetting{Key: key, Value: value})
	}
	return info
}

func TestResolveVersion(t *testing.T) {
	cases := []struct {
		name string
		in   cli.VersionInfo
		info *debug.BuildInfo
		want cli.VersionInfo
	}{
		{
			name: "ldflags win over build info",
			in: cli.VersionInfo{
				Version: "0.52.0",
				Commit:  "1f4c0a9d2e6b7a8c9d0e1f2a3b4c5d6e7f8a9b0c",
				Date:    "2026-11-20T10:00:00Z",
				BuiltBy: "goreleaser",
			},
			info: stampedInfo("v9.9.9", map[string]string{"vcs.revision": "deadbeef"}),
			want: cli.VersionInfo{
				Version: "0.52.0",
				Commit:  "1f4c0a9d2e6b7a8c9d0e1f2a3b4c5d6e7f8a9b0c",
				Date:    "2026-11-20T10:00:00Z",
				BuiltBy: "goreleaser",
			},
		},
		{
			name: "go install reports the module version",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v0.52.0", nil),
			want: cli.VersionInfo{Version: "0.52.0", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "an injected empty version still falls back",
			in:   cli.VersionInfo{Version: "", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v0.52.0", nil),
			want: cli.VersionInfo{Version: "0.52.0", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "a local checkout is not a release",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo(develVersion, map[string]string{"vcs.revision": "abc123", "vcs.time": "2026-11-26T09:00:00Z"}),
			want: cli.VersionInfo{Version: devVersion, Commit: "abc123", Date: "2026-11-26T09:00:00Z", BuiltBy: sourceBuild},
		},
		{
			name: "missing build info keeps the defaults",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("", nil),
			want: cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "no vcs data leaves commit alone",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v0.52.0", map[string]string{"-trimpath": "true"}),
			want: cli.VersionInfo{Version: "0.52.0", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "both channels report the same shape",
			in:   cli.VersionInfo{Version: "v0.52.0", Commit: noneCommit, Date: unknownDate, BuiltBy: "goreleaser"},
			info: nil,
			want: cli.VersionInfo{Version: "0.52.0", Commit: noneCommit, Date: unknownDate, BuiltBy: "goreleaser"},
		},
		{
			name: "pre-release tags normalize",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v1.0.0-beta.1", nil),
			want: cli.VersionInfo{Version: "1.0.0-beta.1", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "a word version is not a misspelt tag",
			in:   cli.VersionInfo{Version: "test", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v0.52.0", nil),
			want: cli.VersionInfo{Version: "test", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "a dirty checkout keeps Go's marker",
			in:   cli.VersionInfo{Version: devVersion, Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: stampedInfo("v0.52.0+dirty", map[string]string{"vcs.revision": "706bbbf6", "vcs.modified": "true"}),
			want: cli.VersionInfo{Version: "0.52.0+dirty", Commit: "706bbbf6", Date: unknownDate, BuiltBy: sourceBuild},
		},
		{
			name: "an injected dirty marker survives untouched",
			in:   cli.VersionInfo{Version: "0.52.0+dirty", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
			info: nil,
			want: cli.VersionInfo{Version: "0.52.0+dirty", Commit: noneCommit, Date: unknownDate, BuiltBy: sourceBuild},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveVersion(tc.in, tc.info))
		})
	}
}

// TestVersionNeverEmpty pins the precondition WarnStaleScaffold depends on. An
// empty version short-circuits that check the same way "dev" does, so every
// build has to report something.
func TestVersionNeverEmpty(t *testing.T) {
	require.NotEmpty(t, buildVersion().Version)
}

func TestNormalizeVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"v0.52.0", "0.52.0"},
		{"0.52.0", "0.52.0"},
		{"v1.0.0-rc.1", "1.0.0-rc.1"},
		{"dev", "dev"},
		{"v", "v"},
		{"", ""},
		{"version", "version"},
	}

	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			assert.Equal(t, tc.want, normalizeVersion(tc.in))
		})
	}
}
