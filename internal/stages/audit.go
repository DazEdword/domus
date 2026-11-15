package stages

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/env"
)

// ToolingError reports that a probe binary is absent. It is a
// "probe unavailable" state, not a vault verdict: the row renders
// unverified with an install note, never a raw exec error.
type ToolingError struct{ Tool string }

func (e *ToolingError) Error() string { return e.Tool + " not found on PATH" }

// EnvLoader is the decrypt seam, implemented structurally by *env.Loader:
// .env parsing plus in-memory SOPS decryption into the typed secrets
// struct. Values never render through here — only the struct does.
type EnvLoader interface {
	Load(ctx context.Context, name env.EnvName) (*env.EnvConfig, error)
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
	Open     []SecretFinding // the unset subset — the sequencer's work list
}

// Complete reports whether every required secret is set.
func (rep *SecretsReport) Complete() bool { return len(rep.Open) == 0 }

// AuditSecrets decrypts the vault and classifies it against the
// requirements table: what `domus secrets check` renders and what the
// stage-5 row derives — one computation, two views, by construction the
// same answer. It never prints or returns values.
func (r *Resolver) AuditSecrets(ctx context.Context, envName string) (*SecretsReport, error) {
	proj, err := r.project()
	if err != nil {
		return nil, err
	}
	depl, ok := proj.Environments[envName]
	if !ok {
		return nil, fmt.Errorf("invalid environment: %s", envName)
	}
	if err := r.preflightVault(envName); err != nil {
		return nil, err
	}

	ecfg, err := r.vault(ctx, envName)
	if err != nil {
		var te *ToolingError
		if errors.As(err, &te) {
			return nil, fmt.Errorf("%w — install it to verify this environment's secrets", te)
		}
		return nil, fmt.Errorf("vault unreadable: %w", err)
	}

	values := ecfg.Secrets.ToEnvVars()
	// map iteration copies; take the local's address deliberately —
	// nothing here mutates the deployment.
	required := RequiredSecrets(&depl)
	rep := &SecretsReport{Env: envName, Required: len(required), Findings: make([]SecretFinding, 0, len(required))}
	for _, req := range required {
		f := SecretFinding{Key: req.Key, Set: strings.TrimSpace(values[req.Key]) != "", Purpose: req.Purpose}
		rep.Findings = append(rep.Findings, f)
		if !f.Set {
			rep.Open = append(rep.Open, f)
		}
	}
	return rep, nil
}

// preflightVault names the completing stage for missing prerequisites —
// generate owns the .env, setup owns the encrypted vault — so a check on
// an un-bootstrapped environment reads as guidance, not as a decrypt
// failure. Env file first: it is the earlier stage.
func (r *Resolver) preflightVault(envName string) error {
	for _, f := range []struct {
		path, missing, hint string
	}{
		{r.Paths.EnvFile(envName),
			"no env file for " + envName,
			"run 'domus env generate' first"},
		{r.Paths.SecretsFile(envName),
			"no encrypted secrets for " + envName,
			"run 'domus deploy setup -e " + envName + "' first"},
	} {
		absent, err := r.statAbsent(f.path)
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
	// the completing stage is known, so the audit — and the walk's secrets
	// row — reads as guidance. The keys row reports the same fact (see
	// checkKeys) and blocks this one upstream; this is the voice for
	// callers that arrive at the audit directly ('--stage secrets').
	if recipient, err := env.AgeRecipientForEnv(r.FS, r.Paths.SopsConfigFile(), envName); err == nil {
		if sealed, err := env.AgeVaultRecipients(r.FS, r.Paths.SecretsFile(envName)); err == nil &&
			len(sealed) > 0 && !env.HasAgeRecipient(sealed, recipient) {
			return fmt.Errorf("encrypted secrets for %s are sealed to a different age key — "+
				"run 'domus deploy setup -e %s' to re-key them", envName, envName)
		}
	}
	return nil
}

// vault decrypts once per environment per run (perf trick #2) and gates
// on tooling before exec'ing: sops must exist, or the verdict is
// unverified, never a spawn error.
func (r *Resolver) vault(ctx context.Context, envName string) (*env.EnvConfig, error) {
	if r.secrets == nil {
		r.secrets = map[string]vaultLoad{}
	}
	if c, ok := r.secrets[envName]; ok {
		return c.cfg, c.err
	}
	cfg, err := r.loadVault(ctx, envName)
	r.secrets[envName] = vaultLoad{cfg: cfg, err: err}
	return cfg, err
}

func (r *Resolver) loadVault(ctx context.Context, envName string) (*env.EnvConfig, error) {
	if _, err := r.LookPath("sops"); err != nil {
		return nil, &ToolingError{Tool: "sops"}
	}
	return r.Loader.Load(ctx, env.EnvName(envName))
}

type vaultLoad struct {
	cfg *env.EnvConfig
	err error
}

// checkSecrets is the stage-5 verdict row. A decrypt failure is Missing,
// not unverified: the condition genuinely does not hold, and the stack
// would fail on the very same error at deploy — --strict must be able to
// catch it. Only absent tooling is unverified.
func (r *Resolver) checkSecrets(ctx context.Context, def stageDef, envName string) Result {
	rep, err := r.AuditSecrets(ctx, envName)
	if err != nil {
		var te *ToolingError
		if errors.As(err, &te) {
			return Result{Stage: def.id, Env: envName,
				Detail: err.Error()}
		}
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: brief(err), Hint: def.hintFor(envName)}
	}
	if len(rep.Open) > 0 {
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: fmt.Sprintf("%d of %d required secrets unset", len(rep.Open), rep.Required),
			Hint:   def.hintFor(envName)}
	}
	return Result{Stage: def.id, Env: envName, Status: Done,
		Detail: fmt.Sprintf("all %d required secrets set", rep.Required)}
}
