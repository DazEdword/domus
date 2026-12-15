package onboard

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
)

// AuditSecrets is the checklist's view of the env-layer vault audit:
// preflight → decrypt (once per environment per run) → classify against
// the requirements table. 'domus secrets check' runs the same computation
// through env.Auditor directly — one source, two views, never a drift.
// It never prints or returns values.
func (r *Resolver) AuditSecrets(ctx context.Context, envName string) (*env.SecretsReport, error) {
	proj, err := r.project()
	if err != nil {
		return nil, err
	}
	depl, ok := proj.Environments[envName]
	if !ok {
		return nil, config.ErrEnvNotInProject(envName)
	}
	aud := r.auditor()
	if err := aud.Preflight(envName); err != nil {
		return nil, err
	}
	ecfg, err := r.vault(ctx, envName)
	if err != nil {
		return nil, err
	}
	return env.Classify(envName, &depl, ecfg), nil
}

// auditor assembles the env-layer judge from this resolver's seams, so a
// test that swaps Loader or LookPath swaps them for the audit too.
func (r *Resolver) auditor() *env.Auditor {
	return &env.Auditor{Paths: r.Paths, FS: r.FS, Loader: r.Loader, LookPath: r.LookPath}
}

// vault decrypts once per environment per run (perf trick #2).
func (r *Resolver) vault(ctx context.Context, envName string) (*env.EnvConfig, error) {
	if r.secrets == nil {
		r.secrets = map[string]vaultLoad{}
	}
	if c, ok := r.secrets[envName]; ok {
		return c.cfg, c.err
	}
	r.report(Secrets, envName) // sops + age: the decrypt is the slow one
	cfg, err := r.auditor().LoadVault(ctx, envName)
	r.secrets[envName] = vaultLoad{cfg: cfg, err: err}
	return cfg, err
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
		var te *env.ToolingError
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
