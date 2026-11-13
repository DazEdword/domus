// Package assets holds the distribution payload the CLI bakes into its own
// binary: the templates/ tree (manifest + .tmpl files) and the static/ tree
// of tool-owned deploy files copied verbatim into every project. Releases
// ship content and code as one artifact, so a file can never disagree with
// the code that interprets it — `akalule upgrade` refreshes a project by
// updating the binary, nothing else.
//
// Layout contract (internal/assets/templates/manifest.yaml):
//   - template: paths are relative to templates/
//   - copy:     paths are relative to static/, and their output defaults to
//     the same project-relative path — static/ mirrors the deploy/ layout,
//     so a copy entry is just the deploy path of the file or directory.
//     Permission bits live in the manifest's `mode` field: embed storage is
//     read-only and carries no exec bits.
package assets

import "embed"

// FS is the payload root: templates/ and static/.
//
//go:embed all:templates all:static
var FS embed.FS
