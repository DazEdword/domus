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

// requireAnswered is the shared stage guard for a required field: a
// dead terminal (EOF, Ctrl+C) closes a huh group leaving the stored value
// untouched, so every RequiredInput screen verifies an answer actually
// arrived rather than proceeding on a blank it never got.
func requireAnswered(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("input closed while answering %q", field)
	}
	return nil
}

// projectFlow is one init wizard run: the answers model, the existing
// project.yaml seeding it, and the mirrors the prompts bind. It turns the
// wizard into an ordered list of stages (forms.Step) that styled runs
// navigate back and forth through and accessible runs walk forward, the
// derivations riding along identically either way.
type projectFlow struct {
	w        *projectWizard
	a        *project.Answers
	existing *config.Project

	// Values Answers stores as types huh cannot bind directly: the hosting
	// choice and the family size arrive as strings.
	hosting string
	count   string

	// Review outputs: the confirmation and the YAML the confirmation
	// validated — writing what was never rendered is not a thing.
	write    bool
	rendered []byte

	// Derivation bookkeeping. Generated fields follow their source until
	// the user types over them, exactly as the section boundaries did in
	// the linear flow: a name regenerates an untouched slug, the admin
	// mailbox carries to a fresh first member, a display name builds a
	// login id.
	seeded     bool
	prevName   string
	firstUser  bool
	u0EmailSet bool
	userPrev   [project.MaxUsers]string
}

// newProjectFlow primes the derivations the linear flow always ran at its
// first boundaries — the untouched hosting choice still applies its source
// environment, an empty slug/realm generates from the seeded name — so a
// prompt never shows a state the model has not reached.
func newProjectFlow(w *projectWizard, a *project.Answers, existing *config.Project) *projectFlow {
	if len(a.Users) < project.MaxUsers {
		a.Users = make([]project.UserAnswer, project.MaxUsers)
	}
	f := &projectFlow{
		w: w, a: a, existing: existing,
		hosting:  string(a.Hosting),
		count:    strconv.Itoa(a.VisibleUserCount()),
		write:    true,
		prevName: a.ProjectName,
	}
	f.syncName()
	f.applyHosting()
	for i, u := range a.Users {
		f.userPrev[i] = u.Name
	}
	f.seedFirstUser()
	return f
}

// steps is the whole wizard in presentation order.
func (f *projectFlow) steps() []forms.Step {
	steps := []forms.Step{f.yourProject(), f.start(), f.identity()}
	steps = append(steps, f.hostnames()...)
	steps = append(steps, f.mail()...)
	steps = append(steps, f.family()...)
	steps = append(steps, f.backups()...)
	steps = append(steps, f.remote(), f.review())
	return steps
}

// syncName regenerates the derived fields a project rename owns: the slug
// and the realm follow while they are still what generation produced.
func (f *projectFlow) syncName() {
	f.a.GenerateSlug(f.prevName)
	f.a.GenerateRealm(f.prevName)
	f.prevName = f.a.ProjectName
}

// applyHosting is the source-of-truth sync: the chosen hosting model
// decides which environment seeds the answers. Re-selecting the same
// model does nothing — peeking at the menu must not stomp later edits.
func (f *projectFlow) applyHosting() {
	a := f.a
	if f.seeded && a.Hosting == project.Hosting(f.hosting) {
		return
	}
	a.Hosting = project.Hosting(f.hosting)
	a.Source = a.DefaultSource()
	a.ApplySource(f.existing)
	f.count = strconv.Itoa(a.VisibleUserCount())
	f.seeded = true
	f.seedFirstUser()
}

// seedFirstUser keeps the fresh roster's first member the admin holding
// the admin mailbox: the prefill the linear flow applied when the family
// section was reached, now applied whenever its inputs move. Later
// overrides stick: a typed login id or mailbox ends the follow.
func (f *projectFlow) seedFirstUser() {
	u := &f.a.Users[0]
	if !f.firstUser && u.ID == "" {
		u.Admin = true
		u.Email = f.a.AdminEmail
		f.firstUser = true
		return
	}
	if u.ID == "" && !f.u0EmailSet {
		u.Email = f.a.AdminEmail
	}
}

func (f *projectFlow) yourProject() forms.Step {
	w, a := f.w, f.a
	return forms.Step{
		Title: "Your project",
		Fields: func() []huh.Field {
			return []huh.Field{
				w.SyncInput(w.RequiredInput("Project name", &a.ProjectName), &a.ProjectName, f.syncName),
				w.slugInput("Project Slug", &a.ProjectSlug).
					Description("Names /opt/<slug>, the compose project, and every volume. Generated from the project name, feel free to modify."),
			}
		},
		Save: func() error { return requireAnswered("Project name", a.ProjectName) },
	}
}

func (f *projectFlow) start() forms.Step {
	return forms.Step{
		Title: "project.Hosting and existing configuration",
		Fields: func() []huh.Field {
			hostOptions := make([]huh.Option[string], 0, len(project.HostingOptions))
			for _, option := range project.HostingOptions {
				hostOptions = append(hostOptions, huh.NewOption(option.Label, string(option.Hosting)).Selected(option.Hosting == f.a.Hosting))
			}
			// dev is intentionally automatic: it is a complete local
			// environment, not a second deployment target the user has to
			// configure. So it rides along as a note under the hosting
			// choice instead of a screen of its own — the note is
			// informational, the select is the only interaction.
			return []huh.Field{
				forms.SyncSelect(
					f.w.Session,
					huh.NewSelect[string]().
						Title("Where will this family cloud live?").
						Description("The choice decides DNS, TLS, and backups — the comparison is here:\n→ "+app.DocsHosting).
						Value(&f.hosting).
						Options(hostOptions...),
					&f.hosting, f.applyHosting),
			}
		},
	}
}

func (f *projectFlow) identity() forms.Step {
	w, a := f.w, f.a
	domainDesc := "A top-level domain (example.com) or a subdomain (cloud.example.com).\nYou will need access to its DNS: " + app.DocsDomain

	return forms.Step{
		Title: "Identity and network",
		Fields: func() []huh.Field {
			hint := domainDesc
			if a.Hosting == project.HostingHomelab {
				hint += "\nHomelab certificates answer the deSEC DNS-01 challenge: " + app.DocsDesec
			}
			return []huh.Field{
				w.SyncInput(
					w.guardedInput("Primary domain", &a.Domain, project.ValidateDomain).Description(hint),
					&a.Domain, f.prefillAdminEmail),
				w.Input("Auth realm", &a.Realm).
					Description("The name shown on login pages."),
				w.SyncInput(
					w.guardedInput("Admin email", &a.AdminEmail, project.ValidateEmail).
						Description("Family admin — owner of certificate notices, backups and support mail."),
					&a.AdminEmail, f.prefillAcmeEmail),
				w.guardedInput("TLS registration email", &a.AcmeEmail, project.ValidateEmail).
					Description("Where the certificate authority sends expiry notices."),
				w.guardedInput("Local timezone", &a.Timezone, project.ValidateTimezone).
					Description("Where the family lives (e.g. Europe/Madrid)."),
			}
		},
		Save: func() error {
			if err := requireAnswered("Primary domain", a.Domain); err != nil {
				return err
			}
			a.Normalize()
			if err := project.ValidateDomain(a.Domain); err != nil {
				return err
			}
			return project.ValidateTimezone(a.Timezone)
		},
	}
}

// prefillAdminEmail is the domain answer's downstream: admin@<domain> is
// the suggested family admin until a real answer exists (anywhere — the
// source environment may already have carried one). The fresh first
// member rides along: its mailbox follows the admin until it is typed
// over.
func (f *projectFlow) prefillAdminEmail() {
	if f.a.AdminEmail == "" {
		f.a.AdminEmail = "admin@" + strings.ToLower(strings.TrimSpace(f.a.Domain))
	}
	f.seedFirstUser()
}

// prefillAcmeEmail is the admin answer's downstream: the TLS registration
// suggestion is the admin mailbox until someone says otherwise.
func (f *projectFlow) prefillAcmeEmail() {
	if f.a.AcmeEmail == "" {
		f.a.AcmeEmail = f.a.AdminEmail
	}
	f.seedFirstUser()
}

func (f *projectFlow) hostnames() []forms.Step {
	w, a := f.w, f.a
	return []forms.Step{
		{
			Title: "Service hostnames",
			Fields: func() []huh.Field {
				return []huh.Field{
					huh.NewConfirm().Title("Use the standard service hostnames?").Value(&a.StandardHostnames),
				}
			},
		},
		{
			Title: "Custom service hostnames",
			Skip:  func() bool { return a.StandardHostnames },
			Fields: func() []huh.Field {
				fields := make([]huh.Field, 0, len(a.Subdomains))
				for i := range a.Subdomains {
					row := &a.Subdomains[i]
					fields = append(fields, w.Input("Hostname for "+row.Service, &row.Label))
				}
				return fields
			},
		},
	}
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
			Skip:  func() bool { return a.SMTPEnabled },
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
			Skip:  func() bool { return !a.ShowSMTPFields() },
			Fields: func() []huh.Field {
				if a.SMTPPort == "" {
					a.SMTPPort = project.DefaultSMTPPort
				}
				a.SMTPHost = strings.ToLower(strings.TrimSpace(a.SMTPHost))
				smtpNote := func() string {
					return "This wizard prepares the app manifest only (project.yaml) which does not store secrets.\n" +
						"Instead, the password is collected via 'domus onboard' (and 'domus secrets edit -e " + a.MailEnv() + "')"
				}
				return []huh.Field{
					w.guardedInput("SMTP host", &a.SMTPHost, project.ValidateHost).
						Description("Your email server's hostname (e.g. smtp.fastmail.com) or IP.\nProvider endpoints and app-password quirks:\n→ " + app.DocsSMTP),
					w.guardedInput("SMTP port", &a.SMTPPort, project.ValidatePort).
						Description("587 (STARTTLS) or 465 (implicit TLS) at most providers."),
					w.Input("SMTP user / from address", &a.SMTPUser).
						Placeholder(a.DefaultSMTPUser()).
						PlaceholderFunc(a.DefaultSMTPUser, a),
					forms.LiveNote("Keep the app password at hand, you'll need it later!", smtpNote(), smtpNote, a),
				}
			},
			Save: func() error {
				if err := requireAnswered("SMTP host", a.SMTPHost); err != nil {
					return err
				}
				return project.ValidateHost(a.SMTPHost)
			},
		},
	}
}

func (f *projectFlow) family() []forms.Step {
	w, a := f.w, f.a
	steps := []forms.Step{
		{
			Title: "Family accounts",
			Fields: func() []huh.Field {
				return []huh.Field{
					w.SyncInput(w.Input("How many family members will use domus?", &f.count), &f.count,
						func() { a.SetUserCountFromInput(f.count) }),
				}
			},
		},
		{
			Title: "Existing family accounts",
			Skip:  func() bool { return !a.ShowKeepUsers() },
			Fields: func() []huh.Field {
				prompt := fmt.Sprintf("Keep the existing user list (%d users)?", len(a.SeedUsers))
				return []huh.Field{
					huh.NewConfirm().Title(prompt).
						TitleFunc(func() string {
							return fmt.Sprintf("Keep the existing user list (%d users)?", len(a.SeedUsers))
						}, a).
						Value(&a.KeepUsers),
				}
			},
		},
	}

	// One stage per member, capped at the slot pool the Answers model
	// pre-allocates. Families beyond MaxUsers edit project.yaml by hand —
	// the same limit the generator enforces. A stage past the answered
	// size simply does not exist: never rendered, never tabbed into.
	for i := 0; i < project.MaxUsers; i++ {
		i := i
		u := &a.Users[i]
		steps = append(steps, forms.Step{
			Title: fmt.Sprintf("Family member %d", i+1),
			Skip: func() bool {
				return (a.KeepUsers && a.ShowKeepUsers()) || i >= a.VisibleUserCount()
			},
			Fields: func() []huh.Field {
				return []huh.Field{
					w.SyncInput(
						w.Input("Display name", &u.Name).
							Description("What the family sees, e.g. Jane Doe, John, Dad."),
						&u.Name, f.syncUserID(i)),
					w.RequiredInput("Login id", &u.ID).
						Description("The username they log in with."),
					w.SyncInput(w.Input("Email", &u.Email), &u.Email, f.syncUserEmail(i)),
					huh.NewConfirm().Title("Administrator?").Value(&u.Admin),
				}
			},
			Save: func() error { return requireAnswered("Login id", u.ID) },
		})
	}

	steps = append(steps, forms.Step{
		Title: "Administrator",
		Skip:  func() bool { return !a.NeedsAdminGrant() },
		Fields: func() []huh.Field {
			return []huh.Field{
				huh.NewConfirm().Title(a.AdminGrantPrompt()).
					TitleFunc(a.AdminGrantPrompt, a).
					Value(&a.GrantAdmin),
			}
		},
	})
	return steps
}

// syncUserID keeps a member's login following their display name until it
// is hand-typed — the same rule the linear flow applied between the name
// and details screens.
func (f *projectFlow) syncUserID(i int) func() {
	return func() {
		u := &f.a.Users[i]
		u.GenerateID(f.userPrev[i])
		f.userPrev[i] = u.Name
	}
}

// syncUserEmail records that member 0 typed its own mailbox: the admin
// prefill stops following.
func (f *projectFlow) syncUserEmail(i int) func() {
	return func() {
		if i == 0 {
			f.u0EmailSet = f.a.Users[0].Email != "" && f.a.Users[0].Email != f.a.AdminEmail
		}
	}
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
			Skip:  func() bool { return !a.ShowLocalBackup() },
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
				w.Input("SSH user", &a.RemoteUser),
				w.Input("SSH port", &a.RemotePort),
				w.Input("Deployment directory", &a.RemoteDir),
			}
		},
		Save: func() error {
			return requireAnswered("Server address (IP or hostname for SSH)", a.RemoteHost)
		},
	}
}

// review is the write gate: the live summary, then one confirmation whose
// validation is the real render — confirming can only approve what the
// writer can produce, and a failure keeps the user in the form (back is
// one keystroke away) instead of aborting the wizard.
func (f *projectFlow) review() forms.Step {
	return forms.Step{
		Title: "Ready to write",
		Fields: func() []huh.Field {
			return []huh.Field{
				forms.LiveNote("Review project configuration", f.a.Summary(), f.a.Summary, f.a),
				huh.NewConfirm().Title("Write project.yaml?").
					Affirmative("Write").Negative("Cancel").
					Value(&f.write).
					Validate(func(v bool) error {
						if !v {
							return nil // declining writes nothing, renderable or not
						}
						return f.render()
					}),
			}
		},
		Save: f.render,
	}
}

// render normalizes the answers and produces the exact bytes the command
// writes, so the confirmed review and the written file can never differ.
func (f *projectFlow) render() error {
	f.a.Normalize()
	data, err := f.a.ToSpec(f.existing.Shared).YAML()
	if err != nil {
		return err
	}
	f.rendered = data
	return nil
}
