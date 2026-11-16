package cli

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/project"
)

// requireAnswered is the shared post-group check for a required field: a
// dead terminal (EOF, Ctrl+C) closes a huh group leaving the stored value
// untouched, so every RequiredInput screen verifies an answer actually
// arrived rather than proceeding on a blank it never got.
func requireAnswered(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("input closed while answering %q", field)
	}
	return nil
}

// collectAnswers walks the wizard sections in order. Each section is a
// small form boundary, so defaults and validation stay testable on the
// project.Answers model and the user can cancel between any two sections.
func (w *projectInterview) collectAnswers(a *project.Answers, existing *config.Project) error { // "Your project" opens the wizard: the slug names the /opt/<slug>
	// deploy folder, the compose project, and every volume, so every
	// later answer can show a default derived from it.
	if err := w.yourProject(a); err != nil {
		return err
	}
	if err := w.start(a, existing); err != nil {
		return err
	}
	if err := w.identity(a); err != nil {
		return err
	}
	if err := w.hostnames(a); err != nil {
		return err
	}
	if err := w.mail(a); err != nil {
		return err
	}
	if err := w.family(a); err != nil {
		return err
	}
	if err := w.backups(a); err != nil {
		return err
	}
	return w.remote(a)
}

func (w *projectInterview) start(a *project.Answers, existing *config.Project) error {
	hosting := string(a.Hosting)
	hostOptions := make([]huh.Option[string], 0, len(project.HostingOptions))
	for _, option := range project.HostingOptions {
		hostOptions = append(hostOptions, huh.NewOption(option.Label, string(option.Hosting)).Selected(option.Hosting == a.Hosting))
	}
	// dev is intentionally automatic: it is a complete local environment,
	// not a second deployment target the user has to configure. So it rides
	// along as a note under the hosting choice instead of a screen of its
	// own — the note is informational, the select is the only interaction.
	if err := w.Group("project.Hosting and existing configuration",
		huh.NewSelect[string]().Title("Where will this family cloud live?").Options(hostOptions...).Value(&hosting),
		huh.NewNote().Title("dev will be configured automatically with local TLS, Mailpit, and test users."),
	); err != nil {
		return err
	}
	a.Hosting = project.Hosting(hosting)
	// The selected hosting model is the source of truth for existing values:
	// prod seeds prod and homelab seeds homelab. This removes a redundant
	// second choice and makes re-running init deterministic.
	a.Source = a.DefaultSource()
	a.ApplySource(existing)
	return nil
}

// yourProject is the wizard's opening screen. The human-facing project
// name is asked first; the machine slug (compose project name, /opt/<slug>
// folder, volume prefix) is then generated from it and shown prefilled in
// its own prompt — Enter accepts the generated value, typing replaces it.
// Both screens validate: the name must not be empty, and whatever slug
// leaves this section — derived or hand-typed — must satisfy the tight
// slug contract.
func (w *projectInterview) yourProject(a *project.Answers) error {
	prevName := a.ProjectName
	if err := w.Group("Your project",
		w.RequiredInput("Project name", &a.ProjectName),
	); err != nil {
		return err
	}
	if err := requireAnswered("Project name", a.ProjectName); err != nil {
		return err
	}
	a.GenerateSlug(prevName)
	a.GenerateRealm(prevName)
	return w.Group("Your project",
		w.slugInput("Project Slug", &a.ProjectSlug).
			Description("Names /opt/<slug>, the compose project, and every volume. Generated from the project name, feel free to modify."),
	)
}

func (w *projectInterview) identity(a *project.Answers) error {
	if err := w.Group("Identity and network",
		w.RequiredInput("Primary domain", &a.Domain),
		w.Input("Auth realm", &a.Realm).
			Description("The name shown on login pages — every environment uses it."),
		w.Input("Admin email", &a.AdminEmail).Placeholder(a.DefaultAdminEmail()),
		w.Input("TLS registration email", &a.AcmeEmail).Placeholder(a.DefaultAcmeEmail()),
		w.Input("Local timezone", &a.Timezone),
	); err != nil {
		return err
	}
	if err := requireAnswered("Primary domain", a.Domain); err != nil {
		return err
	}
	a.Normalize()
	return nil
}

func (w *projectInterview) hostnames(a *project.Answers) error {
	if err := w.Group("Service hostnames",
		huh.NewConfirm().Title("Use the standard service hostnames?").Value(&a.StandardHostnames),
	); err != nil {
		return err
	}
	if a.StandardHostnames {
		return nil
	}
	fields := make([]huh.Field, 0, len(a.Subdomains))
	for i := range a.Subdomains {
		row := &a.Subdomains[i]
		fields = append(fields, w.Input("Hostname for "+row.Service, &row.Label))
	}
	return w.Group("Custom service hostnames", fields...)
}

func (w *projectInterview) mail(a *project.Answers) error {
	if err := w.Group("Outbound mail",
		huh.NewConfirm().Title("Configure outbound SMTP?").Value(&a.SMTPEnabled),
	); err != nil {
		return err
	}
	if !a.ShowSMTPFields() {
		return nil
	}
	if a.SMTPPort == "" {
		a.SMTPPort = project.DefaultSMTPPort
	}
	if err := w.Group("SMTP settings",
		w.RequiredInput("SMTP host", &a.SMTPHost),
		w.Input("SMTP port", &a.SMTPPort),
		w.Input("SMTP user / from address", &a.SMTPUser).Placeholder(a.DefaultSMTPUser()),
	); err != nil {
		return err
	}
	if err := requireAnswered("SMTP host", a.SMTPHost); err != nil {
		return err
	}
	return nil
}

func (w *projectInterview) family(a *project.Answers) error {
	count := strconv.Itoa(a.VisibleUserCount())
	if err := w.Group("Family accounts",
		w.Input("How many family members will use this?", &count),
	); err != nil {
		return err
	}
	a.SetUserCountFromInput(count)
	if a.ShowKeepUsers() {
		if err := w.Group("Existing family accounts",
			huh.NewConfirm().Title(fmt.Sprintf("Keep the existing user list (%d users)?", len(a.SeedUsers))).Value(&a.KeepUsers),
		); err != nil {
			return err
		}
	}
	if a.KeepUsers {
		return nil
	}
	for i := 0; i < a.VisibleUserCount(); i++ {
		user := &a.Users[i]
		if err := w.Group(fmt.Sprintf("Family member %d", i+1),
			w.RequiredInput("Login id", &user.ID),
			w.Input("Display name", &user.Name),
			w.Input("Email", &user.Email),
			huh.NewConfirm().Title("Administrator?").Value(&user.Admin),
		); err != nil {
			return err
		}
		if err := requireAnswered("Login id", user.ID); err != nil {
			return err
		}
	}
	if a.NeedsAdminGrant() {
		return w.Group("Administrator",
			huh.NewConfirm().Title(a.AdminGrantPrompt()).Value(&a.GrantAdmin),
		)
	}
	return nil
}

func (w *projectInterview) backups(a *project.Answers) error {
	// dev is generated automatically and never reaches this form. The chosen
	// homelab/prod environment is the only environment whose backup settings
	// can be edited here.
	if err := w.Group("Backups",
		w.Input("Restic repository (empty disables backups)", &a.ResticRepository),
	); err != nil {
		return err
	}
	if !a.ShowLocalBackup() {
		return nil
	}
	return w.Group("Local backup",
		w.Input("Local backup mount point", &a.LocalBackupMount),
	)
}

func (w *projectInterview) remote(a *project.Answers) error {
	if err := w.Group("Remote server",
		w.RequiredInput("Server address (IP or hostname for SSH)", &a.RemoteHost),
		w.Input("SSH user", &a.RemoteUser),
		w.Input("SSH port", &a.RemotePort),
		w.Input("Deployment directory", &a.RemoteDir),
	); err != nil {
		return err
	}
	if err := requireAnswered("Server address (IP or hostname for SSH)", a.RemoteHost); err != nil {
		return err
	}
	return nil
}
