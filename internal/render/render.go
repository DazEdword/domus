// Package render generates environment-specific deploy files from the
// embedded payload (internal/assets: templates/ + static/) and the
// project.yaml source of truth. Generated files are projections: hand edits
// are lost on the next run, and `env generate --check` (CI) detects any
// drift. Every file the plan covers is applied through the scaffold sync
// protocol (see apply): content we wrote before is refreshed, content the
// user edited is never clobbered silently, and each run records a baseline
// in .domus/state.json so the next run can tell the two apart.
package render

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/dazedword/domus/internal/assets"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/state"
	"gopkg.in/yaml.v3"
)

// GeneratedMarker is prepended as a comment to every generated file that
// supports comments (manifest `header` field).
const GeneratedMarker = "GENERATED from project.yaml by `domus env generate` — do not edit."

// ConflictSuffix tags the staged copy of a conflicted managed file:
// deploy/x/y.yml → deploy/x/y.yml.domus-new.
const ConflictSuffix = ".domus-new"

// entry is one payload-to-output mapping in templates/manifest.yaml. A
// entry renders (template), copies verbatim (copy), or only prepares the
// tree (ensure_dirs); template and copy are mutually exclusive.
type entry struct {
	Template string `yaml:"template"`
	// Copy is a path inside the embedded static/ tree — project-relative
	// by default (static/ mirrors the deploy/ layout), overridable via
	// Output. Directories are copied recursively.
	Copy   string `yaml:"copy,omitempty"`
	Output string `yaml:"output"`
	// Mode is the octal permission bits for a copy entry: embed storage is
	// read-only and carries no exec bits, so the manifest records what the
	// payload cannot. Default 0644; mounted scripts declare 755 here.
	Mode   string   `yaml:"mode,omitempty"`
	Header string   `yaml:"header"`
	Envs   []string `yaml:"envs,omitempty"`
	// For names a collection in Data.Collections to expand into one file per
	// item (item exposed to the template/output-path as .Item).
	For string `yaml:"for,omitempty"`
	// EnsureDirs lists directories (relative, {{env}}-substituted) to create
	// even when empty — e.g. prod LLDAP bootstrap dirs mounted by compose.
	EnsureDirs []string `yaml:"ensure_dirs,omitempty"`
	// Scope "shared" renders the entry once (Data.Shared only, Env empty) for
	// env-agnostic files like the base docker-compose.yml; default "env".
	Scope string `yaml:"scope,omitempty"`
}

type manifest struct {
	Entries []entry `yaml:"entries"`
}

// Data is the root value passed to every template.
type Data struct {
	Env         string
	Shared      config.Shared
	Cfg         config.Deployment
	Collections map[string][]any
}

// planned is a payload file (or directory) awaiting write or comparison.
// mode carries the permission bits a copy entry must reproduce (rendered
// files always land 0644; copied files take the manifest's mode field).
type planned struct {
	path    string
	content []byte
	dir     bool
	mode    os.FileMode
}

// GenerateResult reports what Generate wrote for one environment.
type GenerateResult struct {
	Env       string
	Files     []string   // project-relative paths of the files written
	Conflicts []Conflict // managed files whose local edits were preserved
}

// DriftEntry is one planned file (or directory) that does not match disk.
type DriftEntry struct {
	Path   string // project-relative path
	Reason string // drift kind, e.g. "missing directory" or "drift"
}

// Message formats the entry for line-style presenters.
func (e DriftEntry) Message() string { return e.Reason + ": " + e.Path }

// ApplyOptions tunes the sync write protocol.
type ApplyOptions struct {
	// Force overwrites local edits to managed files instead of staging a
	// conflict (the caller has taken responsibility for the loss).
	Force bool
	// Adopt hands conflicting files to the operator: their content is kept
	// and they leave the managed set (recorded in state.optedOut), so
	// future syncs neither refresh nor report them.
	Adopt bool
}

// Conflict is one managed file whose local content differs from both the
// recorded baseline and the new plan; the fresh content is staged beside it.
type Conflict struct {
	Path    string // project-relative path left untouched
	NewFile string // project-relative staged path carrying the new content
}

// ApplyResult reports one sync pass over a plan.
type ApplyResult struct {
	Written   []string // created or refreshed
	Unchanged []string // already matched the plan
	Adopted   []string // local edits pinned as the new baseline
	Conflicts []Conflict
	Deleted   []string // managed files upstream retired, removed from disk
	Unmanaged []string // retired files kept because the user edited them
}

// Service renders templates into deploy files for a Domus project. It
// emits progress through console.Progress and returns typed results, so it
// carries no dependency on any presentation layer.
type Service struct {
	Paths    project.Paths
	Progress console.Progress
	Config   *config.Manager
	// Sources overrides the embedded payload root (test seam): a tree
	// holding templates/ and optionally static/. nil → internal/assets.FS,
	// the exact bytes shipped in the binary.
	Sources fs.FS
	// Version stamps state.assetsVersion on every successful sync.
	Version string
}

// NewService builds a render service for the given project, reading the
// shipped payload from the binary's embedded assets.
func NewService(paths project.Paths, progress console.Progress) *Service {
	if progress == nil {
		progress = console.Nop
	}
	return &Service{Paths: paths, Progress: progress, Config: &config.Manager{}}
}

func (s *Service) prog() console.Progress {
	if s.Progress != nil {
		return s.Progress
	}
	return console.Nop
}

// payload resolves the source tree (embedded by default).
func (s *Service) payload() fs.FS {
	if s.Sources != nil {
		return s.Sources
	}
	return assets.FS
}

// templatesFS returns the templates/ subtree of the payload.
func (s *Service) templatesFS() (fs.FS, error) {
	tfs, err := fs.Sub(s.payload(), "templates")
	if err != nil {
		return nil, fmt.Errorf("failed to open embedded templates: %w", err)
	}
	return tfs, nil
}

var templateFuncs = template.FuncMap{
	"boolStr": func(b bool) string {
		if b {
			return "true"
		}
		return "false"
	},
	"title": func(s string) string {
		if s == "" {
			return s
		}
		return strings.ToUpper(s[:1]) + s[1:]
	},
	// envRef emits an Authelia-style `{{ env "NAME" }}` placeholder without
	// the Go template parser treating it as an action.
	"envRef": func(name string) string {
		return `{{ env "` + name + `" }}`
	},
	// j2 emits an Ansible/Jinja2 `{{ expr }}` reference untouched.
	"j2": func(expr string) string {
		return "{{ " + expr + " }}"
	},
	// j2c emits a compact Jinja2 `{{expr}}` (no inner spaces) as used in
	// some Ansible var files.
	"j2c": func(expr string) string {
		return "{{" + expr + "}}"
	},
	// derefOr resolves a *bool tri-state: unset (nil) falls back to the
	// default, set means exactly what the user wrote. Go's zero value
	// cannot tell "absent" from "false", and templates cannot deref.
	"derefOr": func(p *bool, def bool) bool {
		if p == nil {
			return def
		}
		return *p
	},
}

func (s *Service) load() (*config.Project, *manifest, error) {
	proj, err := s.Config.Load(s.Paths.ProjectFile)
	if err != nil {
		return nil, nil, err
	}

	tfs, err := s.templatesFS()
	if err != nil {
		return nil, nil, err
	}
	raw, err := fs.ReadFile(tfs, "manifest.yaml")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read template manifest: %w", err)
	}
	var m manifest
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("failed to parse template manifest: %w", err)
	}
	for _, e := range m.Entries {
		if e.Template != "" && e.Copy != "" {
			return nil, nil, fmt.Errorf("manifest entry %s: template and copy are mutually exclusive", e.Template)
		}
	}
	return proj, &m, nil
}

// itemData is the template context for a foreach entry: the environment data
// plus the current item exposed as .Item.
type itemData struct {
	Data
	Item any
}

// renderEnv renders every manifest entry for one environment.
func (s *Service) renderEnv(proj *config.Project, m *manifest, envName string) ([]planned, error) {
	cfg, ok := proj.Environments[envName]
	if !ok {
		return nil, config.ErrEnvNotInProject(envName)
	}
	data := Data{
		Env:         envName,
		Shared:      proj.Shared,
		Cfg:         cfg,
		Collections: collections(cfg),
	}

	files := make([]planned, 0, len(m.Entries))
	for _, e := range m.Entries {
		if e.Scope == "shared" {
			continue // handled by renderShared, once per project
		}
		if len(e.Envs) > 0 && !slices.Contains(e.Envs, envName) {
			continue
		}
		entryFiles, err := s.renderEntry(e, data, envName)
		if err != nil {
			return nil, err
		}
		files = append(files, entryFiles...)
	}
	return files, nil
}

// renderShared renders the env-agnostic entries (scope: shared) once.
func (s *Service) renderShared(proj *config.Project, m *manifest) ([]planned, error) {
	data := Data{Shared: proj.Shared}
	var files []planned
	for _, e := range m.Entries {
		if e.Scope != "shared" {
			continue
		}
		entryFiles, err := s.renderEntry(e, data, "")
		if err != nil {
			return nil, err
		}
		files = append(files, entryFiles...)
	}
	return files, nil
}

// renderEntry expands one manifest entry into zero or more planned files:
// its ensure-dirs, then its template (once, or once per collection item).
func (s *Service) renderEntry(e entry, data Data, envName string) ([]planned, error) {
	var files []planned
	for _, dir := range e.EnsureDirs {
		path, err := s.safeJoin(substEnv(dir, envName))
		if err != nil {
			return nil, fmt.Errorf("entry ensure_dirs %s: %w", dir, err)
		}
		files = append(files, planned{path: path, dir: true})
	}
	if e.Template == "" {
		return files, nil
	}
	expanded, err := s.renderTemplate(e, data, envName)
	if err != nil {
		return nil, err
	}
	return append(files, expanded...), nil
}

// renderTemplate renders the entry's template once, or once per item when
// For names a collection in Data.Collections.
func (s *Service) renderTemplate(e entry, data Data, envName string) ([]planned, error) {
	tmpl, err := s.parseTemplate(e.Template)
	if err != nil {
		return nil, err
	}
	if e.For != "" {
		return s.renderForeach(tmpl, e, data, envName)
	}

	content, err := renderParsed(tmpl, data)
	if err != nil {
		return nil, fmt.Errorf("failed to render template %s: %w", e.Template, err)
	}
	if e.Header != "" {
		content = append([]byte(e.Header+" "+GeneratedMarker+"\n"), content...)
	}
	path, err := s.safeJoin(substEnv(e.Output, envName))
	if err != nil {
		return nil, fmt.Errorf("template %s output path: %w", e.Template, err)
	}
	return []planned{{path: path, content: content}}, nil
}

// renderForeach expands one template into a file per item of the named
// collection, exposing the item as .Item to the output path and template.
func (s *Service) renderForeach(tmpl *template.Template, e entry, data Data, envName string) ([]planned, error) {
	items, ok := data.Collections[e.For]
	if !ok {
		return nil, fmt.Errorf("template %s: unknown collection %q", e.Template, e.For)
	}
	var files []planned
	for _, item := range items {
		id := itemData{Data: data, Item: item}
		outPath, err := renderString("output", substEnv(e.Output, envName), id)
		if err != nil {
			return nil, fmt.Errorf("template %s output path: %w", e.Template, err)
		}
		path, err := s.safeJoin(outPath)
		if err != nil {
			return nil, fmt.Errorf("template %s output path: %w", e.Template, err)
		}
		content, err := renderParsed(tmpl, id)
		if err != nil {
			return nil, fmt.Errorf("failed to render template %s: %w", e.Template, err)
		}
		files = append(files, planned{path: path, content: content})
	}
	return files, nil
}

// collections exposes config slices to foreach manifest entries.
func collections(cfg config.Deployment) map[string][]any {
	users := make([]any, len(cfg.LLDAP.Users))
	for i, u := range cfg.LLDAP.Users {
		users[i] = u
	}
	groups := make([]any, len(cfg.LLDAP.Groups))
	for i, g := range cfg.LLDAP.Groups {
		groups[i] = g
	}
	return map[string][]any{
		"lldap.users":  users,
		"lldap.groups": groups,
	}
}

func (s *Service) parseTemplate(name string) (*template.Template, error) {
	tfs, err := s.templatesFS()
	if err != nil {
		return nil, err
	}
	raw, err := fs.ReadFile(tfs, name)
	if err != nil {
		return nil, fmt.Errorf("failed to read template %s: %w", name, err)
	}
	tmpl, err := template.New(name).Funcs(templateFuncs).Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("failed to parse template %s: %w", name, err)
	}
	return tmpl, nil
}

// planCopies expands every copy entry by walking the payload's static/
// subtree. static/ mirrors the deploy/ layout, so a copy's default output
// is its source path verbatim; Output overrides it. Directory copies
// recurse; the manifest's mode field decides the on-disk permission bits
// (embedded files are read-only), so mounted scripts keep their exec bit.
func (s *Service) planCopies(m *manifest) ([]planned, error) {
	var files []planned
	for _, e := range m.Entries {
		if e.Copy == "" {
			continue
		}
		staticFS, err := fs.Sub(s.payload(), "static")
		if err != nil {
			return nil, fmt.Errorf("failed to open embedded static assets: %w", err)
		}
		mode, err := copyMode(e)
		if err != nil {
			return nil, err
		}
		out := e.Output
		if out == "" {
			out = e.Copy
		}
		err = fs.WalkDir(staticFS, e.Copy, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return fmt.Errorf("failed to read static asset %s: %w", p, err)
			}
			if d.IsDir() {
				return nil // directories materialize with their files
			}
			content, err := fs.ReadFile(staticFS, p)
			if err != nil {
				return fmt.Errorf("failed to read static asset %s: %w", p, err)
			}
			rel, err := filepath.Rel(e.Copy, p)
			if err != nil {
				return fmt.Errorf("static asset %s outside %s: %w", p, e.Copy, err)
			}
			full, err := s.safeJoin(path.Join(out, filepath.ToSlash(rel)))
			if err != nil {
				return fmt.Errorf("copy %s output path: %w", e.Copy, err)
			}
			files = append(files, planned{path: full, content: content, mode: mode})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// copyMode parses the manifest's octal mode for a copy entry (0644 default).
func copyMode(e entry) (os.FileMode, error) {
	if e.Mode == "" {
		return 0o644, nil
	}
	m, err := strconv.ParseUint(e.Mode, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("copy %s: invalid mode %q (want octal, e.g. \"755\")", e.Copy, e.Mode)
	}
	return os.FileMode(m), nil
}

func renderParsed(tmpl *template.Template, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderString(name, text string, data any) (string, error) {
	tmpl, err := template.New(name).Funcs(templateFuncs).Parse(text)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func substEnv(path, envName string) string {
	return strings.ReplaceAll(path, "{{env}}", envName)
}

// safeJoin resolves a generated path against the project root and rejects
// paths that escape it (e.g. an item id containing "../" rendered into a
// foreach output path).
func (s *Service) safeJoin(rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to the project root", rel)
	}
	full := filepath.Join(s.Paths.ProjectRoot, rel)
	root := s.Paths.ProjectRoot + string(os.PathSeparator)
	if full != s.Paths.ProjectRoot && !strings.HasPrefix(full, root) {
		return "", fmt.Errorf("path %q escapes the project root", rel)
	}
	// security: the lexical check is blind to symlinks
	if err := s.rejectSymlinkEscape(rel, full); err != nil {
		return "", err
	}
	return full, nil
}

func (s *Service) rejectSymlinkEscape(rel, full string) error {
	root := s.Paths.ProjectRoot
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}

	target, err := resolveLinkChain(full)
	if err != nil {
		return fmt.Errorf("path %q: %w", rel, err)
	}

	for p := target; ; {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			if resolved != root && !strings.HasPrefix(resolved, root+string(os.PathSeparator)) {
				return fmt.Errorf("path %q resolves outside the project root (%s) — generated files cannot be symlinked out", rel, resolved)
			}
			return nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			return nil // nothing on the chain exists yet
		}
		p = parent
	}
}

func resolveLinkChain(full string) (string, error) {
	const maxLinks = 40

	cur := filepath.Clean(full)
	for i := 0; i < maxLinks; i++ {
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return cur, nil
			}
			return "", err
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			return cur, nil
		}
		link, err := os.Readlink(cur)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(cur), link)
		}
		cur = filepath.Clean(link)
	}
	return "", errors.New("symlink chain too deep")
}

// plannedFiles renders every manifest entry for one environment plus the
// shared env-agnostic entries.
func (s *Service) plannedFiles(proj *config.Project, m *manifest, envName string) ([]planned, error) {
	envFiles, err := s.renderEnv(proj, m, envName)
	if err != nil {
		return nil, err
	}
	sharedFiles, err := s.renderShared(proj, m)
	if err != nil {
		return nil, err
	}
	copies, err := s.planCopies(m)
	if err != nil {
		return nil, err
	}
	return append(append(envFiles, sharedFiles...), copies...), nil
}

// RenderEnv returns the generated file contents for one environment (including
// the shared env-agnostic files and the copied static assets), keyed by
// project-relative path, without writing to disk. Used by tests.
func (s *Service) RenderEnv(envName string) (map[string][]byte, error) {
	proj, m, err := s.load()
	if err != nil {
		return nil, err
	}
	all, err := s.plannedFiles(proj, m, envName)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(all))
	for _, f := range all {
		out[s.rel(f.path)] = f.content
	}
	return out, nil
}

// Generate renders one environment's entries plus the shared entries and the
// copied static assets, then writes the plan through the sync protocol (see
// apply). A full single-environment pass still preserves other environments'
// baselines: only GenerateAll and Check run across the whole tree.
func (s *Service) Generate(envName string, opts ApplyOptions) (*GenerateResult, error) {
	proj, m, err := s.load()
	if err != nil {
		return nil, err
	}
	files, err := s.plannedFiles(proj, m, envName)
	if err != nil {
		return nil, err
	}

	res, err := s.apply(files, false, opts)
	if err != nil {
		return nil, err
	}
	out := &GenerateResult{Env: envName, Conflicts: res.Conflicts}
	out.Files = append(append([]string{}, res.Written...), res.Unchanged...)
	slices.Sort(out.Files)
	s.prog().Step(fmt.Sprintf("Generated %d file(s) for %s", len(out.Files), envName))
	return out, nil
}

// GenerateAll renders every environment, the shared entries, and every copy
// entry, and applies the full plan: the one pass allowed to retire managed
// files that no longer exist in the payload.
func (s *Service) GenerateAll(opts ApplyOptions) (*ApplyResult, error) {
	proj, m, err := s.load()
	if err != nil {
		return nil, err
	}
	var files []planned
	for _, name := range proj.SortedEnvironmentNames() {
		envFiles, err := s.renderEnv(proj, m, name)
		if err != nil {
			return nil, err
		}
		files = append(files, envFiles...)
	}
	sharedFiles, err := s.renderShared(proj, m)
	if err != nil {
		return nil, err
	}
	copies, err := s.planCopies(m)
	if err != nil {
		return nil, err
	}
	files = append(append(files, sharedFiles...), copies...)

	res, err := s.apply(files, true, opts)
	if err != nil {
		return nil, err
	}
	total := len(res.Written) + len(res.Unchanged) + len(res.Adopted) + len(res.Conflicts)
	s.prog().Step(fmt.Sprintf("Generated %d file(s) across %d environment(s)", total, len(proj.Environments)))
	return res, nil
}

// hasGeneratedMarker reports whether disk content was written by a previous
// generator run — files the tool owns, even before baselines existed.
func hasGeneratedMarker(content []byte) bool {
	if len(content) > 4096 {
		content = content[:4096]
	}
	return bytes.Contains(content, []byte(GeneratedMarker))
}

// apply runs the sync protocol over a planned tree and refreshes the
// .domus/state.json baseline:
//
//   - missing on disk            → write
//   - matches the plan           → unchanged (exec bits repaired if needed)
//   - stale but untouched (disk equals our recorded baseline, or the file
//     carries the GENERATED marker with no baseline yet) → refresh
//   - hand-edited by the user    → keep the edit, stage the new content at
//     <path>.domus-new, and report a conflict; opts.Force overwrites,
//     opts.Adopt hands the file to the operator (state.optedOut) instead
//
// full additionally retires recorded files the plan no longer contains:
// deleted when untouched, kept and dropped from the baseline when edited.
func (s *Service) apply(files []planned, full bool, opts ApplyOptions) (*ApplyResult, error) {
	st, err := state.Load(s.Paths.StateFile)
	if err != nil {
		return nil, err
	}
	next := make(map[string]string, len(st.Managed)+len(files))
	for k, v := range st.Managed {
		next[k] = v
	}

	res := &ApplyResult{}
	plannedRel := make(map[string]bool, len(files))
	for _, f := range files {
		if f.dir {
			if err := os.MkdirAll(f.path, 0o755); err != nil {
				return nil, fmt.Errorf("failed to create directory for %s: %w", f.path, err)
			}
			continue
		}
		rel := s.rel(f.path)
		plannedRel[rel] = true
		if st.IsOptedOut(rel) {
			continue // the operator owns this file now
		}
		want := state.Hash(f.content)

		disk, readErr := os.ReadFile(f.path)
		switch {
		case os.IsNotExist(readErr):
			if err := writefile(f); err != nil {
				return nil, err
			}
			next[rel] = want
			res.Written = append(res.Written, rel)
			s.prog().Success("Generated " + rel)
		case readErr != nil:
			return nil, fmt.Errorf("failed to read %s: %w", f.path, readErr)
		case bytes.Equal(disk, f.content):
			// Content matches; repair exec bits if the payload expects them.
			if f.mode != 0 {
				if info, err := os.Stat(f.path); err == nil && info.Mode().Perm()&0o111 != f.mode&0o111 {
					if err := os.Chmod(f.path, f.mode); err != nil {
						return nil, fmt.Errorf("failed to set permissions on %s: %w", f.path, err)
					}
				}
			}
			next[rel] = want
			res.Unchanged = append(res.Unchanged, rel)
			s.prog().Success("Generated " + rel)
		case opts.Force, next[rel] == state.Hash(disk), !isManaged(st, rel) && hasGeneratedMarker(disk):
			if err := writefile(f); err != nil {
				return nil, err
			}
			next[rel] = want
			res.Written = append(res.Written, rel)
			s.prog().Success("Generated " + rel)
		case opts.Adopt:
			delete(next, rel)
			st.OptedOut = appendUnique(st.OptedOut, rel)
			res.Adopted = append(res.Adopted, rel)
			s.prog().Warn("Adopted local edits, unmanaging: " + rel)
		default:
			conflict := planned{path: f.path + ConflictSuffix, content: f.content, mode: f.mode}
			if err := writefile(conflict); err != nil {
				return nil, err
			}
			res.Conflicts = append(res.Conflicts, Conflict{Path: rel, NewFile: s.rel(conflict.path)})
			s.prog().Warn("Conflict kept: " + rel + " (new content at " + rel + ConflictSuffix + ")")
		}
	}

	if full {
		retired := make([]string, 0)
		for rel := range st.Managed {
			if !plannedRel[rel] {
				retired = append(retired, rel)
			}
		}
		slices.Sort(retired)
		for _, rel := range retired {
			p := filepath.Join(s.Paths.ProjectRoot, rel)
			disk, err := os.ReadFile(p)
			switch {
			case os.IsNotExist(err):
				delete(next, rel) // already gone locally
			case err != nil:
				return nil, fmt.Errorf("failed to read %s: %w", p, err)
			case st.Managed[rel] == state.Hash(disk):
				if err := os.Remove(p); err != nil {
					return nil, fmt.Errorf("failed to retire %s: %w", rel, err)
				}
				delete(next, rel)
				res.Deleted = append(res.Deleted, rel)
				s.prog().Warn("Retired: " + rel)
			default:
				delete(next, rel)
				res.Unmanaged = append(res.Unmanaged, rel)
				s.prog().Warn("No longer managed, kept on disk (edited): " + rel)
			}
		}
	}

	st.Managed = next
	if s.Version != "" {
		st.AssetsVersion = s.Version
	}
	if err := st.Save(s.Paths.StateFile); err != nil {
		return nil, err
	}
	return res, nil
}

// isManaged reports whether a baseline exists for rel.
func isManaged(st *state.State, rel string) bool {
	_, ok := st.Managed[rel]
	return ok
}

// checkFile compares one planned file (or directory) against disk. It
// returns the drift entry and whether drift was found.
func (s *Service) checkFile(f planned) (DriftEntry, bool, error) {
	drift := func(reason string) (DriftEntry, bool, error) {
		return DriftEntry{Path: s.rel(f.path), Reason: reason}, true, nil
	}
	if f.dir {
		info, err := os.Stat(f.path)
		switch {
		case os.IsNotExist(err):
			return drift("missing directory")
		case err != nil:
			return DriftEntry{}, false, fmt.Errorf("failed to stat %s: %w", f.path, err)
		case !info.IsDir():
			return drift("not a directory")
		}
		return DriftEntry{}, false, nil
	}
	existing, err := os.ReadFile(f.path)
	switch {
	case os.IsNotExist(err):
		return drift("missing (not generated yet)")
	case err != nil:
		return DriftEntry{}, false, fmt.Errorf("failed to read %s: %w", f.path, err)
	case !bytes.Equal(existing, f.content):
		return drift("drift")
	case f.mode != 0:
		info, err := os.Stat(f.path)
		if err != nil {
			return DriftEntry{}, false, fmt.Errorf("failed to stat %s: %w", f.path, err)
		}
		if info.Mode().Perm()&0o111 != f.mode&0o111 {
			return drift("permissions drift")
		}
	}
	return DriftEntry{}, false, nil
}

// Check renders in memory and compares against the files on disk. An empty
// envNames list checks every environment. Copied static assets are always
// part of the plan — the tree either matches the shipped payload or it does
// not. It returns every drifted entry and, when drift exists, an error
// summarizing the count. Presenters render the entries however they like
// (terminal warnings, JSON list, CI annotation).
func (s *Service) Check(envNames []string) ([]DriftEntry, error) {
	proj, m, err := s.load()
	if err != nil {
		return nil, err
	}
	if len(envNames) == 0 {
		envNames = proj.SortedEnvironmentNames()
	}

	// Shared files are checked once, not once per environment; so Check does
	// not go through plannedFiles. Adopted (opted-out) files are excluded:
	// their drift is intentional and recorded, not a failure.
	st, err := state.Load(s.Paths.StateFile)
	if err != nil {
		return nil, err
	}
	var drifted []DriftEntry
	checkAll := func(files []planned) error {
		for _, f := range files {
			if !f.dir && st.IsOptedOut(s.rel(f.path)) {
				continue
			}
			entry, isDrift, err := s.checkFile(f)
			if err != nil {
				return err
			}
			if isDrift {
				drifted = append(drifted, entry)
			}
		}
		return nil
	}

	sharedFiles, err := s.renderShared(proj, m)
	if err != nil {
		return nil, err
	}
	if err := checkAll(sharedFiles); err != nil {
		return drifted, err
	}
	for _, envName := range envNames {
		files, err := s.renderEnv(proj, m, envName)
		if err != nil {
			return drifted, err
		}
		if err := checkAll(files); err != nil {
			return drifted, err
		}
	}
	copies, err := s.planCopies(m)
	if err != nil {
		return drifted, err
	}
	if err := checkAll(copies); err != nil {
		return drifted, err
	}

	if len(drifted) > 0 {
		return drifted, fmt.Errorf("%d generated file(s) differ from project.yaml/payload (run 'domus env generate')", len(drifted))
	}
	return nil, nil
}

// appendUnique adds rel unless already present (adoption lists stay small).
func appendUnique(list []string, rel string) []string {
	if slices.Contains(list, rel) {
		return list
	}
	return append(list, rel)
}

func (s *Service) rel(path string) string {
	if r, err := filepath.Rel(s.Paths.ProjectRoot, path); err == nil {
		return r
	}
	return path
}

func writefile(f planned) error {
	if f.dir {
		return os.MkdirAll(f.path, 0o755)
	}
	mode := f.mode
	if mode == 0 {
		mode = 0o644
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return fmt.Errorf("failed to create directory for %s: %w", f.path, err)
	}
	if err := os.WriteFile(f.path, f.content, mode); err != nil {
		return fmt.Errorf("failed to write %s: %w", f.path, err)
	}
	// WriteFile leaves an existing file's mode alone; sync must be able to
	// repair exec bits, so set them explicitly.
	if err := os.Chmod(f.path, mode); err != nil {
		return fmt.Errorf("failed to set permissions on %s: %w", f.path, err)
	}
	return nil
}
