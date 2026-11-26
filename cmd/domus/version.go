package main

import (
	"runtime/debug"

	"github.com/dazedword/domus/internal/cli"
)

// Declared defaults double as the "this build was never stamped" markers that
// resolveVersion looks for, so each must stay distinct from any value a real
// release would inject.
const (
	devVersion   = "dev"
	noneCommit   = "none"
	unknownDate  = "unknown"
	sourceBuild  = "source"
	develVersion = "(devel)"
)

// Stamped by -X at build time; see .goreleaser.yaml.
var (
	version = devVersion
	commit  = noneCommit
	date    = unknownDate
	builtBy = sourceBuild
)

// buildVersion describes the running build. GoReleaser stamps the tag through
// -ldflags, `go install module@version` records it in the binary's build info
// instead, and a hand-built checkout gets neither.
//
// The distinction is load-bearing rather than cosmetic: domus writes this value
// into .domus/state.json as AssetsVersion and later compares it against the
// running build to warn that a scaffold is stale. A binary that answers "dev"
// for every release keeps that comparison true forever, so the warning never
// fires and managed files drift silently behind the payload.
func buildVersion() cli.VersionInfo {
	v := cli.VersionInfo{Version: version, Commit: commit, Date: date, BuiltBy: builtBy}
	if info, ok := debug.ReadBuildInfo(); ok {
		v = resolveVersion(v, info)
	}
	return v
}

// resolveVersion fills only what -ldflags left unset. An injected value always
// wins, so a published release reports exactly the tag it was cut from even
// when the build info disagrees with it.
func resolveVersion(v cli.VersionInfo, info *debug.BuildInfo) cli.VersionInfo {
	// A build from a modified checkout keeps Go's "+dirty" suffix, so a scaffold
	// synced from uncommitted work never claims to match a clean tagged build.
	// Published releases are cut from a tagged tree and stamped by -ldflags, so
	// they never carry it.
	if unstamped(v.Version, devVersion) {
		v.Version = moduleVersion(info)
	} else {
		v.Version = normalizeVersion(v.Version)
	}

	if info == nil {
		return v
	}

	// Module builds from a proxy zip carry no VCS data, so commit and date
	// usually stay at their defaults; source builds get both from -buildvcs.
	if unstamped(v.Commit, noneCommit) {
		if revision := buildSetting(info, "vcs.revision"); revision != "" {
			v.Commit = revision
		}
	}
	if unstamped(v.Date, unknownDate) {
		if stamp := buildSetting(info, "vcs.time"); stamp != "" {
			v.Date = stamp
		}
	}

	return v
}

// moduleVersion is the version Go records in build info: the tag for a
// `go install module@version` install, and also for a checkout built at a tag,
// which Go derives from git itself (with a "+dirty" suffix if the tree has
// uncommitted work). "(devel)" is what's left when there is no tag to derive
// from, such as a shallow clone, and is not a release.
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

// normalizeVersion drops a tag's leading "v" so module-installed builds report
// the same string GoReleaser injects for {{.Version}}. Only a digit counts as a
// version, because "test" is a version string and not a misspelt tag.
func normalizeVersion(v string) string {
	if len(v) > 1 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// unstamped reports a field still holding its declared default, meaning the
// build never saw the matching -X flag.
func unstamped(value, placeholder string) bool {
	return value == "" || value == placeholder
}

// buildSetting reads an attribute the toolchain records on its own, such as
// vcs.revision or vcs.time.
func buildSetting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}
