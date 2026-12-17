package project

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/config"
)

// MaxUsers caps the per-user prompts. Families beyond this edit
// project.yaml by hand; the cap keeps the huh form's slot groups finite.
const MaxUsers = 12

// canonicalServices is the hostname catalog every project ships; users
// may rename the labels, never the keys.
var canonicalServices = []string{"auth", "calendar", "contacts", "drive", "photos", "wiki", "accounting", "shopping"}

// HostingOptions are the selectable hosting models with their labels.
var HostingOptions = []struct {
	Hosting Hosting
	Label   string
}{
	{HostingHomelab, "homelab: your own hardware in your local network"},
	{HostingVPS, "vps: remote cloud server"},
}

// UserAnswer is one family member collected by the wizard.
type UserAnswer struct {
	ID    string
	Name  string
	Email string
	Admin bool
}

// SubdomainRow is one service hostname collected by the wizard.
type SubdomainRow struct {
	Service string // catalog key, e.g. "drive" — never renamed by the wizard
	Label   string // hostname label, e.g. "files"
}

// Answers is the complete, presentation-agnostic wizard state. The wizard
// binds huh form fields directly to its fields; the model owns
// prefill from an existing project.yaml, conditionals, normalization,
// and the mapping onto a Spec — everything a test needs to assert
// without touching a terminal.
//
// TODO(engineering): this struct + its rule methods keep growing; if the
// wizard gains another section, split normalization/validation rules out of
// model.go into answers_rules.go to keep the state bag navigable.
type Answers struct {
	// Starting point
	Hosting Hosting
	Sources []string // existing environment names answers can base on
	Source  string   // chosen Sources entry

	// Project identity
	ProjectSlug string
	ProjectName string
	Realm       string
	Domain      string
	AdminEmail  string
	AcmeEmail   string
	Timezone    string

	// Service hostnames
	StandardHostnames bool
	Subdomains        []SubdomainRow // canonical order, rows always complete

	// Outbound mail
	SMTPEnabled bool
	SMTPHost    string
	SMTPPort    string // raw input; ToSpec parses with fallback
	SMTPUser    string

	// Family accounts
	UserCount  int
	KeepUsers  bool
	SeedUsers  []config.LLDAPUser // copied from the source env, password-free
	Users      []UserAnswer       // exactly MaxUsers slots
	Groups     []string           // LLDAP groups; empty => Spec defaults
	GrantAdmin bool               // review confirmed granting admin to the first user

	// Backups
	ResticRepository string
	LocalBackupMount string

	// Remote host
	RemoteHost string
	RemoteUser string
	RemotePort string
	RemoteDir  string
}

// NewAnswers seeds the wizard from the existing project.yaml (the shipped
// sample on a fresh clone, or DefaultBase when there is no file yet): shared
// values are set immediately, the source environment highlights the current
// hosting profile, and per-environment fields land via ApplySource.
func NewAnswers(existing *config.Project) *Answers {
	a := &Answers{
		Hosting:     HostingFromChoice(defaultHostingChoice(existing)),
		ProjectSlug: existing.Shared.Branding.ProjectSlug,
		// The human name stays exactly what the file says — including empty.
		// A fresh directory has no name to edit yet, so the prompt asks for
		// one instead of suggesting the product's own branding.
		ProjectName: existing.Shared.Branding.ProjectName,
		// The realm is branding, not an environment knob: every environment
		// carries the same one, derived from the project name when the file
		// left it blank (Resolve; an existing realm survives a rename).
		Realm:      existing.Shared.Branding.ProjectName,
		Timezone:   orDefault(existing.Shared.AppTimezone, config.DefaultTimezone),
		Subdomains: subdomainRows(existing.Shared.Subdomains),

		UserCount:   2,
		SMTPEnabled: true,
		SMTPPort:    DefaultSMTPPort,
		RemotePort:  DefaultSSHPort,

		Sources: existing.SortedEnvironmentNames(),
	}
	a.StandardHostnames = subdomainsAreDefault(a.currentSubdomainMap())
	a.Users = make([]UserAnswer, MaxUsers)
	a.Source = a.DefaultSource()
	return a
}

// HostingFromChoice maps a HostingOptions index back onto the model.
func HostingFromChoice(idx int) Hosting {
	if idx < 0 || idx >= len(HostingOptions) {
		return HostingHomelab
	}
	return HostingOptions[idx].Hosting
}

// hostingChoiceIndex is the inverse: the menu index for a hosting profile.
func hostingChoiceIndex(h Hosting) int {
	for i, o := range HostingOptions {
		if o.Hosting == h {
			return i
		}
	}
	return 0
}

// defaultSource points the base-values menu at the environment matching
// the chosen hosting profile, falling back to the first known one.
func (a *Answers) DefaultSource() string {
	name := a.Hosting.EnvName()
	for _, s := range a.Sources {
		if s == name {
			return s
		}
	}
	if len(a.Sources) > 0 {
		return a.Sources[0]
	}
	return ""
}

// ApplySource pre-fills every environment-derived field from the chosen
// source environment: this is the "existing project.yaml values are
// suggested, not ignored" behaviour. Values are deliberately overwritten
// — the source only changes between explicit Start runs, so a user's
// edits inside the answer sections below are never stomped.
func (a *Answers) ApplySource(existing *config.Project) {
	env, ok := existing.Environments[a.Source]
	if !ok {
		return
	}
	// Realm is deliberately NOT sourced from the environment: it is project
	// branding, identical across environments, owned by yourProject.
	a.Domain = env.Domain
	a.AdminEmail = env.AdminEmail
	a.AcmeEmail = env.ACMEEmail

	// A usable relay pre-answers "configure it"; an absent one does NOT
	// answer "defer" — the wizard's mandatory framing defaults to setting
	// it up, and the checklist keeps nagging until it is configured and
	// verified regardless.
	if smtpUsable(env.SMTP) {
		a.SMTPEnabled = true
	}
	a.SMTPHost = env.SMTP.Host
	if env.SMTP.Port >= 1 && env.SMTP.Port <= 65535 {
		a.SMTPPort = strconv.Itoa(env.SMTP.Port)
	}
	a.SMTPUser = env.SMTP.User

	a.SeedUsers = snapshotUsers(env.LLDAP.Users)
	a.Groups = append([]string(nil), env.LLDAP.Groups...)
	if n := len(a.SeedUsers); n > 0 {
		a.UserCount = min(n, MaxUsers)
		a.KeepUsers = true
	} else {
		a.KeepUsers = false
	}
	for i, u := range a.SeedUsers {
		if i >= MaxUsers {
			break
		}
		a.Users[i] = UserAnswer{
			ID:    u.ID,
			Name:  orDefault(u.DisplayName, u.ID),
			Email: u.Email,
			Admin: userIsAdmin(u),
		}
	}
	for i := len(a.SeedUsers); i < MaxUsers; i++ {
		a.Users[i] = UserAnswer{}
	}

	a.ResticRepository = env.Restic.Repository
	a.LocalBackupMount = env.Compose.LocalBackupMount
	a.RemoteHost = env.RemoteHost
	a.RemoteUser = env.RemoteUser
	a.RemotePort = orDefault(normalizeSSHPort(env.RemotePort), DefaultSSHPort)
	a.RemoteDir = env.RemoteDir
	a.GrantAdmin = false
}

// DefaultAdminEmail derives admin@<domain> when no source env carried one.
func (a *Answers) DefaultAdminEmail() string {
	return orDefault(a.AdminEmail, "admin@"+a.Domain)
}

// DefaultAcmeEmail suggests the admin mailbox for TLS registration — the
// person who owns the certificates is the person who reads their expiry
// notices.
func (a *Answers) DefaultAcmeEmail() string { return orDefault(a.AcmeEmail, a.DefaultAdminEmail()) }

// DefaultSMTPUser falls back to a hello@ mailbox on the project domain.
func (a *Answers) DefaultSMTPUser() string {
	return orDefault(a.SMTPUser, "hello@"+a.Domain)
}

// DefaultRemoteUser suggests root (the deploy guides seed a key for it).
func (a *Answers) DefaultRemoteUser() string { return orDefault(a.RemoteUser, "root") }

// DefaultRemoteDir suggests /opt/<project slug>.
func (a *Answers) DefaultRemoteDir() string {
	return orDefault(a.RemoteDir, remoteDirPrefix+a.ProjectSlug)
}

// DefaultRealm falls back to the project name.
func (a *Answers) DefaultRealm() string { return orDefault(a.Realm, a.ProjectName) }

// MailEnv names the environment the collected relay settings belong to:
// the source environment the wizard personalizes, falling back to the
// hosting profile's own name.
func (a *Answers) MailEnv() string {
	if a.Source != "" {
		return a.Source
	}
	return a.Hosting.EnvName()
}

// ShowSMTPFields gates the relay detail prompts: deferring the mandatory
// section skips the fields, never the consequence (the checklist's mail
// row stays Missing until a relay is configured and verified).
func (a *Answers) ShowSMTPFields() bool { return a.SMTPEnabled }

// ShowLocalBackup applies to homelab only — a VPS has no on-site disk.
func (a *Answers) ShowLocalBackup() bool { return a.Hosting == HostingHomelab }

// ShowKeepUsers offers to preserve the source environment's roster.
func (a *Answers) ShowKeepUsers() bool { return len(a.SeedUsers) > 0 }

// VisibleUserCount clamps the requested family size to the slot cap.
func (a *Answers) VisibleUserCount() int {
	if a.UserCount < 1 {
		return 1
	}
	return min(a.UserCount, MaxUsers)
}

// DefaultSlug suggests the machine slug: the stored one, or the project
// name slugged. The wizard shows it as the live placeholder of the slug
// prompt; a blank answer lets Resolve take it.
func (a *Answers) DefaultSlug() string { return orDefault(a.ProjectSlug, SlugFrom(a.ProjectName)) }

// SuggestedID is the login a member slot receives when its id is left
// blank: the display name slugged ("Jane Doe" → jane-doe). Pointer
// receiver so a field's live func sees edits as they happen.
func (u *UserAnswer) SuggestedID() string { return orDefault(u.ID, SlugFrom(u.Name)) }

// SuggestedUserEmail is the mailbox slot i receives when left blank: the
// admin's own for the first member, login@domain for the rest — the same
// fallback UsersList applies at build time.
func (a *Answers) SuggestedUserEmail(i int) string {
	u := a.Users[i]
	if u.Email != "" {
		return u.Email
	}
	if i == 0 {
		return a.DefaultAdminEmail()
	}
	return u.SuggestedID() + "@" + a.Domain
}

// Resolve finalizes the wizard answers: every field left blank takes the
// suggestion its prompt displayed — the derived slug, realm, admin and TLS
// mailboxes (Normalize's domain), the login ids built from display names,
// the first member's admin mailbox — then Normalize brings everything into
// spec shape. Non-empty answers are never rewritten: a login id that
// exists survives a rename of its display name, because silently moving a
// live deployment's usernames is worse than a stale suggestion.
//
// This replaces keystroke-level derivation: the prompts react through huh's
// live funcs (placeholders, hide conditions), and the model settles the
// consequences once, at the commit boundary.
func (a *Answers) Resolve() {
	a.Normalize()
	if a.KeepUsers && a.ShowKeepUsers() {
		return
	}
	for i := 0; i < min(a.VisibleUserCount(), len(a.Users)); i++ {
		u := &a.Users[i]
		if u.ID == "" {
			u.ID = SlugFrom(u.Name)
		}
		if i == 0 && u.Email == "" {
			u.Email = a.AdminEmail
		}
	}
}

// Normalize resolves the collected answers into a stable shape: derived
// emails, junk ports sanitized, "none" repository disabled, mount points
// defaulted. Idempotent; safe to call repeatedly.
func (a *Answers) Normalize() {
	if a.ProjectSlug == "" {
		a.ProjectSlug = SlugFrom(a.ProjectName)
	}
	a.Realm = a.DefaultRealm()
	a.Domain = strings.ToLower(strings.TrimSpace(a.Domain))
	a.AdminEmail = a.DefaultAdminEmail()
	a.AcmeEmail = orDefault(a.AcmeEmail, a.AdminEmail)
	a.Timezone = orDefault(strings.TrimSpace(a.Timezone), config.DefaultTimezone)
	a.UserCount = a.VisibleUserCount()

	if a.SMTPEnabled {
		a.SMTPHost = strings.ToLower(strings.TrimSpace(a.SMTPHost))
		port, err := strconv.Atoi(strings.TrimSpace(a.SMTPPort))
		if err != nil || port < 1 || port > 65535 {
			a.SMTPPort = DefaultSMTPPort
		} else {
			a.SMTPPort = strconv.Itoa(port)
		}
		a.SMTPUser = a.DefaultSMTPUser()
	} else {
		a.SMTPHost, a.SMTPUser = "", ""
		a.SMTPPort = DefaultSMTPPort
	}

	if resticDisabled(a.ResticRepository) {
		a.ResticRepository = ""
	}
	if a.ShowLocalBackup() && a.ResticRepository != "" {
		a.LocalBackupMount = orDefault(a.LocalBackupMount, defaultLocalBackupMount)
	}
	if !a.ShowLocalBackup() {
		a.LocalBackupMount = ""
	}

	a.RemoteHost = strings.TrimSpace(a.RemoteHost)
	a.RemoteUser = a.DefaultRemoteUser()
	a.RemotePort = orDefault(normalizeSSHPort(strings.TrimSpace(a.RemotePort)), DefaultSSHPort)
	a.RemoteDir = a.DefaultRemoteDir()

	a.Subdomains = subdomainRows(a.currentSubdomainMap())
}

// HasAdmin reports whether the resulting roster carries an admin.
func (a *Answers) HasAdmin() bool {
	if a.KeepUsers && a.ShowKeepUsers() {
		for _, u := range a.SeedUsers {
			if userIsAdmin(u) {
				return true
			}
		}
		return false
	}
	for i := 0; i < a.VisibleUserCount(); i++ {
		if a.Users[i].ID != "" && a.Users[i].Admin {
			return true
		}
	}
	return false
}

// NeedsAdminGrant is what the review asks when the roster would end up
// without an administrator (every slot declined explicitly).
func (a *Answers) NeedsAdminGrant() bool {
	return !a.GrantAdmin && len(a.UsersList()) > 0 && !a.HasAdmin()
}

// AdminGrantPrompt renders the review question for the grant path. The
// empty-roster answer is defensive: NeedsAdminGrant guards the only call
// site today, and a future caller must not panic.
func (a *Answers) AdminGrantPrompt() string {
	if users := a.UsersList(); len(users) > 0 {
		return fmt.Sprintf("No administrator selected — grant admin to %q?", users[0].ID)
	}
	return "No administrator selected — grant admin to the first user?"
}

// UsersList materializes the roster: the kept snapshot or the collected
// slots, emails rebuilt from the login id when empty, passwords never
// carried (hosting credentials are seeded via SOPS). The review's grant
// confirmation applies only while nobody else is admin.
func (a *Answers) UsersList() []config.LLDAPUser {
	var users []config.LLDAPUser
	if a.KeepUsers && a.ShowKeepUsers() {
		users = snapshotUsers(a.SeedUsers)
	} else {
		for i := 0; i < a.VisibleUserCount(); i++ {
			u := a.Users[i]
			if strings.TrimSpace(u.ID) == "" {
				continue
			}
			groups := []string{"family"}
			if u.Admin {
				groups = []string{"admin", "family"}
			}
			users = append(users, config.LLDAPUser{
				ID: u.ID, DisplayName: orDefault(strings.TrimSpace(u.Name), u.ID),
				Email:  orDefault(u.Email, u.ID+"@"+a.Domain),
				Groups: groups,
			})
		}
	}
	if a.GrantAdmin && len(users) > 0 && !a.HasAdmin() {
		users[0].Groups = []string{"admin", "family"}
	}
	return users
}

// currentSubdomainMap returns the collected hostname labels keyed by
// service, filling missing entries with the canonical catalog.
func (a *Answers) currentSubdomainMap() map[string]string {
	out := DefaultSubdomains()
	for _, r := range a.Subdomains {
		if r.Label != "" {
			out[r.Service] = r.Label
		}
	}
	return out
}

// ToSpec maps the normalized answers onto the generator's Spec. base is
// the existing project's shared block — image pins stay repo-owned.
func (a *Answers) ToSpec(base config.Shared) Spec {
	a.Normalize()
	s := Spec{
		ProjectSlug: a.ProjectSlug,
		ProjectName: a.ProjectName,
		Realm:       a.Realm,
		Hosting:     a.Hosting,
		Domain:      a.Domain,
		AdminEmail:  a.AdminEmail,
		AcmeEmail:   a.AcmeEmail,
		Timezone:    a.Timezone,
		Groups:      a.Groups,
		Users:       a.UsersList(),
		Base:        base,

		ResticRepository: a.ResticRepository,
		LocalBackupMount: a.LocalBackupMount,
		RemoteHost:       a.RemoteHost,
		RemoteUser:       a.RemoteUser,
		RemotePort:       a.RemotePort,
		RemoteDir:        a.RemoteDir,
	}
	if !a.StandardHostnames {
		s.Subdomains = a.currentSubdomainMap()
	}
	if a.SMTPEnabled {
		s.SMTPHost = a.SMTPHost
		port, err := strconv.Atoi(a.SMTPPort)
		if err != nil || port < 1 || port > 65535 {
			// Normalize already sanitized; this is the belt for direct callers.
			port, _ = strconv.Atoi(DefaultSMTPPort)
		}
		s.SMTPPort = port
		s.SMTPUser = a.SMTPUser
	}
	return s
}

// Summary renders the review block shown before writing.
func (a *Answers) Summary() string {
	users := a.UsersList()
	base := a.Source + " (project.yaml)"
	if a.Source == "" {
		base = "built-in defaults (no existing project.yaml)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  project:    %s\n", a.projectSummary())
	fmt.Fprintf(&b, "  hosting:    %s -> environments dev + %s\n", a.Hosting, a.Hosting.EnvName())
	fmt.Fprintf(&b, "  based on:   %s\n", base)
	fmt.Fprintf(&b, "  domain:     %s (admin %s)\n", a.Domain, a.AdminEmail)
	fmt.Fprintf(&b, "  timezone:   %s\n", a.Timezone)
	fmt.Fprintf(&b, "  users:      %d (groups %v)\n", len(users), a.Groups)
	fmt.Fprintf(&b, "  smtp:       %s\n", a.smtpSummary())
	fmt.Fprintf(&b, "  backups:    %s\n", orDefault(a.ResticRepository, "disabled"))
	fmt.Fprintf(&b, "  remote:     %s@%s:%s %s", a.RemoteUser, a.RemoteHost, a.RemotePort, a.RemoteDir)
	return b.String()
}

// projectSummary renders the review line for "Your project": the slug (it
// names /opt/<slug> and the compose project) with the human name beside it
// when one was given.
func (a *Answers) projectSummary() string {
	if a.ProjectName == "" || a.ProjectName == a.ProjectSlug {
		return a.ProjectSlug
	}
	return a.ProjectSlug + " — " + a.ProjectName
}

// smtpSummary renders the review's relay line. A deferred relay never
// reads "none": the requirement does not disappear, the human postponed
// it — and the mail row stays open until it is configured AND verified.
func (a *Answers) smtpSummary() string {
	if !a.SMTPEnabled || a.SMTPHost == "" {
		return "deferred — required for password resets"
	}
	return a.SMTPHost
}

// subdomainRows orders the (possibly partial) hostname map by the
// canonical service catalog so prompts and form groups stay stable.
// Missing labels fall back to the service key (the derived default).
func subdomainRows(cur map[string]string) []SubdomainRow {
	rows := make([]SubdomainRow, 0, len(canonicalServices))
	for _, key := range canonicalServices {
		label := key
		if v, ok := cur[key]; ok && v != "" {
			label = v
		}
		rows = append(rows, SubdomainRow{Service: key, Label: label})
	}
	return rows
}

func userIsAdmin(u config.LLDAPUser) bool {
	for _, g := range u.Groups {
		if g == "admin" {
			return true
		}
	}
	return false
}

// defaultHostingChoice keeps re-runs honest: a file carrying exactly one
// hosting env was personalized (or generated by a previous init), so the
// menu defaults to that profile. A fresh checkout — the sample ships both —
// or a dev-only file keeps the historical homelab default.
func defaultHostingChoice(existing *config.Project) int {
	_, hasHome := existing.Environments[HostingHomelab.EnvName()]
	_, hasVps := existing.Environments[HostingVPS.EnvName()]
	if hasVps && !hasHome {
		return hostingChoiceIndex(HostingVPS)
	}
	return hostingChoiceIndex(HostingHomelab)
}

// normalizeSSHPort keeps a hand-edited remote_port (e.g. "ssh") from
// propagating into the generated inventory.
func normalizeSSHPort(p string) string {
	if p == "" {
		return ""
	}
	if _, err := strconv.Atoi(p); err != nil {
		return ""
	}
	return p
}

// smtpUsable guards every SMTP suggestion: a hand-edited file with a
// host but no (or junk) port must never pre-fill a spec that Validate()
// would reject ("smtp host set without port").
func smtpUsable(s config.SMTPConfig) bool {
	return s.Host != "" && s.Port >= 1 && s.Port <= 65535
}

// resticDisabled recognizes the "none" sentinel case-insensitively and with
// surrounding spaces: the wizard and hand-editors must agree on when backups
// are off, not just on one spelling of it.
func resticDisabled(repo string) bool {
	return strings.EqualFold(strings.TrimSpace(repo), "none")
}

// snapshotUsers copies users credential-free: hosting passwords are seeded
// via SOPS, never carried through the wizard.
func snapshotUsers(users []config.LLDAPUser) []config.LLDAPUser {
	out := make([]config.LLDAPUser, 0, len(users))
	for _, u := range users {
		u.Password, u.Avatar = "", ""
		out = append(out, u)
	}
	return out
}

// subdomainsAreDefault reports whether an existing hostname map already is
// the canonical catalog, so "standard hostnames?" can suggest accordingly.
func subdomainsAreDefault(cur map[string]string) bool {
	def := DefaultSubdomains()
	if len(cur) != len(def) {
		return false
	}
	for k, v := range def {
		if cur[k] != v {
			return false
		}
	}
	return true
}
