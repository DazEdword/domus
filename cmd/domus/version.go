package main

import (
	"runtime/debug"

	"github.com/dazedword/domus/internal/cli"
)

const (
	devVersion     = "dev"
	sourceBuild    = "source"
	goInstallBuild = "go install"
	develVersion   = "(devel)"
)

// Stamped by -X at build time; see .goreleaser.yaml.
var (
	version = devVersion
	commit  string
	date    string
	builtBy = sourceBuild
)

// buildVersion resolves version metadata from ldflags and build info.
func buildVersion() cli.VersionInfo {
	v := cli.VersionInfo{Version: version, Commit: commit, Date: date, BuiltBy: builtBy}
	if info, ok := debug.ReadBuildInfo(); ok {
		v = resolveVersion(v, info)
	}
	return v
}

// resolveVersion fills fields that -ldflags left unset; injected values win.
func resolveVersion(v cli.VersionInfo, info *debug.BuildInfo) cli.VersionInfo {
	inferredVersion := unstamped(v.Version, devVersion)
	if inferredVersion {
		v.Version = moduleVersion(info)
	} else {
		v.Version = normalizeVersion(v.Version)
	}

	if info == nil {
		return v
	}

	revision := buildSetting(info, "vcs.revision")
	if v.Commit == "" {
		v.Commit = revision
	}
	if v.Date == "" {
		v.Date = buildSetting(info, "vcs.time")
	}

	// A tag without VCS data is a module install; checkouts carry vcs.revision.
	if unstamped(v.BuiltBy, sourceBuild) && inferredVersion && revision == "" && v.Version != devVersion {
		v.BuiltBy = goInstallBuild
	}

	return v
}

// moduleVersion returns the module tag, or "dev" when none is recorded.
func moduleVersion(info *debug.BuildInfo) string {
	if info == nil {
		return devVersion
	}
	switch mv := info.Main.Version; mv {
	case "", develVersion, devVersion:
		return devVersion
	default:
		return normalizeVersion(mv)
	}
}

// normalizeVersion strips a leading "v" from numeric tags.
func normalizeVersion(v string) string {
	if len(v) > 1 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// unstamped reports whether a field is empty or still at its default.
func unstamped(value, placeholder string) bool {
	return value == "" || value == placeholder
}

func buildSetting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}
