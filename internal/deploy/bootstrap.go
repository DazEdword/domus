package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
)

// First-startup step registry: closes the gap between a started stack and a
// usable one (directory seeded, backup repository created, admin signed up).
// It runs from the walk and `deploy bootstrap` only — never as a hook of
// `deploy up`. Done probes live stack state (HTTPS, or exec inside
// containers); Run is create-if-not-exists, so re-running converges.

// Step is one first-startup action.
type Step struct {
	ID      string
	Service string // hostname catalog key (auth, drive…) or domain (backup, mail…)
	Title   string // one line in the table
	// Guidance is the human how-to; also the fallback when Run fails.
	Guidance string
	Auto     bool
	// Done and Run are set exactly when Auto is true: Done probes whether
	// the effect exists, Run performs the step.
	Done func(ctx context.Context, deps StepDeps) (bool, error)
	Run  func(ctx context.Context, deps StepDeps) error
}

// StepDeps carries everything a probe or action needs, wired by the app
// layer.
type StepDeps struct {
	EnvName    string
	AccessURLs map[string]string
	Vault      map[string]string  // secret NAME → value; never rendered
	Cfg        *config.Deployment // users, groups, restic enablement: facts steps compare against

	// Exec runs a command inside a stack container (on the stack's host,
	// over SSH for remote environments); RestartService restarts one service.
	Exec           func(ctx context.Context, service string, cmd []string) (string, error)
	RestartService func(ctx context.Context, service string) error
	HTTP           *http.Client // bounded; accepts `tls: internal` self-signed certs

	// Admin is the photos step's account, resolved by the workflow layer
	// before Run; nil means the step must not invent one.
	Admin *ImmichAdmin
}

// ImmichAdmin is the account the photos-admin step signs up: identity from
// the manifest, password prompted and never stored.
type ImmichAdmin struct {
	Username string
	Email    string
	Name     string
	Password string
}

// StepStatus is one step's state for tables and the checklist.
type StepStatus uint8

const (
	// StepGuidance: not automatable, so no verdict exists.
	StepGuidance StepStatus = iota
	StepOpen
	StepDone
	// StepUnknown: the probe exists but could not answer.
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

// Steps returns the ordered registry: identity, then applications, then
// proofs. Backup steps appear only when restic is enabled — or when cfg is
// nil (degraded table), so their rows stay visible as unverified.
func Steps(cfg *config.Deployment) []Step {
	steps := []Step{
		stepLLDAPSeed(),
		stepAuthPortal(),
		stepSeafileRestart(),
		stepDriveAdmin(),
		stepPhotosAdmin(),
		stepWikiWorkspace(),
		stepAccountingSetup(),
		stepShoppingFamily(),
		stepCalendarCheck(),
		stepContactsCheck(),
	}
	// cfg == nil keeps the backup rows visible as unverified.
	if cfg == nil || cfg.Restic.Enabled {
		steps = append(steps, stepBackupInit(), stepRestoreProof())
	}
	steps = append(steps, stepSMTPProof(), stepObservability())
	return steps
}

// ---------------------------------------------------------------------------
// Automated steps
// ---------------------------------------------------------------------------

// lldapListingScript logs in as the directory admin with the container's own
// env credentials and prints users/groups as JSON (lldap v0.6.x GraphQL
// API). Exit 3 means "admin login rejected" — a rotated password is
// unverifiable, not unseeded.
const lldapListingScript = `base="${LLDAP_URL:-http://localhost:17170}"
user="${LLDAP_ADMIN_USERNAME:-admin}"
login=$(printf '{"username":"%s","password":"%s"}' "$user" "$LLDAP_ADMIN_PASSWORD")
tok=$(curl -sf -X POST "$base/auth/simple/login" -H 'Content-Type: application/json' -d "$login" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
[ -n "$tok" ] || exit 3
curl -sf -X POST "$base/api/graphql" -H 'Content-Type: application/json' -H "Authorization: Bearer $tok" \
  -d '{"query":"{ users { id } groups { displayName } }"}'`

func stepLLDAPSeed() Step {
	return Step{
		ID: "lldap-admin", Service: "auth", Title: "Seed the LLDAP users and groups", Auto: true,
		Guidance: "domus runs /app/bootstrap.sh against the container; it is create-if-not-exists. " +
			"By hand: domus deploy shell lldap -e <env> → /app/bootstrap.sh. Passwords are seeded once; " +
			"a rotated admin password makes this row unverifiable, not unseeded.",
		Done: probeLLDAPSeeded,
		Run: func(ctx context.Context, d StepDeps) error {
			_, err := d.Exec(ctx, "lldap", []string{"/app/bootstrap.sh"})
			return err
		},
	}
}

func probeLLDAPSeeded(ctx context.Context, d StepDeps) (bool, error) {
	if d.Cfg == nil {
		return false, fmt.Errorf("lldap probe: no deployment config")
	}
	out, err := d.Exec(ctx, "lldap", []string{"sh", "-c", lldapListingScript})
	if err != nil {
		if strings.Contains(err.Error(), "exit status 3") {
			return false, fmt.Errorf("lldap admin login rejected (password rotated?) — seed state unverifiable")
		}
		return false, fmt.Errorf("lldap probe failed: %w", err)
	}
	var resp struct {
		Data struct {
			Users []struct {
				ID string `json:"id"`
			} `json:"users"`
			Groups []struct {
				DisplayName string `json:"displayName"`
			} `json:"groups"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &resp); err != nil {
		return false, fmt.Errorf("lldap probe: unreadable directory listing: %w", err)
	}
	liveGroups := map[string]bool{}
	for _, g := range resp.Data.Groups {
		liveGroups[g.DisplayName] = true
	}
	liveUsers := map[string]bool{}
	for _, u := range resp.Data.Users {
		liveUsers[u.ID] = true
	}
	for _, g := range d.Cfg.LLDAP.Groups {
		if !liveGroups[g] {
			return false, nil
		}
	}
	for _, u := range d.Cfg.LLDAP.Users {
		if !liveUsers[u.ID] {
			return false, nil
		}
	}
	return true, nil
}

// immichSignUpPath is the setup-gated signup endpoint: public until the
// first admin exists. Caddy exempts /api/* from forward-auth.
const immichSignUpPath = "/api/auth/admin-sign-up"

// immichHasAdmin classifies an empty signup attempt: the setup-guard
// wording means an admin exists; a 400 means signup is still open.
func immichHasAdmin(ctx context.Context, d StepDeps) (bool, error) {
	status, body, err := immichPost(ctx, d, immichSignUpPath, `{}`)
	if err != nil {
		return false, err
	}
	if status == http.StatusCreated || status == http.StatusOK {
		return false, fmt.Errorf("immich probe: unexpected %d from admin-sign-up", status)
	}
	if immichAdminExistsWording(body) {
		return true, nil
	}
	if status == http.StatusBadRequest {
		return false, nil // guard passed, body rejected: setup still open
	}
	return false, fmt.Errorf("immich probe: %d: %s", status, body)
}

func immichAdminExistsWording(body string) bool {
	lower := strings.ToLower(body)
	return strings.Contains(lower, "admin setup is not available") ||
		strings.Contains(lower, "already has an admin")
}

// immichSignUpBody falls back to the email for the display name so
// Immich never rejects the signup for a missing name.
func immichSignUpBody(a *ImmichAdmin) string {
	name := a.Name
	if name == "" {
		name = a.Email
	}
	return fmt.Sprintf(`{"email":%q,"password":%q,"name":%q}`, a.Email, a.Password, name)
}

// immichSignUpGrace bounds the signup POST's retry against a cold-starting
// server; a wrong-credentials-shaped 4xx is a verdict and never retried.
const immichSignUpGrace = 90 * time.Second

func immichSignUpWithRetry(ctx context.Context, d StepDeps) error {
	deadline := time.Now().Add(immichSignUpGrace)
	for {
		status, body, err := immichPost(ctx, d, immichSignUpPath, immichSignUpBody(d.Admin))
		cold := err != nil || status == http.StatusBadGateway || status == http.StatusServiceUnavailable ||
			status == http.StatusTooManyRequests || status == http.StatusNotFound
		if !cold {
			if err != nil {
				return err
			}
			if status == http.StatusCreated || status == http.StatusOK {
				return nil
			}
			if immichAdminExistsWording(body) {
				return nil // converged elsewhere already
			}
			return fmt.Errorf("immich admin signup failed: %d: %s", status, body)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if err != nil {
				return fmt.Errorf("immich API never answered within %s: %w", immichSignUpGrace, err)
			}
			return fmt.Errorf("immich API still cold after %s: %d: %s", immichSignUpGrace, status, body)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func stepPhotosAdmin() Step {
	return Step{
		ID: "photos-admin", Service: "photos", Title: "Create the first Immich admin", Auto: true,
		Guidance: "The first account owns the instance: domus signs up the manifest's admin-group user " +
			"through the setup-gated API and asks for its local password once (SSO logins ride Authelia " +
			"afterwards). By hand: the first sign-in at the photos URL (via SSO) becomes the admin.",
		Done: immichHasAdmin,
		Run: func(ctx context.Context, d StepDeps) error {
			if d.Admin == nil || d.Admin.Email == "" {
				return fmt.Errorf("photos-admin: no admin candidate resolved — run onboard interactively")
			}
			return immichSignUpWithRetry(ctx, d)
		},
	}
}

func immichPost(ctx context.Context, d StepDeps, path, body string) (int, string, error) {
	base := d.AccessURLs["Photos"]
	if base == "" {
		return 0, "", fmt.Errorf("photos-admin: no Photos access URL for env %s", d.EnvName)
	}
	endpoint, err := url.JoinPath(base, path)
	if err != nil {
		return 0, "", fmt.Errorf("photos-admin: bad access URL %q: %w", base, err)
	}
	client := d.HTTP
	if client == nil {
		return 0, "", fmt.Errorf("photos-admin: no HTTP client wired")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close() //nolint:errcheck // drain-and-close
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<10))
	return res.StatusCode, string(raw), nil
}

func stepBackupInit() Step {
	return Step{
		ID: "backup-init", Service: "backup", Title: "Initialize the backup repository", Auto: true,
		Guidance: "domus runs restic init inside restic-scheduler (idempotent). By hand: " +
			"domus deploy bootstrap -e <env> offers this step; confirm it, then domus backup list -e <env> " +
			"proves the repository answers.",
		Done: probeResticRepo,
		Run: func(ctx context.Context, d StepDeps) error {
			out, err := d.Exec(ctx, "restic-scheduler", []string{"restic", "init"})
			if err != nil && resticAlreadyInitialized(out+err.Error()) {
				return nil // converged between probe and run
			}
			return err
		},
	}
}

func probeResticRepo(ctx context.Context, d StepDeps) (bool, error) {
	out, err := d.Exec(ctx, "restic-scheduler", []string{"restic", "cat", "config"})
	if err == nil && strings.Contains(out, "version") {
		return true, nil
	}
	if err != nil && env.ResticUninitialized(err.Error()+out) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("restic probe failed: %w", err)
	}
	return false, fmt.Errorf("restic probe: repository answered but not with a config")
}

func resticAlreadyInitialized(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "already initialized") ||
		strings.Contains(lower, "config file already exists") ||
		strings.Contains(lower, "already in use")
}

// seafileSettingsProbe checks the OAuth fragment in seahub_settings.py;
// Seafile's first boot rewrites the file, so "no" means the restart is owed.
const seafileSettingsProbe = `grep -q '^ENABLE_OAUTH = True' /shared/seafile/conf/seahub_settings.py 2>/dev/null && echo yes || echo no`

func stepSeafileRestart() Step {
	return Step{
		ID: "seafile-restart", Service: "drive", Title: "Restart Seafile after first-run init", Auto: true,
		Guidance: "Seafile's first boot overwrites the OAuth settings fragment; one restart re-applies it. " +
			"domus runs it once, when the probe says the fragment is missing. By hand: docker restart seafile.",
		Done: func(ctx context.Context, d StepDeps) (bool, error) {
			out, err := d.Exec(ctx, "seafile", []string{"sh", "-c", seafileSettingsProbe})
			if err != nil {
				return false, fmt.Errorf("seafile probe failed: %w", err)
			}
			switch strings.TrimSpace(out) {
			case "yes":
				return true, nil
			case "no":
				return false, nil
			default:
				return false, fmt.Errorf("seafile probe: unreadable answer %q", strings.TrimSpace(out))
			}
		},
		Run: func(ctx context.Context, d StepDeps) error {
			return d.RestartService(ctx, "seafile")
		},
	}
}

// ---------------------------------------------------------------------------
// Guidance steps (not automatable in this build)
// ---------------------------------------------------------------------------

func stepAuthPortal() Step {
	return Step{ID: "auth-portal", Service: "auth", Title: "Confirm the SSO portal",
		Guidance: "Sign in at the auth URL — accounts come from LLDAP, so do this after the seed step. Register a passkey or TOTP for at least one account before adding the family."}
}

func stepDriveAdmin() Step {
	return Step{ID: "drive-admin", Service: "drive", Title: "Confirm the Seafile admin account",
		Guidance: "Sign in at the drive URL with SEAFILE_ADMIN_EMAIL / SEAFILE_ADMIN_PASSWORD from the vault; create the first team library."}
}

func stepWikiWorkspace() Step {
	return Step{ID: "wiki-workspace", Service: "wiki", Title: "Create the first AFFiNE workspace",
		Guidance: "Sign in at the wiki URL with a family account and create the shared workspace; confirm the SSO profile import worked before inviting others."}
}

func stepAccountingSetup() Step {
	return Step{ID: "accounting-setup", Service: "accounting", Title: "Run Firefly III's setup",
		Guidance: "Open the accounting URL; when prompted for the app key, use FIREFLY_APP_KEY from the vault. Connect the first bank source or CSV import afterwards."}
}

func stepShoppingFamily() Step {
	return Step{ID: "shopping-family", Service: "shopping", Title: "Create the KitchenOwl family",
		Guidance: "Sign in at the shopping URL and create the family; the rest of the household joins by invite."}
}

func stepCalendarCheck() Step {
	return Step{ID: "calendar-check", Service: "calendar", Title: "Prove a CalDAV round trip",
		Guidance: "Create one calendar from the calendar URL or a client on a family account; confirm it appears on a second device before trusting sync."}
}

func stepContactsCheck() Step {
	return Step{ID: "contacts-check", Service: "contacts", Title: "Prove a CardDAV round trip",
		Guidance: "Add one contact through the contacts URL or client and confirm it syncs to a phone."}
}

func stepRestoreProof() Step {
	return Step{ID: "restore-proof", Service: "backup", Title: "Prove one restore",
		Guidance: "A backup that was never restored is a hope, not a plan: run: domus restore verify -e <env> against the first snapshot."}
}

func stepSMTPProof() Step {
	return Step{ID: "smtp-proof", Service: "mail", Title: "Prove outbound mail",
		Guidance: "Trigger a password-reset email from the portal and confirm delivery — on dev, Mailpit's UI shows it; elsewhere check the receiving inbox and spam folder."}
}

func stepObservability() Step {
	return Step{ID: "observability-datasources", Service: "observability", Title: "Verify Grafana's datasources",
		Guidance: "Start the telemetry stack (domus deploy otel up -e <env>), sign into Grafana with GRAFANA_ADMIN_USER / GRAFANA_ADMIN_PASSWORD, and confirm the Prometheus and Loki datasources return data."}
}
