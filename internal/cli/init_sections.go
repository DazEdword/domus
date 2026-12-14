package cli

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/app"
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
func (w *projectWizard) collectAnswers(a *project.Answers, existing *config.Project) error {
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

func (w *projectWizard) start(a *project.Answers, existing *config.Project) error {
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
		huh.NewSelect[string]().
			Title("Where will this family cloud live?").
			Description("The choice decides DNS, TLS, and backups — the comparison is here:\n→ "+app.DocsHosting).
			Options(hostOptions...).Value(&hosting),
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
func (w *projectWizard) yourProject(a *project.Answers) error {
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

func (w *projectWizard) identity(a *project.Answers) error {
	domainDesc := "A top-level domain (example.com) or a subdomain (cloud.example.com).\nYou will need access to its DNS: " + app.DocsDomain
	if a.Hosting == project.HostingHomelab {
		domainDesc += "\nHomelab certificates answer the deSEC DNS-01 challenge: " + app.DocsDesec
	}
	if err := w.Group("Identity and network",
		w.guardedInput("Primary domain", &a.Domain, project.ValidateDomain).
			Description(domainDesc),
		w.Input("Auth realm", &a.Realm).
			Description("The name shown on login pages."),
	); err != nil {
		return err
	}
	if err := requireAnswered("Primary domain", a.Domain); err != nil {
		return err
	}

	if a.AdminEmail == "" {
		a.AdminEmail = "admin@" + a.Domain
	}
	if err := w.Group("Identity and network",
		w.guardedInput("Admin email", &a.AdminEmail, project.ValidateEmail).
			Description("Family admin — owner of certificate notices, backups and support mail."),
	); err != nil {
		return err
	}
	// The admin answer becomes the TLS email suggestion
	if a.AcmeEmail == "" {
		a.AcmeEmail = a.AdminEmail
	}

	if err := w.Group("Identity and network",
		w.guardedInput("TLS registration email", &a.AcmeEmail, project.ValidateEmail).
			Description("Where the certificate authority sends expiry notices."),
		w.guardedInput("Local timezone", &a.Timezone, project.ValidateTimezone).
			Description("Where the family lives (e.g. Europe/Madrid)."),
	); err != nil {
		return err
	}

	a.Normalize()

	if err := project.ValidateDomain(a.Domain); err != nil {
		return err
	}
	return project.ValidateTimezone(a.Timezone)
}

func (w *projectWizard) hostnames(a *project.Answers) error {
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

// mail is the wizard's mail config setup
func (w *projectWizard) mail(a *project.Answers) error {
	if err := w.Group("Outbound mail",
		huh.NewConfirm().
			Title("Configure the outbound SMTP relay now?").
			Description("Required. Password resets, invites and alerts all send through this relay.\n"+
				"Deferring leaves those flows broken until a relay is configured and verified.\n"+
				"See the guide:\n→ "+app.DocsSMTP).
			Affirmative("Configure now").Negative("Defer").
			Value(&a.SMTPEnabled),
	); err != nil {
		return err
	}
	if !a.ShowSMTPFields() {
		return w.Group("Outbound mail deferred",
			huh.NewNote().
				Title("Password resets and alerts will not work until a relay is set up").
				Description("'domus onboard' and 'domus status' keep a mail row open for every environment\n"+
					"until the relay is configured and its handshake verified. While it stays missing,\n"+
					"the manual break-glass route still resets a password by hand:\n→ "+app.DocsPasswordBreakGlass),
		)
	}
	if a.SMTPPort == "" {
		a.SMTPPort = project.DefaultSMTPPort
	}

	a.SMTPHost = strings.ToLower(strings.TrimSpace(a.SMTPHost))
	if err := w.Group("SMTP settings",
		w.guardedInput("SMTP host", &a.SMTPHost, project.ValidateHost).
			Description("Your email server's hostname (e.g. smtp.fastmail.com) or IP.\nProvider endpoints and app-password quirks:\n→ "+app.DocsSMTP),
		w.guardedInput("SMTP port", &a.SMTPPort, project.ValidatePort).
			Description("587 (STARTTLS) or 465 (implicit TLS) at most providers."),
		w.Input("SMTP user / from address", &a.SMTPUser).Placeholder(a.DefaultSMTPUser()),
	); err != nil {
		return err
	}
	if err := requireAnswered("SMTP host", a.SMTPHost); err != nil {
		return err
	}
	if err := project.ValidateHost(a.SMTPHost); err != nil {
		return err
	}
	return w.Group("SMTP settings",
		huh.NewNote().
			Title("The relay password is a vault secret, not a wizard answer").
			Description("Fill SMTP_PASSWORD when 'domus onboard' opens the secrets editor — it never\n"+
				"touches project.yaml. The walk's mail row then handshakes the relay (it never\n"+
				"sends an email) to prove the whole configuration actually works."),
	)
}

func (w *projectWizard) family(a *project.Answers) error {
	count := strconv.Itoa(a.VisibleUserCount())
	if err := w.Group("Family accounts",
		w.Input("How many family members will use domus?", &count),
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
		// first user prefilled with admin details
		if user.ID == "" && i == 0 {
			user.Admin = true
			user.Email = a.AdminEmail
		}

		prevName := user.Name
		if err := w.Group(fmt.Sprintf("Family member %d", i+1),
			w.Input("Display name", &user.Name).
				Description("What the family sees, e.g. Jane Doe, John, Dad."),
		); err != nil {
			return err
		}
		user.GenerateID(prevName)
		if err := w.Group(fmt.Sprintf("Family member %d", i+1),
			w.RequiredInput("Login id", &user.ID).
				Description("The username they log in with."),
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

func (w *projectWizard) backups(a *project.Answers) error {
	// dev is generated automatically and never reaches this form. The chosen
	// homelab/prod environment is the only environment whose backup settings
	// can be edited here.
	if err := w.Group("Backups",
		w.Input("Restic repository (empty disables backups)", &a.ResticRepository).
			Description("A Backblaze B2 bucket keeps the family safe off-site:\n→ "+app.DocsB2),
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

func (w *projectWizard) remote(a *project.Answers) error {
	if err := w.Group("Remote server",
		w.RequiredInput("Server address (IP or hostname for SSH)", &a.RemoteHost).
			Description("The machine domus deploys onto. Keys and the ssh_config block:\n→ "+app.DocsSSH),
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
