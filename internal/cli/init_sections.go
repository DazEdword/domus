package cli

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// requireAnswered rejects fields a dead terminal left blank.
func requireAnswered(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("input closed while answering %q", field)
	}
	return nil
}

// projectFlow carries one init wizard run across its form phases.
type projectFlow struct {
	w        *projectWizard
	a        *project.Answers
	existing *config.Project

	// count mirrors Answers.UserCount across huh's string fields.
	count string

	advanced bool
	write    bool
	rendered []byte
}

func newProjectFlow(w *projectWizard, a *project.Answers, existing *config.Project) *projectFlow {
	if len(a.Users) < project.MaxUsers {
		a.Users = make([]project.UserAnswer, project.MaxUsers)
	}
	return &projectFlow{
		w: w, a: a, existing: existing, write: true,
		count: fmt.Sprint(a.VisibleUserCount()),
	}
}

// run walks the phases; on success rendered holds the confirmed project bytes.
func (f *projectFlow) run() error {
	if err := f.w.Wizard(f.start()...); err != nil {
		return err
	}
	f.reseed()
	if err := f.w.Wizard(f.head()...); err != nil {
		return err
	}
	if err := f.serviceConfig(); err != nil {
		return err
	}
	if err := f.w.Wizard(f.tail()...); err != nil {
		return err
	}
	if err := f.resolve(); err != nil {
		return err
	}
	if err := f.w.Wizard(f.review()...); err != nil {
		return err
	}
	if f.write {
		// Line confirms cannot run validators; render now.
		return f.render()
	}
	return nil
}

// reseed applies the hosting choice to every later prompt.
func (f *projectFlow) reseed() {
	f.a.Source = f.a.DefaultSource()
	f.a.ApplySource(f.existing)
	f.count = fmt.Sprint(f.a.VisibleUserCount())
	if len(f.a.SeedUsers) == 0 {
		f.a.Users[0].Admin = true
	}
}

// start is phase one: hosting reseeds everything after it.
func (f *projectFlow) start() []forms.Step {
	w, a := f.w, f.a
	desc := "The choice decides DNS, TLS, and backups — the comparison is here:\n→ " + app.DocsHosting
	options := make([]huh.Option[project.Hosting], 0, len(project.HostingOptions))
	for _, option := range project.HostingOptions {
		options = append(options, huh.NewOption(
			w.PlainChoice(option.Label, option.Hosting == a.Hosting), option.Hosting).
			Selected(option.Hosting == a.Hosting))
	}
	title := w.PlainHint("Where will this family cloud live?", string(a.Hosting))
	return []forms.Step{{
		Title: "Hosting",
		Fields: func() []huh.Field {
			// dev rides along automatically.
			return []huh.Field{
				huh.NewSelect[project.Hosting]().
					Title(w.PlainDescribe(title, desc)).
					Description(desc).
					Value(&a.Hosting).
					Options(options...),
			}
		},
	}}
}

// head collects project identity before the services picker.
func (f *projectFlow) head() []forms.Step {
	return []forms.Step{f.yourProject(), f.identity()}
}

// tail collects settings after service configuration.
func (f *projectFlow) tail() []forms.Step {
	steps := f.mail()
	steps = append(steps, f.family()...)
	steps = append(steps, f.backups()...)
	steps = append(steps, f.remote())
	return steps
}

// serviceConfig gates the merged services and hostnames configuration.
func (f *projectFlow) serviceConfig() error {
	if err := f.w.Wizard(f.serviceConfigGate()...); err != nil {
		return err
	}
	if !f.advanced {
		return nil
	}
	if f.w.Accessible() {
		return f.w.Wizard(f.servicesSteps()...)
	}
	return runServicesPage(f.w.Context(), f.a, f.w.FieldTheme())
}

func (f *projectFlow) serviceConfigGate() []forms.Step {
	w := f.w
	desc := "Choose to enable or disable apps, or customise hostnames.\n"
	title := "Run advanced app configuration?"
	if w.Accessible() {
		title = "Service configuration\n" + title
	}
	return []forms.Step{{
		Title: "Service configuration",
		Fields: func() []huh.Field {
			return []huh.Field{
				huh.NewConfirm().
					Title(w.PlainDescribe(title, desc)).
					Description(desc).
					Affirmative("Yes").Negative("No").
					Value(&f.advanced),
			}
		},
	}}
}

func (f *projectFlow) yourProject() forms.Step {
	w, a := f.w, f.a
	return forms.Step{
		Title: "Your project",
		Fields: func() []huh.Field {
			return []huh.Field{
				w.RequiredInput("Project name", &a.ProjectName),
				w.suggestionInput("Project slug", &a.ProjectSlug, a.DefaultSlug, a, project.ValidateSlug).
					Description("Names /opt/<slug>, the compose project, and every volume. Blank keeps the suggestion the project name generates."),
			}
		},
	}
}

func (f *projectFlow) identity() forms.Step {
	w, a := f.w, f.a
	hint := "A top-level domain (example.com) or a subdomain (cloud.example.com).\nYou will need access to its DNS: " + app.DocsDomain
	if a.Hosting == project.HostingHomelab {
		hint += "\nHomelab certificates answer the deSEC DNS-01 challenge: " + app.DocsDesec
	}

	return forms.Step{
		Title: "Identity and network",
		Fields: func() []huh.Field {
			return []huh.Field{
				w.guardedInput("Primary domain", &a.Domain, project.ValidateDomain).Description(hint),
				w.suggestionInput("Auth realm", &a.Realm, a.DefaultRealm, a, nil).
					Description("The name shown on login pages. Blank keeps the project name."),
				w.suggestionInput("Admin email", &a.AdminEmail, a.DefaultAdminEmail, a, project.ValidateEmail).
					Description("Family admin — owner of certificate notices, backups and support mail.\nBlank suggests admin@<domain>."),
				w.suggestionInput("TLS registration email", &a.AcmeEmail, a.DefaultAcmeEmail, a, project.ValidateEmail).
					Description("Where the certificate authority sends expiry notices. Blank keeps the admin answer."),
				w.guardedInput("Local timezone", &a.Timezone, project.ValidateTimezone).
					Description("Where the family lives (e.g. Europe/Madrid)."),
			}
		},
	}
}

// servicesSteps is the accessible fallback for advanced service configuration.
func (f *projectFlow) servicesSteps() []forms.Step {
	w, a := f.w, f.a
	estimate := func() string {
		est := a.RAM()
		return est.String() + " (" + est.TierName() + " tier)"
	}
	steps := []forms.Step{{
		Title: "Service configuration",
		Fields: func() []huh.Field {
			return []huh.Field{
				huh.NewNote().
					Title("Service configuration").
					Description(servicesNote),
			}
		},
	}}
	for i := range a.Services {
		choice := &a.Services[i]
		e, ok := project.EntryByID(choice.ID)
		if !ok {
			continue
		}
		entry := e
		steps = append(steps, forms.Step{
			Title: "Service configuration",
			Fields: func() []huh.Field {
				title := w.PlainHint("Enable "+entry.Name+"?", yn(choice.On))
				return []huh.Field{
					huh.NewConfirm().
						Title(w.PlainDescribe(title, entry.Description)).
						Description(entry.Description).
						Affirmative("Yes").Negative("No").
						Value(&choice.On),
				}
			},
		})
		if len(entry.Subdomains) == 0 {
			continue
		}
		keys := append([]string(nil), entry.Subdomains...)
		steps = append(steps, forms.Step{
			Title: "Service configuration",
			Hide:  func() bool { return a.SubdomainPromptHidden(keys[0]) },
			Fields: func() []huh.Field {
				fields := make([]huh.Field, 0, len(keys))
				for _, key := range keys {
					row := subdomainRow(a, key)
					if row == nil {
						continue
					}
					fields = append(fields, w.Input("Hostname for "+key, &row.Label))
				}
				return fields
			},
		})
	}
	steps = append(steps, forms.Step{
		Title: "Service configuration",
		Fields: func() []huh.Field {
			fields := make([]huh.Field, 0, 2)
			if row := subdomainRow(a, "auth"); row != nil {
				fields = append(fields, w.Input("Hostname for auth", &row.Label))
			}
			fields = append(fields, forms.LiveNote("Estimated memory at these caps", estimate(), estimate, a))
			return fields
		},
	})
	return steps
}

func yn(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func (f *projectFlow) mail() []forms.Step {
	w, a := f.w, f.a
	return []forms.Step{
		{
			Title: "Outbound mail",
			Fields: func() []huh.Field {
				return []huh.Field{
					huh.NewConfirm().
						Title("Configure the outbound SMTP relay now?").
						Description("Required. Password resets, invites and alerts all send through this relay.\n" +
							"Deferring leaves those flows broken until a relay is configured and verified.\n" +
							"See the guide:\n→ " + app.DocsSMTP).
						Affirmative("Configure now").Negative("Defer").
						Value(&a.SMTPEnabled),
				}
			},
		},
		{
			Title: "Outbound mail deferred",
			Hide:  func() bool { return a.SMTPEnabled },
			Fields: func() []huh.Field {
				return []huh.Field{
					huh.NewNote().
						Title("Password resets and alerts will not work until a relay is set up").
						Description("'domus onboard' and 'domus status' keep a mail row open for every environment\n" +
							"until the relay is configured and its handshake verified. While it stays missing,\n" +
							"the manual break-glass route still resets a password by hand:\n→ " + app.DocsPasswordBreakGlass),
				}
			},
		},
		{
			Title: "SMTP settings",
			Hide:  func() bool { return !a.ShowSMTPFields() },
			Fields: func() []huh.Field {
				smtpNote := func() string {
					return "This wizard prepares the app manifest only (project.yaml) which does not store secrets.\n" +
						"Instead, the password is collected via 'domus onboard' (and 'domus secrets edit -e " + a.MailEnv() + "')"
				}
				return []huh.Field{
					w.guardedInput("SMTP host", &a.SMTPHost, project.ValidateHost).
						Description("Your email server's hostname (e.g. smtp.fastmail.com) or IP.\nProvider endpoints and app-password quirks:\n→ " + app.DocsSMTP),
					w.guardedInput("SMTP port", &a.SMTPPort, project.ValidatePort).
						Description("587 (STARTTLS) or 465 (implicit TLS) at most providers."),
					w.suggestionInput("SMTP user / from address", &a.SMTPUser, a.DefaultSMTPUser, a, nil),
					forms.LiveNote("Keep the app password at hand, you'll need it later!", smtpNote(), smtpNote, a),
				}
			},
		},
	}
}

func (f *projectFlow) family() []forms.Step {
	w, a := f.w, f.a
	countDesc := "The member screens follow this count; families beyond " +
		fmt.Sprint(project.MaxUsers) + " edit project.yaml by hand."
	steps := []forms.Step{
		{
			Title: "Family accounts",
			Fields: func() []huh.Field {
				// One field drives both modes; f.count stays in sync per keystroke.
				title := w.PlainDescribe(w.PlainHint("How many family members will use domus?", f.count), countDesc)
				return []huh.Field{
					huh.NewInput().Title(title).Value(&f.count).
						Description(countDesc).
						Validate(f.validateCount),
				}
			},
		},
		{
			Title: "Existing family accounts",
			Hide:  func() bool { return !a.ShowKeepUsers() },
			Fields: func() []huh.Field {
				seedCount := func() string {
					noun := "users"
					if len(a.SeedUsers) == 1 {
						noun = "user"
					}
					return fmt.Sprintf("Keep the existing user list (%d %s)?", len(a.SeedUsers), noun)
				}
				return []huh.Field{
					huh.NewConfirm().Title(seedCount()).TitleFunc(seedCount, a).Value(&a.KeepUsers),
				}
			},
		},
	}

	// One stage per member slot, shown up to the count mirror.
	for i := 0; i < project.MaxUsers; i++ {
		u := &a.Users[i]
		steps = append(steps, forms.Step{
			Title: fmt.Sprintf("Family member %d", i+1),
			Hide: func() bool {
				return (a.KeepUsers && a.ShowKeepUsers()) || i >= f.visibleCount()
			},
			Fields: func() []huh.Field {
				return []huh.Field{
					w.Input("Display name", &u.Name).
						Description("What the family sees, e.g. Jane Doe, John, Dad."),
					w.suggestionInput("Login id", &u.ID, u.SuggestedID, u, nil).
						Description("The username they log in with. Blank keeps the suggestion built from the display name."),
					w.suggestionInput("Email", &u.Email, func() string { return a.SuggestedUserEmail(i) }, a, project.ValidateEmail),
					huh.NewConfirm().Title("Administrator?").Value(&u.Admin),
				}
			},
		})
	}
	return steps
}

// validateCount accepts blanks for the line runner to restore.
func (f *projectFlow) validateCount(v string) error {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 || n > project.MaxUsers {
		return fmt.Errorf("type a number between 1 and %d", project.MaxUsers)
	}
	return nil
}

// visibleCount floors and clamps the count mirror.
func (f *projectFlow) visibleCount() int {
	n, err := strconv.Atoi(strings.TrimSpace(f.count))
	if err != nil || n < 1 {
		return 1
	}
	return min(n, project.MaxUsers)
}

func (f *projectFlow) backups() []forms.Step {
	w, a := f.w, f.a
	return []forms.Step{
		{
			Title: "Backups",
			Fields: func() []huh.Field {
				return []huh.Field{
					w.Input("Restic repository (empty disables backups)", &a.ResticRepository).
						Description("A Backblaze B2 bucket keeps the family safe off-site:\n→ " + app.DocsB2),
				}
			},
		},
		{
			Title: "Local backup",
			Hide:  func() bool { return !a.ShowLocalBackup() },
			Fields: func() []huh.Field {
				return []huh.Field{
					w.Input("Local backup mount point", &a.LocalBackupMount),
				}
			},
		},
	}
}

func (f *projectFlow) remote() forms.Step {
	w, a := f.w, f.a
	return forms.Step{
		Title: "Remote server",
		Fields: func() []huh.Field {
			return []huh.Field{
				w.RequiredInput("Server address (IP or hostname for SSH)", &a.RemoteHost).
					Description("The machine domus deploys onto. Keys and the ssh_config block:\n→ " + app.DocsSSH),
				w.suggestionInput("SSH user", &a.RemoteUser, a.DefaultRemoteUser, a, nil),
				w.Input("SSH port", &a.RemotePort),
				w.suggestionInput("Deployment directory", &a.RemoteDir, a.DefaultRemoteDir, a, nil),
			}
		},
	}
}

// resolve settles and validates answers before review.
func (f *projectFlow) resolve() error {
	a := f.a
	if err := requireAnswered("Project name", a.ProjectName); err != nil {
		return err
	}
	if err := requireAnswered("Primary domain", a.Domain); err != nil {
		return err
	}
	a.UserCount = f.visibleCount()
	a.Resolve()

	if err := project.ValidateDomain(a.Domain); err != nil {
		return err
	}
	if err := project.ValidateTimezone(a.Timezone); err != nil {
		return err
	}
	if a.SMTPEnabled {
		if err := requireAnswered("SMTP host", a.SMTPHost); err != nil {
			return err
		}
		if err := project.ValidateHost(a.SMTPHost); err != nil {
			return err
		}
	}
	if err := requireAnswered("Server address (IP or hostname for SSH)", a.RemoteHost); err != nil {
		return err
	}
	if !a.KeepUsers || !a.ShowKeepUsers() {
		for i := 0; i < min(a.VisibleUserCount(), len(a.Users)); i++ {
			if err := requireAnswered(fmt.Sprintf("Family member %d login id", i+1), a.Users[i].ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// review shows the summary, admin-grant check, and write confirmation.
func (f *projectFlow) review() []forms.Step {
	a := f.a
	return []forms.Step{
		{
			Title: "Administrator",
			Hide:  func() bool { return !a.NeedsAdminGrant() },
			Fields: func() []huh.Field {
				return []huh.Field{
					huh.NewConfirm().Title(a.AdminGrantPrompt()).
						TitleFunc(a.AdminGrantPrompt, a).
						Value(&a.GrantAdmin),
				}
			},
		},
		{
			Title: "Ready to write",
			Fields: func() []huh.Field {
				return []huh.Field{
					forms.LiveNote("Review project configuration", a.Summary(), a.Summary, a),
					huh.NewConfirm().Title("Write project.yaml?").
						Affirmative("Write").Negative("Cancel").
						Value(&f.write).
						Validate(func(v bool) error {
							if !v {
								return nil
							}
							return f.render()
						}),
				}
			},
		},
	}
}

// render produces the exact bytes the confirmation writes.
func (f *projectFlow) render() error {
	f.a.Normalize()
	data, err := f.a.ToSpec(f.existing.Shared).YAML()
	if err != nil {
		return err
	}
	f.rendered = data
	return nil
}
