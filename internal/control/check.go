package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// miseInstallHint points at the official bootstrap. domus never runs it:
// bootstrapping the toolchain installer is the user's explicit call.
const miseInstallHint = "install mise: https://mise.jdx.dev/installing-mise.html (brew install mise | curl https://mise.run | sh)"

// Check verifies this machine against the project's mise.toml and system fallbacks
func (s *Service) Check(ctx context.Context) Report {
	var rep Report

	p := s.probeMise(ctx)
	project, merr := s.LoadProjectManifest()
	projectOK := merr == nil

	var tools []Row
	// storeProblem, when set, is why mise's own install state could not be
	// read — carried into the mise row instead of a duplicate second row,
	// with mise's raw multi-line stderr flattened to one honest sentence.
	if p.usable {
		installed, err := s.miseInstalled(ctx)
		if err != nil {
			p.storeProblem = storeProblemText(err)
			installed = nil
		}
		for _, t := range project.Tools {
			tools = append(tools, s.checkMiseTool(ctx, t, installed))
		}
	} else {
		// No usable mise: the PATH is all there is. Native copies can
		// only ever be Notices (unpinned, unmanaged); absent is the
		// honest Missing.
		for _, t := range project.Tools {
			tools = append(tools, s.checkNativeTool(ctx, t))
		}
	}

	// mise row first, its severity earned by the tool rows under it.
	rep.Rows = append(rep.Rows, s.miseRow(p, tools, projectOK))
	rep.Rows = append(rep.Rows, s.manifestRow(projectOK, p.usable))
	rep.Rows = append(rep.Rows, tools...)
	if p.usable && projectOK {
		// Drift is judged against a manifest that exists: an absent file
		// already reads Missing with the generating command as its hint —
		// piling "every pin is not requested" notes on top would be noise.
		s.checkManifestDrift(&rep, project)
	}

	s.checkSystemTools(ctx, &rep)
	return rep
}

// miseProbe is what Check learned about mise before judging any tool:
// whether it exists, whether it is current enough to own the pinned
// toolchain, its version, and (filled by Check once the store is read)
// why the install state could not be read.
type miseProbe struct {
	ver          string
	found        bool
	usable       bool
	storeProblem string
}

// probeMise answers the mise facts without committing to a row verdict:
// found is "mise is on PATH", usable is "it is current enough to own the
// pinned toolchain". The row's severity comes from miseRow, once the tool
// verdicts exist.
func (s *Service) probeMise(ctx context.Context) miseProbe {
	if _, err := s.LookPath("mise"); err != nil {
		return miseProbe{}
	}
	p := miseProbe{found: true}
	ver, err := s.miseVersion(ctx)
	if err != nil {
		return p // present, version unreadable
	}
	p.ver = ver
	p.usable = atLeast(ver, miseFloor)
	return p
}

// miseRow turns the probe into the report's first row. Absent mise is the
// blocking prerequisite only when it is actually NEEDED at this moment:
// something the manifest pins went unmet (only mise can fill it) or the
// manifest itself awaits realization. A machine whose PATH already
// answers every pinned tool reads a Notice instead — domus projects on a
// devcontainer with native sops/age are prepared, just not pinned.
func (s *Service) miseRow(p miseProbe, tools []Row, manifestOK bool) Row {
	if !p.found {
		needed := !manifestOK
		for _, t := range tools {
			if t.Status == Missing {
				needed = true
				break
			}
		}
		if needed {
			return Row{
				Tool: "mise", Status: Missing, Requested: "≥" + miseFloor,
				Detail: "not found on PATH — the pinned tools it owns are unmet",
				Hint:   miseInstallHint,
			}
		}
		return Row{
			Tool: "mise", Status: Notice, Requested: "≥" + miseFloor,
			Detail: "not installed — every pinned tool answers natively for now, nothing is version-managed here",
			Hint:   miseInstallHint,
		}
	}
	if !p.usable {
		if p.ver == "" {
			return Row{Tool: "mise", Status: Notice, Requested: "≥" + miseFloor, Source: "system",
				Detail: "installed but its version is unreadable", Hint: "mise --version"}
		}
		return Row{Tool: "mise", Status: Notice, Found: p.ver, Requested: "≥" + miseFloor, Source: "system",
			Detail: "older than the pinned backends require — installs may misresolve", Hint: "mise self-update"}
	}
	if p.storeProblem != "" {
		return Row{Tool: "mise", Status: Notice, Found: p.ver, Requested: "≥" + miseFloor, Source: "system",
			Detail: p.storeProblem, Hint: "domus control install"}
	}
	return Row{Tool: "mise", Status: Ready, Found: p.ver, Requested: "≥" + miseFloor, Source: "system"}
}

// isUntrustedStore reports the fresh-project failure mode: mise refuses a
// config nobody trusted yet, and only an interactive run can say so.
// Every caller keys its recovery on this one predicate, so a change in
// mise's wording is fixed once.
func isUntrustedStore(err error) bool {
	return err != nil && strings.Contains(err.Error(), "not trusted")
}

// storeProblemText turns a failed `mise ls` into one honest sentence:
// the fresh-project case (generated mise.toml not trusted yet — only
// interactive mise prompts about it) names the completing command instead
// of pasting mise's multi-line stderr wall into a report row.
func storeProblemText(err error) string {
	if isUntrustedStore(err) {
		return "this project's " + ManifestName + " is not trusted by mise yet — the toolchain cannot be read or realized"
	}
	return "install state unreadable: " + brief(err)
}

// manifestRow renders the mise.toml row (with its shell-activation note)
// from the load that Check already performed.
func (s *Service) manifestRow(projectOK bool, miseUsable bool) Row {
	if !projectOK {
		detail := "no control-node manifest in the project root"
		if _, err := s.LoadProjectManifest(); err != nil && !errors.Is(err, ErrManifestMissing) {
			detail = brief(err)
		}
		return Row{Tool: ManifestName, Status: Missing, Detail: detail, Hint: "domus env generate"}
	}
	status := Ready
	detail, hint := "", ""
	if miseUsable {
		if s.activatedInShell() {
			detail = "shell integration active"
		} else {
			status = Notice
			detail = "mise not activated in this shell — domus and 'mise exec' resolve the tools, but a bare 'sops' in your terminal will not"
			hint = `eval "$(mise activate ` + shellName(s.Getenv("SHELL")) + `)"`
		}
	}
	return Row{Tool: ManifestName, Status: status, Detail: detail, Hint: hint}
}

// checkNativeTool judges one pinned tool with no usable mise: PATH only,
// where nothing native is the error and anything native is a warning.
func (s *Service) checkNativeTool(ctx context.Context, t ToolRequest) Row {
	row := Row{Tool: t.Name(), Requested: t.Pin}
	if native := s.probeNative(ctx, t); native != "" {
		row.Status, row.Found, row.Source = Notice, native, "native"
		row.Detail = "found on PATH, outside the pinned toolchain — install mise and 'domus control install' to pin it"
		row.Hint = "domus control install"
		return row
	}
	row.Status = Missing
	row.Detail = "absent from PATH (and mise is unavailable to provide it)"
	row.Hint = miseInstallHint
	return row
}

// checkMiseTool judges one mise-managed tool: mise first, then PATH.
func (s *Service) checkMiseTool(ctx context.Context, t ToolRequest, installed map[string][]installedEntry) Row {
	row := Row{Tool: t.Name(), Requested: t.Pin}
	for _, e := range installed[t.Key] {
		if !e.Installed {
			continue
		}
		if e.Version == t.Pin {
			row.Status, row.Found, row.Source = Ready, e.Version, "mise"
			if e.Version != e.RequestedVersion {
				row.Status, row.Detail = Notice, fmt.Sprintf(
					"installed %s but mise was asked for %s", e.Version, e.RequestedVersion)
			}
			return row
		}
		// mise holds a different version than the pin requests.
		row.Status, row.Found, row.Source = Notice, e.Version, "mise"
		row.Detail = "installed version differs from the project pin"
		row.Hint = "domus control install"
		return row
	}

	// Not in mise at all: fall back to the machine's PATH, but never to a
	// pass — a native copy sits outside the toolchain domus subprocesses
	// run, and its version is self-reported (sops notwithstanding).
	if native := s.probeNative(ctx, t); native != "" {
		row.Status, row.Found, row.Source = Notice, native, "native"
		row.Detail = "found on PATH but not mise-managed — 'domus control install' adds the pinned copy your project will run"
		row.Hint = "domus control install"
		return row
	}
	row.Status = Missing
	row.Detail = "absent from mise and from PATH"
	row.Hint = "domus control install"
	return row
}

// probeNative reports a PATH copy's version, or "" when the executable is
// absent or unparseable ("" keeps the caller on the "missing" verdict:
// what is there is unknown, and unknown cannot satisfy a pin).
func (s *Service) probeNative(ctx context.Context, t ToolRequest) string {
	if _, err := s.LookPath(t.Exec); err != nil {
		return ""
	}
	out, err := s.Exec.RunWithOutput(ctx, t.Exec, "--version")
	if err != nil {
		return ""
	}
	return extractVersion(out)
}

// checkManifestDrift compares the project's requests against this
// binary's canonical pins: older or customized entries are a Notice naming
// the refresh command, never a blocker.
func (s *Service) checkManifestDrift(rep *Report, project Manifest) {
	canonical, err := Canonical()
	if err != nil {
		rep.Rows = append(rep.Rows, Row{Tool: "manifest", Status: Notice, Detail: brief(err)})
		return
	}
	var diffs []string
	for _, want := range canonical.Tools {
		got, ok := project.Tool(want.Key)
		switch {
		case !ok:
			diffs = append(diffs, want.Name()+" pinned "+want.Pin+" is not requested here")
		case got.Pin != want.Pin:
			diffs = append(diffs, fmt.Sprintf("%s pinned %s, this build wants %s", want.Name(), got.Pin, want.Pin))
		}
	}
	for _, got := range project.Tools {
		if _, ok := canonical.Tool(got.Key); !ok {
			diffs = append(diffs, got.Key+"="+got.Pin+" is not a domus tool (kept as requested)")
		}
	}
	if len(diffs) == 0 {
		return
	}
	rep.Rows = append(rep.Rows, Row{
		Tool: "manifest", Status: Notice,
		Detail: strings.Join(diffs, "; "),
		Hint:   "domus upgrade refreshes mise.toml, or accept the custom pins",
	})
}

// checkSystemTools probes git/rsync on PATH against their floors. They
// live outside mise by design: present-but-old is a warning, absent is an
// error naming the package manager's command.
func (s *Service) checkSystemTools(ctx context.Context, rep *Report) {
	pm, pmOK := s.detectPkgManager()
	for _, t := range systemTools {
		row := Row{Tool: t.Name, Requested: "≥" + t.Min}
		path, err := s.LookPath(t.Name)
		if err != nil {
			row.Status = Missing
			row.Detail = "not found on PATH"
			if pmOK {
				if line, ok := installCommand(pm, t); ok {
					row.Hint = line
				} else {
					row.Hint = "no known " + pm.ID + " package for " + t.Name
				}
			} else {
				row.Hint = "install " + t.Name + " with your package manager"
			}
			rep.Rows = append(rep.Rows, row)
			continue
		}
		out, err := s.Exec.RunWithOutput(ctx, t.Name, "--version")
		ver := extractVersion(out)
		switch {
		case err != nil || ver == "":
			row.Status, row.Found, row.Source = Notice, "", "system"
			row.Detail = "found at " + path + " but its version is unreadable"
		case atLeast(ver, t.Min):
			row.Status, row.Found, row.Source = Ready, ver, "system"
		default:
			row.Status, row.Found, row.Source = Notice, ver, "system"
			row.Detail = "older than " + t.Min + " — domus relies on features that may be absent"
			if line, ok := installCommand(pm, t); pmOK && ok {
				row.Hint = "upgrade: " + line
			}
		}
		rep.Rows = append(rep.Rows, row)
	}
}

func shellName(shellEnv string) string {
	if i := strings.LastIndex(shellEnv, "/"); i >= 0 {
		shellEnv = shellEnv[i+1:]
	}
	if shellEnv == "" {
		return "zsh-or-bash"
	}
	return shellEnv
}

// brief flattens an error onto one line, matching the checklist voice.
func brief(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}
