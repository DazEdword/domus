package env

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/project"
)

// ToolingError reports that a probe binary is absent. It is a
// "probe unavailable" state, not a vault verdict: the checklist renders
// unverified with an install note, never a raw exec error.
type ToolingError struct{ Tool string }

func (e *ToolingError) Error() string { return e.Tool + " not found on PATH" }

// VaultLoader is the decrypt seam, implemented structurally by *Loader:
// .env parsing plus in-memory SOPS decryption into the typed secrets
// struct. Values never render through here — only the struct does.
type VaultLoader interface {
	Load(ctx context.Context, name EnvName) (*EnvConfig, error)
}

// SecretFinding is one required key's verdict. Purpose carries the
// guidance text for user-supplied keys so "where do I mint this" lives in
// exactly one place.
type SecretFinding struct {
	Key     string
	Set     bool
	Purpose string
}

// SecretsReport is one environment's audit.
type SecretsReport struct {
	Env      string
	Required int
	Findings []SecretFinding // required keys only, schema order
	Open     []SecretFinding // the unset subset — the walk's work list
}

// Complete reports whether every required secret is set.
func (rep *SecretsReport) Complete() bool { return len(rep.Open) == 0 }

// auditFS is the filesystem seam Preflight needs: reads for the SOPS
// metadata plus stat for artifact existence. file.FileManager satisfies
// it structurally; the default below is os-backed so env keeps its
// no-dependency-on-the-file-seam convention.
type auditFS interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm os.FileMode) error
	Stat(path string) (os.FileInfo, error)
}

type osAuditFS struct{}

func (osAuditFS) ReadFile(path string) ([]byte, error)              { return os.ReadFile(path) }
func (osAuditFS) WriteFile(p string, d []byte, m os.FileMode) error { return os.WriteFile(p, d, m) }
func (osAuditFS) Stat(path string) (os.FileInfo, error)             { return os.Stat(path) }

// Auditor judges one environment's vault: preflight (are the artifacts
// there and sealed to this project's key?), decrypt, classify against the
// requirements table. It is the single computation behind three views —
// 'domus secrets check', the onboarding checklist's secrets row, and the
// walk's check→edit→re-audit loop — so none of them can drift. It never
// prints and never returns values.
type Auditor struct {
	Paths    project.Paths
	FS       auditFS
	Loader   VaultLoader
	LookPath func(string) (string, error)
}

// NewAuditor wires an Auditor with production dependencies.
func NewAuditor(paths project.Paths) *Auditor {
	return &Auditor{
		Paths:    paths,
		FS:       osAuditFS{},
		Loader:   NewLoader(&command.Manager{Dir: paths.ProjectRoot}, paths.ProjectRoot),
		LookPath: exec.LookPath,
	}
}

// Audit runs preflight → decrypt → classify in one shot, for callers that
// read each vault once per run. Repeated audits of one project go through
// a decrypt cache instead (see the onboarding resolver's AuditSecrets).
func (a *Auditor) Audit(ctx context.Context, depl *config.Deployment, envName string) (*SecretsReport, error) {
	if err := a.Preflight(envName); err != nil {
		return nil, err
	}
	ecfg, err := a.LoadVault(ctx, envName)
	if err != nil {
		return nil, err
	}
	return Classify(envName, depl, ecfg), nil
}

// Preflight names the completing stage for missing prerequisites —
// generate owns the .env, setup owns the encrypted vault — so a check on
// an un-bootstrapped environment reads as guidance, not as a decrypt
// failure. Env file first: it is the earlier stage.
func (a *Auditor) Preflight(envName string) error {
	for _, f := range []struct {
		path, missing, hint string
	}{
		{a.Paths.EnvFile(envName),
			"no env file for " + envName,
			"run 'domus env generate' first"},
		{a.Paths.SecretsFile(envName),
			"no encrypted secrets for " + envName,
			"run 'domus deploy setup -e " + envName + "' first"},
	} {
		absent, err := a.statAbsent(f.path)
		if err != nil {
			return err
		}
		if absent {
			return fmt.Errorf("%s — %s", f.missing, f.hint)
		}
	}
	// Existence is not readability: a vault sealed to a foreign recipient
	// (regenerated .sops/<env>/keys.txt) fails decrypt deep inside sops with
	// an exit-128 wall that names no remedy. Catch the mismatch here, where
	// the completing stage is known, so the audit — and the checklist's
	// secrets row — reads as guidance.
	if recipient, err := AgeRecipientForEnv(a.FS, a.Paths.SopsConfigFile(), envName); err == nil {
		if sealed, err := AgeVaultRecipients(a.FS, a.Paths.SecretsFile(envName)); err == nil &&
			len(sealed) > 0 && !HasAgeRecipient(sealed, recipient) {
			return fmt.Errorf("encrypted secrets for %s are sealed to a different age key — "+
				"run 'domus deploy setup -e %s' to re-key them", envName, envName)
		}
	}
	return nil
}

// LoadVault decrypts the vault in memory, gating on tooling before
// exec'ing: sops must exist, or the verdict is unverified, never a spawn
// error.
func (a *Auditor) LoadVault(ctx context.Context, envName string) (*EnvConfig, error) {
	if _, err := a.LookPath("sops"); err != nil {
		return nil, fmt.Errorf("%w — install it to verify this environment's secrets", &ToolingError{Tool: "sops"})
	}
	ecfg, err := a.Loader.Load(ctx, EnvName(envName))
	if err != nil {
		return nil, fmt.Errorf("vault unreadable: %w", err)
	}
	return ecfg, nil
}

// Classify judges one decrypted vault against the deployment's required
// set. It never sees raw bytes: values arrive typed, findings carry only
// key names and booleans.
func Classify(envName string, depl *config.Deployment, ecfg *EnvConfig) *SecretsReport {
	values := ecfg.Secrets.ToEnvVars()
	required := RequiredSecrets(depl)
	rep := &SecretsReport{Env: envName, Required: len(required), Findings: make([]SecretFinding, 0, len(required))}
	for _, req := range required {
		f := SecretFinding{Key: req.Key, Set: strings.TrimSpace(values[req.Key]) != "", Purpose: req.Purpose}
		rep.Findings = append(rep.Findings, f)
		if !f.Set {
			rep.Open = append(rep.Open, f)
		}
	}
	return rep
}

// statAbsent reports whether path does not exist; any other stat error
// surfaces so an unreadable file never reads as an absent one.
func (a *Auditor) statAbsent(path string) (bool, error) {
	if _, err := a.FS.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}
