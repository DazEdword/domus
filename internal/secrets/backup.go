package secrets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/project"
)

// BackupWarning is one gap found while assembling a bundle: an artifact
// that should have been there but was not. It never names a value.
type BackupWarning struct {
	Env  string // "" for a project-level note
	Note string
}

// BackupEnv is one environment's contribution to the bundle.
type BackupEnv struct {
	Name  string
	Files []string // bundle-relative paths actually included
}

// BackupResult is the manifest of one built bundle, handed to the UI so
// the instructions fit what was (and wasn't) collected.
type BackupResult struct {
	Streamed bool // the bundle went to stdout, not to a file
	Path     string
	Envs     []BackupEnv
	Warnings []BackupWarning
}

// BackupPlan is one resolved `secrets backup` run: which environments the
// bundle covers and where its bytes go. Plan it, gate it, execute it.
type BackupPlan struct {
	Envs     []string
	Streamed bool
	Path     string // destination file; "" when streamed

	proj *config.Project // requiredness derivation for the credential audit
}

// credentialKeys are the vault entries the bundle stores as plaintext
// lines: the credentials that exist nowhere else and that the encrypted
// vault copies cannot regenerate for someone who lost the machine.
// Everything else survives as ciphertext only.
var credentialKeys = []string{"RESTIC_PASSWORD", "B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"}

// BackupOptions shapes `secrets backup`: All takes every environment in
// project.yaml instead of the single target, Out is the destination
// directory ("" — the tool's backups dir beside the user config file;
// "-" — stream the tarball to stdout), Force also bypasses the
// inside-repo refusal.
type BackupOptions struct {
	All   bool
	Out   string
	Force bool
}

// PlanBackup resolves the environments the bundle covers and its
// destination: explicit --out directory, else the tool-owned backups dir
// beside the user config file (see config.BackupDir), or "-" to stream. A destination inside the
// project root is refused unless Force says otherwise — the whole
// contract of this bundle is "not in the repo"; a plaintext tarball of
// every age key has no business sitting in the working tree, .gitignore
// or not.
func (s *Service) PlanBackup(envName string, opts BackupOptions) (*BackupPlan, error) {
	proj, err := s.Config.Load(s.Paths.ProjectFile)
	if err != nil {
		return nil, err
	}

	envs, err := backupScope(proj, envName, opts.All)
	if err != nil {
		return nil, err
	}

	plan := &BackupPlan{Envs: envs, proj: proj}
	if opts.Out == "-" {
		plan.Streamed = true
		return plan, nil
	}

	dir := opts.Out
	if dir == "" {
		if dir, err = config.BackupDir(); err != nil {
			return nil, err
		}
	}
	plan.Path = filepath.Join(dir, backupName(s.Paths.ProjectRoot, envs, time.Now()))
	if insideRepo(s.Paths.ProjectRoot, plan.Path) && !opts.Force {
		return nil, fmt.Errorf("refusing to write the plaintext bundle inside the project (%s): "+
			"use --out <dir> outside the repository, or -o - to pipe it straight into age", plan.Path)
	}
	return plan, nil
}

// Backup assembles the planned bundle: the credential audit decrypts
// each present vault once (the same computation `secrets check` runs, so
// unset keys carry the same guidance), then the tarball goes to the
// planned destination — persisted through the FS seam, or streamed to
// the session's stdout for `-o -`.
func (s *Service) Backup(ctx context.Context, plan *BackupPlan) (*BackupResult, error) {
	s.prog().Step("Writing the out-of-band secrets bundle for " + strings.Join(plan.Envs, ", "))

	creds, warns := s.backupCredentials(ctx, plan)

	now := time.Now()
	var res *BackupResult
	var err error
	if plan.Streamed {
		var buf bytes.Buffer
		res, err = s.buildBundle(&buf, plan.Envs, creds, now)
		if err == nil {
			_, err = s.Streams.Out().Write(buf.Bytes())
			if err != nil {
				err = fmt.Errorf("failed to stream the bundle: %w", err)
			}
		}
	} else {
		res, err = s.persistBundle(plan.Path, plan.Envs, creds, now)
	}
	if err != nil {
		return nil, err
	}

	res.Streamed = plan.Streamed
	res.Path = plan.Path
	if plan.Streamed {
		res.Path = "stdout"
	}
	res.Warnings = append(res.Warnings, warns...)
	return res, nil
}

// backupCredentials decrypts each in-scope vault and returns the backup
// credential values for the bundle plus the audit's warnings: unset
// required keys carry their requirements-table guidance, and a vault
// that cannot be opened yields its remedy text. Environments whose vault
// is missing produce nothing here — the bundle already names that gap,
// and duplicating the advice would only blur which step completes it.
func (s *Service) backupCredentials(ctx context.Context, plan *BackupPlan) (map[string]map[string]string, []BackupWarning) {
	creds := make(map[string]map[string]string, len(plan.Envs))
	var warns []BackupWarning

	for _, name := range plan.Envs {
		if !s.vaultPresent(name) {
			continue
		}
		depl := plan.proj.Environments[name]
		if err := s.Auditor.Preflight(name); err != nil {
			warns = append(warns, BackupWarning{Env: name, Note: err.Error()})
			continue
		}
		ecfg, err := s.Auditor.LoadVault(ctx, name)
		if err != nil {
			warns = append(warns, BackupWarning{Env: name, Note: err.Error()})
			continue
		}
		for _, f := range env.Classify(name, &depl, ecfg).Open {
			if !isCredentialKey(f.Key) {
				continue
			}
			note := f.Key + " is unset"
			if f.Purpose != "" {
				note += " — " + f.Purpose
			}
			warns = append(warns, BackupWarning{Env: name, Note: note})
		}
		creds[name] = map[string]string{
			"RESTIC_PASSWORD": ecfg.Secrets.ResticPassword,
			"B2_ACCOUNT_ID":   ecfg.Secrets.B2AccountID,
			"B2_ACCOUNT_KEY":  ecfg.Secrets.B2AccountKey,
		}
	}
	return creds, warns
}

func isCredentialKey(key string) bool {
	for _, k := range credentialKeys {
		if k == key {
			return true
		}
	}
	return false
}

// vaultPresent reports whether the environment's encrypted vault exists.
func (s *Service) vaultPresent(envName string) bool {
	_, err := s.FS.Stat(s.Paths.SecretsFile(envName))
	return err == nil
}

// persistBundle writes an already-built bundle through the FS seam:
// 0700 parent, 0600 file, never overwriting. Building happens in memory
// first (a handful of small text files), so a failed build can never
// leave a half-written bundle on disk.
func (s *Service) persistBundle(path string, envs []string, creds map[string]map[string]string, now time.Time) (*BackupResult, error) {
	var buf bytes.Buffer
	res, err := s.buildBundle(&buf, envs, creds, now)
	if err != nil {
		return nil, err
	}
	if err := s.FS.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("failed to create backup directory: %w", err)
	}
	if _, err := s.FS.Stat(path); err == nil {
		return nil, fmt.Errorf("bundle already exists, refusing to overwrite: %s", path)
	}
	if err := s.FS.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		return nil, fmt.Errorf("failed to write bundle: %w", err)
	}
	return res, nil
}

// buildBundle writes the bundle as a gzip'd tar into w: each in-scope
// environment's age identity (.sops/<env>/keys.txt), an offline copy of
// its encrypted vault, its backup credentials as KEY=value lines, the
// .sops.yaml recipient map, and a RESTORE.txt manifest. Bundle paths
// mirror the repository, so extracting at the project root puts every
// artifact back where it belongs.
//
// The bundle is deliberately NOT encrypted — the caller chose where the
// bytes go, the UI owns the encrypt-then-store instructions. A missing
// artifact never fails the run; it becomes a warning so the bundle still
// rescues everything that does exist.
func (s *Service) buildBundle(w io.Writer, envs []string, creds map[string]map[string]string, now time.Time) (*BackupResult, error) {
	type entry struct {
		name string
		data []byte
	}

	res := &BackupResult{Envs: make([]BackupEnv, 0, len(envs))}
	var entries []entry
	artifacts := 0

	// The bundle collects the repository's .sops/ identities by contract;
	// an override key file elsewhere would leave a silent gap, so say so.
	if k := os.Getenv("SOPS_AGE_KEY_FILE"); k != "" {
		res.Warnings = append(res.Warnings, BackupWarning{
			Note: "SOPS_AGE_KEY_FILE=" + k + " redirects decryption, " +
				"but the bundle collects the repository's .sops/ keys",
		})
	}

	add := func(rel, abs string) bool {
		data, err := s.FS.ReadFile(abs)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				res.Warnings = append(res.Warnings, BackupWarning{Note: fmt.Sprintf("could not read %s: %v", rel, err)})
			}
			return false
		}
		entries = append(entries, entry{rel, data})
		artifacts++
		return true
	}

	add(project.SopsConfigRel(), s.Paths.SopsConfigFile())

	for _, envName := range envs {
		be := BackupEnv{Name: envName}

		if add(project.SopsKeysFileRel(envName), s.Paths.SopsKeysFile(envName)) {
			be.Files = append(be.Files, project.SopsKeysFileRel(envName))
		} else {
			res.Warnings = append(res.Warnings, BackupWarning{Env: envName,
				Note: "no age identity at " + project.SopsKeysFileRel(envName) +
					" — this environment cannot be decrypted from the bundle"})
		}

		if add(project.SecretsFileRel(envName), s.Paths.SecretsFile(envName)) {
			be.Files = append(be.Files, project.SecretsFileRel(envName))
		} else {
			res.Warnings = append(res.Warnings, BackupWarning{Env: envName,
				Note: "no encrypted vault at " + project.SecretsFileRel(envName) +
					" — run 'domus deploy setup -e " + envName + "' first"})
		}

		if data := credentialFile(envName, creds[envName]); data != "" {
			name := "credentials/" + envName + ".txt"
			entries = append(entries, entry{name, []byte(data)})
			artifacts++
			be.Files = append(be.Files, name)
		}

		res.Envs = append(res.Envs, be)
	}

	if artifacts == 0 {
		return nil, fmt.Errorf("nothing to back up: no age keys, vaults or .sops.yaml found for %s",
			strings.Join(envs, ", "))
	}

	entries = append([]entry{{"RESTORE.txt", []byte(restoreManifest(now, res))}}, entries...)

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.name,
			Mode:    0o600,
			Size:    int64(len(e.data)),
			ModTime: now.UTC(),
			Format:  tar.FormatGNU,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("failed to write bundle entry %s: %w", e.name, err)
		}
		if _, err := tw.Write(e.data); err != nil {
			return nil, fmt.Errorf("failed to write bundle entry %s: %w", e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("failed to close bundle archive: %w", err)
	}
	// The gzip trailer (checksum included) only lands on Close: a bundle
	// that never closes it is unreadable downstream.
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("failed to finish bundle archive: %w", err)
	}
	return res, nil
}

// credentialFile renders one env's credentials/<env>.txt: the set backup
// credentials as KEY=value lines. Empty when none is set, so the bundle
// never carries an empty plaintext file.
func credentialFile(envName string, values map[string]string) string {
	var b strings.Builder
	var wrote bool
	for _, key := range credentialKeys {
		if v := strings.TrimSpace(values[key]); v != "" {
			if !wrote {
				fmt.Fprintf(&b, "# Backup credentials for %s — plaintext, out-of-band storage only.\n"+
					"# Encrypt this bundle before it leaves the machine.\n", envName)
				wrote = true
			}
			fmt.Fprintf(&b, "%s=%s\n", key, v)
		}
	}
	if !wrote {
		return ""
	}
	return b.String()
}

func restoreManifest(now time.Time, res *BackupResult) string {
	var b strings.Builder
	b.WriteString("Domus secrets backup created ")
	b.WriteString(now.UTC().Format(time.RFC3339))
	b.WriteString("\n\n")
	b.WriteString(`THIS BUNDLE CONTAINS PLAINTEXT. Encrypt it before it leaves this
machine, then destroy the plaintext original. Once encrypted, keep two
copies in separate locations.

`)
	for _, be := range res.Envs {
		fmt.Fprintf(&b, "%s:\n", be.Name)
		for _, f := range be.Files {
			fmt.Fprintf(&b, "  %s\n", f)
		}
	}
	b.WriteString(`
Restore (extract at the project root):
  tar xzf <bundle>.tar.gz -C <project root>
Then prove the vault opens:
  domus secrets check -e <env>

The full routine: /docs/how-to/back-up-your-keys/
`)
	return b.String()
}

// backupScope resolves the environments the bundle covers.
func backupScope(proj *config.Project, envName string, all bool) ([]string, error) {
	if all {
		names := proj.SortedEnvironmentNames()
		if len(names) == 0 {
			return nil, fmt.Errorf("project.yaml defines no environments")
		}
		return names, nil
	}
	if _, ok := proj.Environments[envName]; !ok {
		return nil, config.ErrEnvNotInProject(envName)
	}
	return []string{envName}, nil
}

// backupName stamps the project, the environments the bundle protects
// and the time (UTC, second resolution) into the file itself: a glance
// at a shelf of bundles answers "which env, how fresh" — repeated runs
// never race, and the freshest one is obvious.
func backupName(projectRoot string, envs []string, now time.Time) string {
	return fmt.Sprintf("domus-secrets-backup-%s-%s-%s.tar.gz",
		filepath.Base(projectRoot), strings.Join(envs, "+"), now.UTC().Format("20060102-150405"))
}

// insideRepo reports whether target resolves at or under the project
// root — the destination the out-of-band rule forbids.
func insideRepo(projectRoot, target string) bool {
	root, err1 := filepath.Abs(projectRoot)
	abs, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
