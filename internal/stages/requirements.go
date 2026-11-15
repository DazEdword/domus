package stages

import (
	"reflect"
	"strings"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
)

// SeedKind tells the create path (secrets.Service.GenerateSecretsTemplate)
// how a key's value starts. It lives in THIS package because it is the
// same knowledge the audit needs: which keys are minted, which are
// defaulted, which only ever arrive from a human or an openssl run.
type SeedKind uint8

const (
	// SeedGenerated: fresh random secret (16-byte hex).
	SeedGenerated SeedKind = iota
	// SeedLongSecret: 32-byte hex — OIDC client secrets.
	SeedLongSecret
	// SeedUserSupplied: starts empty, always. Whether the emptiness is
	// open work or intentional is decided by When — nowhere else.
	SeedUserSupplied
	// SeedDefault: fixed value (GRAFANA_ADMIN_USER).
	SeedDefault
	// SeedRSAKey: multiline PEM via the keygen (AUTHELIA_OIDC_KEY).
	SeedRSAKey
)

// Requirement is one row of the required-secrets vocabulary: the only
// place any key's requiredness, purpose and seed are written down. Four
// consumers read it — create-path emptiness, the secrets audit, the
// stage-5 checklist row, and the sequencer's check→edit→re-audit guidance —
// and none of them may keep a private list.
type Requirement struct {
	Key     string
	Purpose string // guidance for user-supplied keys: where to mint, which scope
	Seed    SeedKind
	Default string // only for SeedDefault
	// When decides requiredness from the RESOLVED deployment. It keys on
	// configuration, never on the environment's name: "dev skips SMTP" is
	// the Mailpit toggle's contract, not a string coincidence — rename the
	// env and the rule follows the truth. nil means always.
	When func(*config.Deployment) bool
}

// Applies reports whether the key is required for this deployment.
func (q Requirement) Applies(cfg *config.Deployment) bool {
	return q.When == nil || q.When(cfg)
}

func needsSMTP(cfg *config.Deployment) bool  { return cfg.SMTP.Host != "" && !cfg.Compose.Mailpit }
func needsDesec(cfg *config.Deployment) bool { return cfg.Compose.CaddyDesec }
func needsB2(cfg *config.Deployment) bool    { return strings.HasPrefix(cfg.Restic.Repository, "b2:") }

// overrides lists the keys that deviate from the plain
// always-required-and-randomly-generated baseline. Any new env.Secrets
// field falls into that baseline automatically; the drift-guard tests keep
// both directions honest.
var overrides = []Requirement{
	{Key: "DESEC_TOKEN", Seed: SeedUserSupplied, When: needsDesec,
		Purpose: "deSEC API token with DNS update scope — mint at my.desec.io (Account → API tokens)"},
	{Key: "SMTP_PASSWORD", Seed: SeedUserSupplied, When: needsSMTP,
		Purpose: "relay password for SMTP_USER at the configured SMTP host (Mailpit environments need none)"},
	{Key: "B2_ACCOUNT_ID", Seed: SeedUserSupplied, When: needsB2,
		Purpose: "Backblaze B2 keyID for the bucket named in RESTIC_REPOSITORY"},
	{Key: "B2_ACCOUNT_KEY", Seed: SeedUserSupplied, When: needsB2,
		Purpose: "matching B2 application key (must allow list and delete)"},
	{Key: "GRAFANA_ADMIN_USER", Seed: SeedDefault, Default: "admin"},
	{Key: "AUTHELIA_OIDC_KEY", Seed: SeedRSAKey},
	{Key: "IMMICH_OIDC_SECRET", Seed: SeedLongSecret},
	{Key: "SEAFILE_OIDC_SECRET", Seed: SeedLongSecret},
	{Key: "AFFINE_OIDC_SECRET", Seed: SeedLongSecret},
	{Key: "KITCHENOWL_OIDC_SECRET", Seed: SeedLongSecret},
}

var overrideByKey = func() map[string]Requirement {
	m := make(map[string]Requirement, len(overrides))
	for _, req := range overrides {
		m[req.Key] = req
	}
	return m
}()

// schemaKeys enumerates the vault's vocabulary: the json tags of
// env.Secrets, in field order. The struct IS the schema — the template it
// generates and the audit that reads it can never drift apart.
func schemaKeys() []string {
	t := reflect.TypeOf(env.Secrets{})
	keys := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("json"); tag != "" {
			keys = append(keys, tag)
		}
	}
	return keys
}

// SecretRequirements lists every vault key, schema order, table-annotated:
// what the create path materializes (the FULL set, so flipping a config
// knob later finds its key present) and what the audit filters.
func SecretRequirements() []Requirement {
	keys := schemaKeys()
	out := make([]Requirement, 0, len(keys))
	for _, key := range keys {
		req, ok := overrideByKey[key]
		if !ok {
			req = Requirement{Key: key, Seed: SeedGenerated}
		}
		req.Key = key
		out = append(out, req)
	}
	return out
}

// RequiredSecrets is the per-deployment subset: the second half of the
// keys row's "done when" — the vault decrypts AND every key listed here
// is non-empty.
func RequiredSecrets(cfg *config.Deployment) []Requirement {
	var out []Requirement
	for _, req := range SecretRequirements() {
		if req.Applies(cfg) {
			out = append(out, req)
		}
	}
	return out
}
