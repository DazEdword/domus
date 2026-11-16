package deploy

import "context"

// First-startup step registry (see the onboarding plan, Stage 7).
//
// After a healthy `deploy up` the stack is STARTED but not USABLE:
// directory users exist only after the admin seeds them, object stores
// need their first account, workspaces and repositories must be created,
// and the backup/mail promises are unproven. Compose cannot make any of
// that true — application state can. This registry is the slot where
// that knowledge lives, designed so automation lands per step without
// any detection, status, or sequencer code changing.
//
// Phase 0 (today): the registry carries the full, ordered, accurate
// guidance for every step; Auto=false and Done/Run nil across the board.
// The status checklist caps the row at unverified with an honest
// "steps not yet automatable" — never a fake ✗, never a lie. Automating
// a step later means implementing Done + Run and flipping Auto; nothing
// else moves.
//
// Probes run over HTTPS against the environment's access URLs — never
// `docker exec` — so local and remote environments behave identically.
// Run is create-if-not-exists, so an interrupted step resumes like every
// other stage.

// Step is one first-startup action.
type Step struct {
	ID      string
	Service string // canonical hostname catalog key (auth, drive, photos…)
	// or a cross-cutting domain (backup, mail, observability).
	Title    string // one line in the table
	Guidance string // the human how-to; Phase 0 is the deliverable
	Auto     bool
	// Done probes whether the step's effect already exists in the stack.
	// nil exactly when Auto is false.
	Done func(ctx context.Context, deps StepDeps) (bool, error)
	// Run performs the step when Done says it hasn't happened.
	// nil exactly when Auto is false.
	Run func(ctx context.Context, deps StepDeps) error
}

// StepDeps is everything a probe or action may need, sourced from paths
// the walk already resolves: per-service base URLs from the deployment's
// AccessURLs and the vault's values by key name.
type StepDeps struct {
	EnvName    string
	AccessURLs map[string]string
	Vault      map[string]string // secret NAME → value; never rendered
}

// StepStatus is one step's state for tables and the checklist.
type StepStatus uint8

const (
	// StepGuidance: not automatable yet — no probe exists, so no verdict
	// does. Phase 0: every step.
	StepGuidance StepStatus = iota
	StepOpen
	StepDone
	// StepUnknown: the probe exists but could not answer (stack
	// unreachable) — the unverified state, in the checklist vocabulary.
	StepUnknown
)

func (s StepStatus) String() string {
	switch s {
	case StepOpen:
		return "open"
	case StepDone:
		return "done"
	case StepUnknown:
		return "unverified"
	}
	return "guidance"
}

// Status classifies the step: guidance-only when not automatable, else
// whatever the probe says.
func (s Step) Status(ctx context.Context, deps StepDeps) (StepStatus, error) {
	if !s.Auto || s.Done == nil {
		return StepGuidance, nil
	}
	ok, err := s.Done(ctx, deps)
	if err != nil {
		return StepUnknown, err
	}
	if ok {
		return StepDone, nil
	}
	return StepOpen, nil
}

// Steps is the Phase 0 registry, ordered the way the stack should be
// made usable: identity first, then each application, then the proofs.
// Guidance text is written for a competent self-hoster: exact entry
// points and vault keys, not brand explanation.
func Steps() []Step {
	return steps
}

var steps = []Step{
	{ID: "lldap-admin", Service: "auth", Title: "Set the LLDAP admin password",
		Guidance: "Sign in to the LLDAP admin UI as \"admin\" using LLDAP_ADMIN_PASSWORD from the vault, then change it if the vault value was a placeholder."},
	{ID: "auth-portal", Service: "auth", Title: "Confirm the SSO portal",
		Guidance: "Sign in at the auth URL — accounts come from LLDAP, so do this after the admin step. Register a passkey or TOTP for at least one account before adding the family."},
	{ID: "drive-admin", Service: "drive", Title: "Confirm the Seafile admin account",
		Guidance: "Sign in at the drive URL with SEAFILE_ADMIN_EMAIL / SEAFILE_ADMIN_PASSWORD from the vault; create the first team library."},
	{ID: "photos-admin", Service: "photos", Title: "Complete Immich's initial setup",
		Guidance: "The FIRST account to sign in at the photos URL (via SSO) becomes the Immich admin. Review library settings once the machine-learning container has finished its first model load."},
	{ID: "wiki-workspace", Service: "wiki", Title: "Create the first AFFiNE workspace",
		Guidance: "Sign in at the wiki URL with a family account and create the shared workspace; confirm the SSO profile import worked before inviting others."},
	{ID: "accounting-setup", Service: "accounting", Title: "Run Firefly III's setup",
		Guidance: "Open the accounting URL; when prompted for the app key, use FIREFLY_APP_KEY from the vault. Connect the first bank source or CSV import afterwards."},
	{ID: "shopping-family", Service: "shopping", Title: "Create the KitchenOwl family",
		Guidance: "Sign in at the shopping URL and create the family; the rest of the household joins by invite."},
	{ID: "calendar-check", Service: "calendar", Title: "Prove a CalDAV round trip",
		Guidance: "Create one calendar from the calendar URL or a client on a family account; confirm it appears on a second device before trusting sync."},
	{ID: "contacts-check", Service: "contacts", Title: "Prove a CardDAV round trip",
		Guidance: "Add one contact through the contacts URL or client and confirm it syncs to a phone."},
	{ID: "backup-init", Service: "backup", Title: "Initialize the backup repository",
		Guidance: "Run: domus backup run -e <env> — the first run initializes the restic repository. Confirm with: domus backup list -e <env>."},
	{ID: "restore-proof", Service: "backup", Title: "Prove one restore",
		Guidance: "A backup that was never restored is a hope, not a plan: run: domus restore verify -e <env> against the first snapshot."},
	{ID: "smtp-proof", Service: "mail", Title: "Prove outbound mail",
		Guidance: "Trigger a password-reset email from the portal and confirm delivery — on dev, Mailpit's UI shows it; elsewhere check the receiving inbox and spam folder."},
	{ID: "observability-datasources", Service: "observability", Title: "Verify Grafana's datasources",
		Guidance: "Start the telemetry stack (domus deploy otel up -e <env>), sign into Grafana with GRAFANA_ADMIN_USER / GRAFANA_ADMIN_PASSWORD, and confirm the Prometheus and Loki datasources return data."},
}
