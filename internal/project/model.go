package project

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/config"
)

// MaxUsers caps per-user prompts and roster slots.
const MaxUsers = 12

// canonicalServices is the fixed hostname catalog.
var canonicalServices = []string{"auth", "calendar", "contacts", "drive", "photos", "wiki", "accounting", "shopping", "passwords"}

// HostingOptions are selectable hosting models and labels.
var HostingOptions = []struct {
	Hosting Hosting
	Label   string
}{
	{HostingHomelab, "homelab: your own hardware in your local network"},
	{HostingVPS, "vps: remote cloud server"},
}

// ServiceChoice is one toggleable app answer.
type ServiceChoice struct {
	ID string
	On bool
}

// UserAnswer is one family member answer.
type UserAnswer struct {
	ID    string
	Name  string
	Email string
	Admin bool
}

// SubdomainRow is one service hostname answer.
type SubdomainRow struct {
	Service string // catalog key
	Label   string // hostname label
}

// Answers is the presentation-agnostic wizard state.
//
// TODO(engineering): split rule methods out if this struct keeps growing.
type Answers struct {
	Hosting Hosting
	Sources []string // existing environment names answers can base on
	Source  string   // chosen Sources entry

	ProjectSlug string
	ProjectName string
	Realm       string
	Domain      string
	AdminEmail  string
	AcmeEmail   string
	Timezone    string

	StandardHostnames bool
	Subdomains        []SubdomainRow // canonical order

	// ExternalServices preserves hand-maintained edge-hosted stacks per environment.
	ExternalServices map[string]map[string]config.ExternalService
	// PostgresUser preserves an existing environment's superuser override.
	PostgresUser string
	// ProvisionHostAlias and ProvisionGroupAlias preserve existing inventory aliases.
	ProvisionHostAlias  string
	ProvisionGroupAlias string
	// DevLLDAP preserves the dev environment's users and groups.
	DevLLDAP *config.LLDAPConfig
	// SeafileSMTP and DevSeafileSMTP preserve existing per-environment SMTP overrides.
	SeafileSMTP    *seafileSMTP
	DevSeafileSMTP *seafileSMTP

	// Services has one choice per selectable app in catalog order; On is addressable.
	Services []ServiceChoice

	SMTPEnabled bool
	SMTPHost    string
	SMTPPort    string // raw input
	SMTPUser    string

	UserCount  int
	KeepUsers  bool
	SeedUsers  []config.LLDAPUser // password-free snapshot
	Users      []UserAnswer       // exactly MaxUsers slots
	Groups     []string           // empty => Spec defaults
	GrantAdmin bool

	ResticRepository string
	LocalBackupMount string

	RemoteHost string
	RemoteUser string
	RemotePort string
	RemoteDir  string
}

// NewAnswers seeds the wizard state from an existing project.
func NewAnswers(existing *config.Project) *Answers {
	a := &Answers{
		Hosting:          HostingFromChoice(defaultHostingChoice(existing)),
		ProjectSlug:      existing.Shared.Branding.ProjectSlug,
		ProjectName:      existing.Shared.Branding.ProjectName,
		Realm:            existing.Shared.Branding.ProjectName,
		Timezone:         orDefault(existing.Shared.AppTimezone, config.DefaultTimezone),
		Subdomains:       subdomainRows(existing.Shared.Subdomains),
		Services:         seedChoices(existing.Shared.Services),
		ExternalServices: snapshotExternalServices(existing.Environments),
		DevLLDAP:         snapshotDevLLDAP(existing),
		DevSeafileSMTP:   snapshotDevSeafileSMTP(existing),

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

// snapshotExternalServices deep-copies external service maps.
func snapshotExternalServices(envs map[string]config.Deployment) map[string]map[string]config.ExternalService {
	var out map[string]map[string]config.ExternalService
	for name, env := range envs {
		if len(env.ExternalServices) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]map[string]config.ExternalService)
		}
		copied := make(map[string]config.ExternalService, len(env.ExternalServices))
		for svcName, svc := range env.ExternalServices {
			copied[svcName] = svc
		}
		out[name] = copied
	}
	return out
}

// snapshotDevLLDAP preserves the existing dev roster (including dev passwords)
// and groups, returning nil when there is no existing dev environment.
func snapshotDevLLDAP(existing *config.Project) *config.LLDAPConfig {
	env, ok := existing.Environments[EnvDev]
	if !ok {
		return nil
	}
	return cloneLLDAPConfig(&env.LLDAP)
}

// cloneLLDAPConfig deep-copies a roster and its groups.
func cloneLLDAPConfig(cfg *config.LLDAPConfig) *config.LLDAPConfig {
	if cfg == nil {
		return nil
	}
	out := &config.LLDAPConfig{
		Groups: append([]string(nil), cfg.Groups...),
		Users:  make([]config.LLDAPUser, len(cfg.Users)),
	}
	for i, u := range cfg.Users {
		u.Groups = append([]string(nil), u.Groups...)
		out.Users[i] = u
	}
	return out
}

// seafileSMTP is the per-environment Seafile SMTP override block.
type seafileSMTP struct {
	Override bool
	Host     string
	Port     int
	User     string
	Insecure bool
}

// snapshotSeafileSMTP copies an environment's Seafile SMTP override fields.
func snapshotSeafileSMTP(c config.ComposeConfig) *seafileSMTP {
	return &seafileSMTP{
		Override: c.SeafileSMTPOverride,
		Host:     c.SeafileSMTPHost,
		Port:     c.SeafileSMTPPort,
		User:     c.SeafileSMTPUser,
		Insecure: c.SeafileSMTPInsecure,
	}
}

// snapshotDevSeafileSMTP preserves the dev environment's Seafile SMTP fields.
func snapshotDevSeafileSMTP(existing *config.Project) *seafileSMTP {
	env, ok := existing.Environments[EnvDev]
	if !ok {
		return nil
	}
	return snapshotSeafileSMTP(env.Compose)
}

// apply copies the override fields onto a generated compose block.
func (o *seafileSMTP) apply(c *config.ComposeConfig) {
	if o == nil {
		return
	}
	c.SeafileSMTPOverride = o.Override
	c.SeafileSMTPHost = o.Host
	c.SeafileSMTPPort = o.Port
	c.SeafileSMTPUser = o.User
	c.SeafileSMTPInsecure = o.Insecure
}

// copySeafileSMTP clones an override snapshot.
func copySeafileSMTP(o *seafileSMTP) *seafileSMTP {
	if o == nil {
		return nil
	}
	copy := *o
	return &copy
}

// HostingFromChoice maps a menu index to a Hosting profile.
func HostingFromChoice(idx int) Hosting {
	if idx < 0 || idx >= len(HostingOptions) {
		return HostingHomelab
	}
	return HostingOptions[idx].Hosting
}

// hostingChoiceIndex maps a Hosting profile to its menu index.
func hostingChoiceIndex(h Hosting) int {
	for i, o := range HostingOptions {
		if o.Hosting == h {
			return i
		}
	}
	return 0
}

// DefaultSource picks the source environment for the hosting profile.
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

// ApplySource pre-fills environment-derived fields from the source env.
func (a *Answers) ApplySource(existing *config.Project) {
	env, ok := existing.Environments[a.Source]
	if !ok {
		return
	}
	// Realm is project branding, not environment-derived.
	a.Domain = env.Domain
	a.AdminEmail = env.AdminEmail
	a.AcmeEmail = env.ACMEEmail
	a.PostgresUser = env.Compose.PostgresUser
	a.ProvisionHostAlias = env.Provision.HostAlias
	a.ProvisionGroupAlias = env.Provision.GroupAlias
	a.SeafileSMTP = snapshotSeafileSMTP(env.Compose)

	// A usable relay pre-answers configuring SMTP.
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

// DefaultAdminEmail defaults to admin@<domain>.
func (a *Answers) DefaultAdminEmail() string {
	return orDefault(a.AdminEmail, "admin@"+a.Domain)
}

// DefaultAcmeEmail defaults to the admin mailbox.
func (a *Answers) DefaultAcmeEmail() string { return orDefault(a.AcmeEmail, a.DefaultAdminEmail()) }

// DefaultSMTPUser defaults to hello@<domain>.
func (a *Answers) DefaultSMTPUser() string {
	return orDefault(a.SMTPUser, "hello@"+a.Domain)
}

// DefaultRemoteUser defaults to root.
func (a *Answers) DefaultRemoteUser() string { return orDefault(a.RemoteUser, "root") }

// DefaultRemoteDir defaults to /opt/<slug>.
func (a *Answers) DefaultRemoteDir() string {
	return orDefault(a.RemoteDir, remoteDirPrefix+a.ProjectSlug)
}

// DefaultRealm defaults to the project name.
func (a *Answers) DefaultRealm() string { return orDefault(a.Realm, a.ProjectName) }

// MailEnv returns the environment owning the collected relay settings.
func (a *Answers) MailEnv() string {
	if a.Source != "" {
		return a.Source
	}
	return a.Hosting.EnvName()
}

// ShowSMTPFields reports whether relay detail prompts are shown.
func (a *Answers) ShowSMTPFields() bool { return a.SMTPEnabled }

// ShowLocalBackup reports whether local backups apply (homelab only).
func (a *Answers) ShowLocalBackup() bool { return a.Hosting == HostingHomelab }

// ShowKeepUsers reports whether a source roster can be preserved.
func (a *Answers) ShowKeepUsers() bool { return len(a.SeedUsers) > 0 }

// VisibleUserCount clamps the family size to available slots.
func (a *Answers) VisibleUserCount() int {
	if a.UserCount < 1 {
		return 1
	}
	return min(a.UserCount, MaxUsers)
}

// DefaultSlug returns the stored or derived slug.
func (a *Answers) DefaultSlug() string { return orDefault(a.ProjectSlug, SlugFrom(a.ProjectName)) }

// SuggestedID returns the login or its slugged display name.
func (u *UserAnswer) SuggestedID() string { return orDefault(u.ID, SlugFrom(u.Name)) }

// SuggestedUserEmail returns the default email for roster slot i.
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

// Resolve fills blank derived answers and normalizes without overwriting input.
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

// Normalize resolves derived answers into a stable, idempotent shape.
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
	a.Services = completeChoices(a.Services)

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

	subdomains := a.currentSubdomainMap()
	a.Subdomains = syncSubdomainRows(a.Subdomains, subdomains)
	a.StandardHostnames = subdomainsAreDefault(subdomains)
}

// HasAdmin reports whether the roster includes an admin.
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

// NeedsAdminGrant reports whether the review must offer an admin grant.
func (a *Answers) NeedsAdminGrant() bool {
	return !a.GrantAdmin && len(a.UsersList()) > 0 && !a.HasAdmin()
}

// AdminGrantPrompt renders the review question for granting admin.
func (a *Answers) AdminGrantPrompt() string {
	if users := a.UsersList(); len(users) > 0 {
		return fmt.Sprintf("No administrator selected — grant admin to %q?", users[0].ID)
	}
	return "No administrator selected — grant admin to the first user?"
}

// UsersList materializes the roster without passwords.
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

// currentSubdomainMap returns hostname labels with canonical fallbacks.
func (a *Answers) currentSubdomainMap() map[string]string {
	out := DefaultSubdomains()
	for _, r := range a.Subdomains {
		if r.Label != "" {
			out[r.Service] = r.Label
		}
	}
	return out
}

// ToSpec maps normalized answers onto Spec, preserving base shared settings.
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

		ResticRepository:    a.ResticRepository,
		LocalBackupMount:    a.LocalBackupMount,
		RemoteHost:          a.RemoteHost,
		RemoteUser:          a.RemoteUser,
		RemotePort:          a.RemotePort,
		RemoteDir:           a.RemoteDir,
		PostgresUser:        a.PostgresUser,
		ProvisionHostAlias:  a.ProvisionHostAlias,
		ProvisionGroupAlias: a.ProvisionGroupAlias,
		DevLLDAP:            cloneLLDAPConfig(a.DevLLDAP),
		SeafileSMTP:         copySeafileSMTP(a.SeafileSMTP),
		DevSeafileSMTP:      copySeafileSMTP(a.DevSeafileSMTP),
	}
	if !a.StandardHostnames {
		s.Subdomains = a.currentSubdomainMap()
	}
	s.Services = a.servicesForSpec()
	s.ExternalServices = a.ExternalServices
	if a.SMTPEnabled {
		s.SMTPHost = a.SMTPHost
		port, err := strconv.Atoi(a.SMTPPort)
		if err != nil || port < 1 || port > 65535 {
			port, _ = strconv.Atoi(DefaultSMTPPort)
		}
		s.SMTPPort = port
		s.SMTPUser = a.SMTPUser
	}
	return s
}

// ServiceOn reports whether an app is enabled; non-selectable ids read as on.
func (a *Answers) ServiceOn(id string) bool {
	for _, c := range a.Services {
		if c.ID == id {
			return c.On
		}
	}
	return true
}

// SetService flips one selectable app; unknown ids are ignored.
func (a *Answers) SetService(id string, on bool) {
	for i := range a.Services {
		if a.Services[i].ID == id {
			a.Services[i].On = on
			return
		}
	}
}

// Selection projects app choices onto the selection map.
func (a *Answers) Selection() map[string]bool { return toSelection(a.Services) }

// servicesForSpec returns explicitly disabled app ids only.
func (a *Answers) servicesForSpec() map[string]bool {
	a.Normalize()
	var off map[string]bool
	for _, c := range a.Services {
		if !c.On {
			if off == nil {
				off = make(map[string]bool)
			}
			off[c.ID] = false
		}
	}
	return off
}

// servicesSummary renders enabled/disabled apps for the review line.
func (a *Answers) servicesSummary() string {
	var off []string
	for _, e := range Catalog {
		if e.Selectable() && !a.ServiceOn(e.ID) {
			off = append(off, e.ID)
		}
	}
	if len(off) == 0 {
		return "all enabled"
	}
	return "off: " + strings.Join(off, ", ")
}

// Summary renders the review block.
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
	fmt.Fprintf(&b, "  services:   %s\n", a.servicesSummary())
	fmt.Fprintf(&b, "  memory:     %s\n", a.memorySummary())
	fmt.Fprintf(&b, "  smtp:       %s\n", a.smtpSummary())
	fmt.Fprintf(&b, "  backups:    %s\n", orDefault(a.ResticRepository, "disabled"))
	fmt.Fprintf(&b, "  remote:     %s@%s:%s %s", a.RemoteUser, a.RemoteHost, a.RemotePort, a.RemoteDir)
	return b.String()
}

// projectSummary renders slug and optional project name.
func (a *Answers) projectSummary() string {
	if a.ProjectName == "" || a.ProjectName == a.ProjectSlug {
		return a.ProjectSlug
	}
	return a.ProjectSlug + " — " + a.ProjectName
}

// smtpSummary renders the relay line.
func (a *Answers) smtpSummary() string {
	if !a.SMTPEnabled || a.SMTPHost == "" {
		return "deferred — required for password resets"
	}
	return a.SMTPHost
}

// syncSubdomainRows keeps canonical rows in place so bound field pointers stay valid.
func syncSubdomainRows(rows []SubdomainRow, cur map[string]string) []SubdomainRow {
	if len(rows) != len(canonicalServices) {
		return subdomainRows(cur)
	}
	for i, key := range canonicalServices {
		if rows[i].Service != key {
			return subdomainRows(cur)
		}
	}
	for i := range rows {
		key := rows[i].Service
		label := key
		if v, ok := cur[key]; ok && v != "" {
			label = v
		}
		rows[i].Label = label
	}
	return rows
}

// subdomainRows orders hostname labels by the canonical catalog.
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

// defaultHostingChoice picks the profile matching an existing hosting env.
func defaultHostingChoice(existing *config.Project) int {
	_, hasHome := existing.Environments[HostingHomelab.EnvName()]
	_, hasVps := existing.Environments[HostingVPS.EnvName()]
	if hasVps && !hasHome {
		return hostingChoiceIndex(HostingVPS)
	}
	return hostingChoiceIndex(HostingHomelab)
}

// normalizeSSHPort keeps non-numeric remote ports out of inventory.
func normalizeSSHPort(p string) string {
	if p == "" {
		return ""
	}
	if _, err := strconv.Atoi(p); err != nil {
		return ""
	}
	return p
}

// smtpUsable reports whether a relay config can pre-fill SMTP prompts.
func smtpUsable(s config.SMTPConfig) bool {
	return s.Host != "" && s.Port >= 1 && s.Port <= 65535
}

// resticDisabled recognizes the case-insensitive "none" sentinel.
func resticDisabled(repo string) bool {
	return strings.EqualFold(strings.TrimSpace(repo), "none")
}

// snapshotUsers copies users without credentials, keeping profile metadata.
func snapshotUsers(users []config.LLDAPUser) []config.LLDAPUser {
	out := make([]config.LLDAPUser, 0, len(users))
	for _, u := range users {
		u.Password = ""
		out = append(out, u)
	}
	return out
}

// subdomainsAreDefault reports whether labels match the canonical catalog.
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
