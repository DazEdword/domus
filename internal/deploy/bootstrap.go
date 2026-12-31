package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/env"
)

// Step is one first-startup action.
type Step struct {
	ID      string
	Service string // hostname key or service domain
	Title   string // table row label
	// Guidance is the human how-to and fallback when Run fails.
	Guidance string
	// Done probes whether the effect exists; Run performs the step.
	Done func(ctx context.Context, deps StepDeps) (bool, error)
	Run  func(ctx context.Context, deps StepDeps) error
}

// StepDeps carries dependencies for a step probe or action.
type StepDeps struct {
	EnvName    string
	AccessURLs map[string]string
	Vault      map[string]string  // secret NAME → value; never rendered
	Cfg        *config.Deployment // users, groups, restic enablement

	// Exec runs a command in a stack container; RestartService restarts one service.
	Exec           func(ctx context.Context, service string, cmd []string) (string, error)
	RestartService func(ctx context.Context, service string) error
	HTTP           *http.Client // bounded; accepts dev's self-signed certs

	// Admin is the photos step's account; nil means none was resolved.
	Admin *ImmichAdmin

	// PromptAdminPassword prompts only once signup is confirmed open; nil means no prompter.
	PromptAdminPassword func() (string, error)
}

// ImmichAdmin is the account the photos-admin step signs up.
type ImmichAdmin struct {
	Username string
	Email    string
	Name     string
	Password string
}

// StepStatus is one step's state.
type StepStatus uint8

const (
	StepOpen StepStatus = iota
	StepDone
	// StepUnknown means the probe could not answer.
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

// Steps returns enabled first-startup steps in order; a nil cfg (no
// deployment loaded yet) reads as the full stack through Deployment.Enabled.
func Steps(cfg *config.Deployment) []Step {
	steps := []Step{
		stepPGDatabases(),
		stepLLDAPSeed(),
	}
	if cfg.Enabled(config.ServiceDrive) {
		steps = append(steps, stepSeafileRestart())
	}
	if cfg.Enabled(config.ServicePhotos) {
		steps = append(steps, stepPhotosAdmin())
	}
	if cfg.Enabled(config.ServicePasswords) {
		steps = append(steps, stepVaultwardenSSO())
	}
	if cfg == nil || cfg.Restic.Enabled {
		steps = append(steps, stepBackupInit())
	}
	return steps
}

// Read-only queries run inside the postgres container.
const (
	pgListDatabases        = `psql -U "$POSTGRES_USER" -d postgres -Atc "SELECT datname FROM pg_database"`
	pgListImmichExtensions = `psql -U "$POSTGRES_USER" -d immich -Atc "SELECT extname FROM pg_extension WHERE extname IN ('vector', 'vchord')"`
)

// expectedPGDatabases mirrors init-databases.sh service gates; a nil Cfg
// means the full stack (Deployment.Enabled is nil-safe).
func expectedPGDatabases(d StepDeps) []string {
	dbs := []string{"authelia"}
	if d.Cfg.Enabled(config.ServicePhotos) {
		dbs = append(dbs, "immich")
	}
	if d.Vault["LLDAP_DB_PASSWORD"] != "" {
		dbs = append(dbs, "lldap")
	}
	if d.Cfg.Enabled(config.ServiceWiki) {
		dbs = append(dbs, "affine")
	}
	if d.Cfg.Enabled(config.ServiceAccounting) && d.Vault["FIREFLY_DB_PASSWORD"] != "" {
		dbs = append(dbs, "firefly")
	}
	if d.Cfg.Enabled(config.ServiceShopping) && d.Vault["KITCHENOWL_DB_PASSWORD"] != "" {
		dbs = append(dbs, "kitchenowl")
	}
	if d.Cfg.Enabled(config.ServicePasswords) && d.Vault["VAULTWARDEN_DB_PASSWORD"] != "" {
		dbs = append(dbs, "vaultwarden")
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
			return false, nil
		}
	}
	if !d.Cfg.Enabled(config.ServicePhotos) {
		return true, nil
	}
	exts, err := d.Exec(ctx, "postgres", []string{"sh", "-c", pgListImmichExtensions})
	if err != nil {
		return false, fmt.Errorf("immich database exists but its extension listing failed: %w", err)
	}
	hay := " " + strings.Join(strings.Fields(exts), " ") + " "
	for _, want := range []string{"vector", "vchord"} {
		if !strings.Contains(hay, " "+want+" ") {
			return false, nil
		}
	}
	return true, nil
}

// lldapListingScript prints users/groups as JSON; exit 3 means admin login rejected.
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

// immichSignUpPath is setup-gated: public until the first admin exists.
const immichSignUpPath = "/api/auth/admin-sign-up"

// immichHasAdmin treats guard wording as admin exists and 400 as signup open.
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
		return false, nil
	}
	return false, fmt.Errorf("immich probe: %d: %s", status, body)
}

// immichColdStatus reports answers that mean "not ready yet".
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

// immichSignUpBody falls back to the email for the display name.
func immichSignUpBody(a *ImmichAdmin) string {
	name := a.Name
	if name == "" {
		name = a.Email
	}
	return fmt.Sprintf(`{"email":%q,"password":%q,"name":%q}`, a.Email, a.Password, name)
}

// immichSignUpGrace bounds cold-start retries (var for tests).
var immichSignUpGrace = 90 * time.Second

// immichSignUpWait is the retry pause (var for tests).
var immichSignUpWait = 3 * time.Second

// immichSignUpWithRetry prompts for a password only after the guard confirms signup is open.
func immichSignUpWithRetry(ctx context.Context, d StepDeps) error {
	status, body, err := immichAwaitGuard(ctx, d)
	if err != nil {
		return err
	}
	switch {
	case immichAdminExistsWording(body):
		return nil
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
		d.Admin.Password = pw // in memory only
	}
	return immichCommitSignUp(ctx, d)
}

// immichAwaitGuard retries the credential-less guard until a verdict or grace expiry.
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

// immichCommitSignUp retries only cold-start failures.
func immichCommitSignUp(ctx context.Context, d StepDeps) error {
	deadline := time.Now().Add(immichSignUpGrace)
	for {
		status, body, err := immichPost(ctx, d, immichSignUpPath, immichSignUpBody(d.Admin))
		if err == nil && !immichColdStatus(status) {
			if status == http.StatusCreated || status == http.StatusOK {
				return nil
			}
			if immichAdminExistsWording(body) {
				return nil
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

// seafileSettingsProbe checks the OAuth fragment; first boot overwrites it.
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

// vaultSSOProbe runs inside the vault container. It reuses the exact request an
// SSO login makes — discover the authority named by SSO_AUTHORITY — so it is a
// verdict on the login path, not on some parallel check. The image ships curl,
// and Vaultwarden re-discovers per login, so a yes here means a login can work.
// -m bounds curl itself: a blackholed connect would otherwise stall the exec
// for the kernel's ~2-minute default, twice the probe beat.
const vaultSSOProbe = `curl -fsS -m 10 -o /dev/null "$SSO_AUTHORITY/.well-known/openid-configuration" 2>/dev/null && echo yes || echo no`

func probeVaultwardenSSO(ctx context.Context, d StepDeps) (bool, error) {
	if d.Exec == nil {
		return false, errors.New("vaultwarden-sso: no exec seam")
	}
	out, err := d.Exec(ctx, "vaultwarden", []string{"sh", "-c", vaultSSOProbe})
	if err != nil {
		return false, fmt.Errorf("vaultwarden probe failed (is the container up?) — %s", strings.TrimSpace(err.Error()))
	}
	switch answer := strings.TrimSpace(out); answer {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	default:
		return false, fmt.Errorf("vaultwarden probe: unreadable answer %q", answer)
	}
}

func stepVaultwardenSSO() Step {
	return Step{
		ID: "vaultwarden-sso", Service: "passwords", Title: "Verify the vault reaches its SSO authority",
		Guidance: "Vaultwarden logs nobody in until it can fetch the OIDC discovery document " +
			"from its authority, and it does that over TLS from inside its own container. Under " +
			"`tls: internal` (dev) that means the Caddy certificate has to be in the vault's trust " +
			"store — the dev overlay imports it at container start, so restarting the service " +
			"re-runs the import once Caddy has minted the root. By hand: domus deploy shell " +
			"vaultwarden -e <env> → curl -fsS \"$SSO_AUTHORITY/.well-known/openid-configuration\".",
		Done: probeVaultwardenSSO,
		Run: func(ctx context.Context, d StepDeps) error {
			if d.RestartService == nil {
				return errors.New("vaultwarden-sso: no restart seam")
			}
			if err := d.RestartService(ctx, "vaultwarden"); err != nil {
				return err
			}
			deadline := time.Now().Add(stepVerifyGrace)
			var lastErr error
			for {
				ok, err := probeVaultwardenSSO(ctx, d)
				// A failed exec means "not yet", not "no": a vault that is
				// still booting (or crash-looping on unset secrets) answers
				// with an error, and aborting on the first one turns a cold
				// stack into a false failure the operator re-runs blind.
				if err != nil {
					lastErr = err
				} else if ok {
					return nil
				} else {
					lastErr = nil
				}
				if time.Now().After(deadline) || ctx.Err() != nil {
					if lastErr != nil {
						return fmt.Errorf("vaultwarden restarted but its probe keeps failing (%v) — is it crash-looping? "+
							"'domus deploy logs vaultwarden'; secrets unset after an upgrade need 'domus secrets fill'", lastErr)
					}
					return fmt.Errorf("vaultwarden restarted but it still cannot reach its SSO authority — " +
						"check the auth hostname, the Authelia container, and 'domus deploy logs vaultwarden'")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(verifyBeat):
				}
			}
		},
	}
}
