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
// Every registered step is automated: the human validation steps moved to
// the sign-off guide (how-to/sign-off-the-stack) and are not rows here.

// Step is one first-startup action.
type Step struct {
	ID      string
	Service string // hostname catalog key (auth, drive…) or domain (backup, mail…)
	Title   string // one line in the table
	// Guidance is the human how-to; also the fallback when Run fails.
	Guidance string
	// Done probes whether the effect exists; Run performs the step.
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

	// PromptAdminPassword asks the human for the first admin password at
	// the moment the Immich API has confirmed signup is OPEN — never while
	// the server is cold or the instance already has an owner. Admin.Password
	// (from the manifest, dev creds) wins when set; nil means no prompter.
	PromptAdminPassword func() (string, error)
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
	StepOpen StepStatus = iota
	StepDone
	// StepUnknown: the probe exists but could not answer.
	StepUnknown
)

func (s StepStatus) String() string {
	switch s {
	case StepDone:
		return "done"
	case StepUnknown:
		return "unverified"
	}
	return "open"
}

// Status classifies the step with its probe.
func (s Step) Status(ctx context.Context, deps StepDeps) (StepStatus, error) {
	if s.Done == nil {
		return StepUnknown, fmt.Errorf("step %q has no probe", s.ID)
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

// Steps returns the ordered registry: databases, then identity, then
// applications, then backups. The database step leads because every step
// below needs its schema home — and a bootstrap that died mid-init is
// exactly the damage the rest of the registry would otherwise inherit as
// mystery app failures. The backup step appears only when restic is
// enabled — or when cfg is nil (degraded table), so its row stays visible
// as unverified.
func Steps(cfg *config.Deployment) []Step {
	steps := []Step{
		stepPGDatabases(),
		stepLLDAPSeed(),
		stepSeafileRestart(),
		stepPhotosAdmin(),
	}
	// cfg == nil keeps the backup row visible as unverified.
	if cfg == nil || cfg.Restic.Enabled {
		steps = append(steps, stepBackupInit())
	}
	return steps
}

// pgListDatabases / pgListImmichExtensions ask the live cluster from
// inside the postgres container over its Unix socket (POSTGRES_USER is
// the container's own compose-injected env). They are READ-ONLY listing
// queries; the repair path is the idempotent init script itself.
const (
	pgListDatabases        = `psql -U "$POSTGRES_USER" -d postgres -Atc "SELECT datname FROM pg_database"`
	pgListImmichExtensions = `psql -U "$POSTGRES_USER" -d immich -Atc "SELECT extname FROM pg_extension WHERE extname IN ('vector', 'vchord')"`
)

// expectedPGDatabases mirrors configs/postgresql/init-databases.sh:
// authelia, immich and affine always; lldap, firefly and kitchenowl only
// when their passwords reach the container (same conditions, same vault
// keys). Change one side and the script's own end-of-run verification
// names the drift — keep them in step deliberately.
func expectedPGDatabases(d StepDeps) []string {
	dbs := []string{"authelia", "immich", "affine"}
	for _, c := range []struct{ env, db string }{
		{"LLDAP_DB_PASSWORD", "lldap"},
		{"FIREFLY_DB_PASSWORD", "firefly"},
		{"KITCHENOWL_DB_PASSWORD", "kitchenowl"},
	} {
		if d.Vault[c.env] != "" {
			dbs = append(dbs, c.db)
		}
	}
	return dbs
}

func stepPGDatabases() Step {
	return Step{
		ID: "pg-databases", Service: "db", Title: "Finish the PostgreSQL databases and extensions",
		Guidance: "An interrupted first init (an OOM-killed postgres mid-migration) can leave databases " +
			"or immich's vector/vchord extensions half-created. domus re-runs the init script inside the " +
			"postgres container: create-if-not-exists, never destructive, and the script ENDS by naming " +
			"anything still missing. By hand: domus deploy shell postgres -e <env> → " +
			"bash /docker-entrypoint-initdb.d/init-databases.sh.",
		Done: probePGDatabases,
		Run: func(ctx context.Context, d StepDeps) error {
			out, err := d.Exec(ctx, "postgres", []string{"bash", "/docker-entrypoint-initdb.d/init-databases.sh"})
			if err != nil {
				// The script's own section echoes and INCOMPLETE line carry
				// the diagnosis; hand them to the operator verbatim.
				return fmt.Errorf("postgres init re-run failed: %w — %s", err, strings.TrimSpace(out))
			}
			return nil
		},
	}
}

func probePGDatabases(ctx context.Context, d StepDeps) (bool, error) {
	out, err := d.Exec(ctx, "postgres", []string{"sh", "-c", pgListDatabases})
	if err != nil {
		return false, fmt.Errorf("postgres did not answer the database listing — is it up? %w", err)
	}
	live := map[string]bool{}
	for _, name := range strings.Fields(out) {
		live[name] = true
	}
	for _, db := range expectedPGDatabases(d) {
		if !live[db] {
			// A repairable gap is OPEN (the Run closes it), never an error.
			return false, nil
		}
	}
	exts, err := d.Exec(ctx, "postgres", []string{"sh", "-c", pgListImmichExtensions})
	if err != nil {
		return false, fmt.Errorf("immich database exists but its extension listing failed: %w", err)
	}
	hay := " " + strings.Join(strings.Fields(exts), " ") + " "
	for _, want := range []string{"vector", "vchord"} {
		if !strings.Contains(hay, " "+want+" ") {
			return false, nil // half-created init: databases without extensions
		}
	}
	return true, nil
}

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
		ID: "lldap-admin", Service: "auth", Title: "Seed the LLDAP users and groups",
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
// A cold API (gateway errors while immich starts) is no verdict — the
// row's message says so, so operators are not told to "go bootstrap" a
// stack that cannot answer yet.
func immichHasAdmin(ctx context.Context, d StepDeps) (bool, error) {
	status, body, err := immichPost(ctx, d, immichSignUpPath, `{}`)
	if err != nil {
		return false, fmt.Errorf("photos API unreachable behind the proxy — immich is starting or down: %w", err)
	}
	if immichColdStatus(status) {
		return false, fmt.Errorf("photos API not answering yet (HTTP %d behind the proxy) — immich is starting or down; re-check with 'domus deploy status'", status)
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

// immichColdStatus lists the answers that mean "not there yet" rather
// than a verdict: gateway/upstream churn during container start, or a
// route the proxy had not wired when the request landed.
func immichColdStatus(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable,
		http.StatusTooManyRequests, http.StatusNotFound:
		return true
	}
	return false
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

// immichSignUpGrace bounds the retry against a cold-starting server; a
// wrong-credentials-shaped 4xx is a verdict and never retried. It is a
// var so the cold-path test does not spend ninety real seconds.
var immichSignUpGrace = 90 * time.Second

// immichSignUpWait is the between-retry pause; a var for the same reason.
var immichSignUpWait = 3 * time.Second

// immichSignUpWithRetry drives signup in two phases so a human is never
// asked for a secret against a server that cannot use it:
//
//  1. GUARD — credential-less POSTs decide the instance's state, retrying
//     past gateway churn while immich starts. "Admin exists" converges
//     with no prompt; a grace-spent cold server fails with no prompt.
//  2. COMMIT — only a confirmed-open guard earns the password prompt
//     (lazily, once), then the credentialed signup POST rides the same
//     cold grace in case the server blinks between phases.
func immichSignUpWithRetry(ctx context.Context, d StepDeps) error {
	status, body, err := immichAwaitGuard(ctx, d)
	if err != nil {
		return err
	}
	switch {
	case immichAdminExistsWording(body):
		return nil // converged elsewhere already
	case status != http.StatusBadRequest:
		return fmt.Errorf("immich admin signup: unexpected guard answer %d: %s", status, body)
	}

	if d.Admin.Password == "" {
		if d.PromptAdminPassword == nil {
			return fmt.Errorf("photos-admin: no local password and nothing to prompt for one — run this step interactively")
		}
		pw, err := d.PromptAdminPassword()
		if err != nil {
			return err
		}
		if pw == "" {
			return fmt.Errorf("photos-admin: no password given — the first Immich admin needs one")
		}
		d.Admin.Password = pw // this run only; domus stores nothing
	}
	return immichCommitSignUp(ctx, d)
}

// immichAwaitGuard retries the credential-less attempt until the API
// gives a real verdict or the grace is spent.
func immichAwaitGuard(ctx context.Context, d StepDeps) (int, string, error) {
	deadline := time.Now().Add(immichSignUpGrace)
	for {
		status, body, err := immichPost(ctx, d, immichSignUpPath, `{}`)
		if err == nil && !immichColdStatus(status) {
			return status, body, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if err != nil {
				return 0, "", fmt.Errorf("the photos API never answered within %s — immich is still starting or down; re-run bootstrap once 'domus deploy status' shows the service up: %w", immichSignUpGrace, err)
			}
			return 0, "", fmt.Errorf("the photos API never answered within %s (last: HTTP %d) — immich is still starting or down; re-run bootstrap once 'domus deploy status' shows the service up", immichSignUpGrace, status)
		}
		if err := immichWaitBeat(ctx); err != nil {
			return 0, "", err
		}
	}
}

// immichCommitSignUp sends the credentialed signup; only churn is retried.
func immichCommitSignUp(ctx context.Context, d StepDeps) error {
	deadline := time.Now().Add(immichSignUpGrace)
	for {
		status, body, err := immichPost(ctx, d, immichSignUpPath, immichSignUpBody(d.Admin))
		if err == nil && !immichColdStatus(status) {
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
				return fmt.Errorf("the photos API went cold during signup after opening: %w", err)
			}
			return fmt.Errorf("the photos API went cold during signup after opening (last: HTTP %d)", status)
		}
		if err := immichWaitBeat(ctx); err != nil {
			return err
		}
	}
}

// immichWaitBeat is the between-retries pause, cancellable with the run.
func immichWaitBeat(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(immichSignUpWait):
		return nil
	}
}

func stepPhotosAdmin() Step {
	return Step{
		ID: "photos-admin", Service: "photos", Title: "Create the first Immich admin",
		Guidance: "The first account owns the instance: domus signs up the manifest's admin-group user " +
			"through the setup-gated API and asks for a NEW local password only once the API confirms " +
			"signup is open (never while the server is cold or the instance already has an owner; " +
			"SSO logins ride Authelia afterwards). By hand: the first sign-in at the photos URL (via " +
			"SSO) becomes the admin.",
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
		ID: "backup-init", Service: "backup", Title: "Initialize the backup repository",
		Guidance: "domus runs restic init inside restic-scheduler (idempotent), then asks the backup " +
			"script itself (run-backup.sh --check) whether every declared data mount is present. " +
			"Missing mounts mean the running container predates the compose config: 'domus deploy up' " +
			"recreates it. By hand: domus deploy bootstrap -e <env> offers this step; confirm it, then " +
			"domus backup list -e <env> proves the repository answers.",
		Done: func(ctx context.Context, d StepDeps) (bool, error) {
			ok, err := probeResticRepo(ctx, d)
			if err != nil || !ok {
				return ok, err
			}

			if drift := verifyBackupMounts(ctx, d); drift != nil {
				return false, drift
			}
			return true, nil
		},
		Run: func(ctx context.Context, d StepDeps) error {
			out, err := d.Exec(ctx, "restic-scheduler", []string{"restic", "init"})
			if err != nil && !resticAlreadyInitialized(out+err.Error()) {
				return err
			}
			return verifyBackupMounts(ctx, d)
		},
	}
}

func verifyBackupMounts(ctx context.Context, d StepDeps) error {
	if _, err := d.Exec(ctx, "restic-scheduler", []string{"/usr/local/bin/run-backup.sh", "--check"}); err != nil {
		return fmt.Errorf("backup mount contract violated (recreate restic-scheduler with 'domus deploy up'): %w", err)
	}
	return nil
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
		ID: "seafile-restart", Service: "drive", Title: "Restart Seafile after first-run init",
		Guidance: "Seafile's first boot overwrites the OAuth settings fragment; one restart re-applies it, " +
			"and the step then waits for the drive URL to answer through the proxy (non-5xx) before it " +
			"reports done. A restart that leaves 502s is a failure.",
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
			if err := d.RestartService(ctx, "seafile"); err != nil {
				return err
			}
			url := d.AccessURLs["Drive"]
			if url == "" {
				// Nothing to verify against: the flow's post-run Done
				// probe still decides the row, and an env without a
				// Drive URL (custom access_urls) is told nothing false.
				return nil
			}
			if d.HTTP == nil {
				return fmt.Errorf("seafile-restart: restarted, but no HTTP client is wired to verify the drive route")
			}
			check := verifyDomain(ctx, d.HTTP, "Drive", url, time.Now().Add(stepVerifyGrace))
			if !check.OK {
				return fmt.Errorf("seafile restarted but %s still answers %s behind the proxy — check 'domus deploy logs seafile'", url, check.Answer())
			}
			return nil
		},
	}
}
