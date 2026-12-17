package cli

import (
	"fmt"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// requireAnswered is the inter-phase guard for a required field: a dead
// terminal (EOF, Ctrl+C) closes a huh group leaving the stored value
// untouched, so every required field verifies an answer actually arrived
// rather than proceeding on a blank it never got.
func requireAnswered(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("input closed while answering %q", field)
	}
	return nil
}

// projectFlow is one init wizard run: the answers model, the existing
// project.yaml seeding it, and the three form phases the run walks —
// hosting, project, review — with plain Go settling consequences at the
// boundaries between them.
//
// Reactivity is pull-based throughout: sections appear and vanish through
// huh's hide funcs, suggestions and prompts refresh through huh's live
// funcs bound to the answers, and every derive-from-blank answer lands in
// project.Answers.Resolve at the phase boundary. Nothing hooks field
// writes, so styled and accessible runs derive identically.
type projectFlow struct {
	w        *projectWizard
	a        *project.Answers
	existing *config.Project

	// Review outputs: the confirmation and the YAML the confirmation
	// validated — writing what was never rendered is not a thing.
	write    bool
	rendered []byte
}

func newProjectFlow(w *projectWizard, a *project.Answers, existing *config.Project) *projectFlow {
	if len(a.Users) < project.MaxUsers {
		a.Users = make([]project.UserAnswer, project.MaxUsers)
	}
	return &projectFlow{w: w, a: a, existing: existing, write: true}
}

// run walks the phases. A nil error means the review committed to the
// answers as resolved; the caller owns the write.
func (f *projectFlow) run() error {
	if err := f.w.Wizard(f.start()...); err != nil {
		return err
	}
	f.reseed()
	if err := f.w.Wizard(f.project()...); err != nil {
		return err
	}
	if err := f.resolve(); err != nil {
		return err
	}
	if err := f.w.Wizard(f.review()...); err != nil {
		return err
	}
	if f.write {
		// Styled mode already rendered through the confirmation's
		// validation; this is the same idempotent pass, and the only one
		// accessible mode gets (line confirms cannot run validators).
		return f.render()
	}
	return nil
}

// reseed is the hosting choice's consequence: the chosen model decides
// which environment seeds the answers. Running it as plain Go the moment
// the first phase closes is what makes it safe — no later answer exists
// yet for it to stomp, and the phase can never be revisited mid-form.
func (f *projectFlow) reseed() {
	f.a.Source = f.a.DefaultSource()
	f.a.ApplySource(f.existing)
	if len(f.a.SeedUsers) == 0 {
		// The fresh roster's first member is the admin holding the admin
		// mailbox; a seeded roster keeps the file's groups.
		f.a.Users[0].Admin = true
	}
}

// start is phase one. The hosting choice is a phase rather than a group
// inside the project form because its answer reseeds everything the later
// prompts bind: back-navigation into it could only either stomp those
// answers or pretend the reseed never mattered.
func (f *projectFlow) start() []forms.Step {
	a := f.a
	options := make([]huh.Option[project.Hosting], 0, len(project.HostingOptions))
	for _, option := range project.HostingOptions {
		options = append(options, huh.NewOption(option.Label, option.Hosting).
			Selected(option.Hosting == a.Hosting))
	}
	return []forms.Step{{
		Title: "Hosting",
		Fields: func() []huh.Field {
			// dev is intentionally automatic: it is a complete local
			// environment, not a second deployment target the user has to
			// configure, so the hosting choice is the only interaction.
			return []huh.Field{
				huh.NewSelect[project.Hosting]().
					Title("Where will this family cloud live?").
					Description("The choice decides DNS, TLS, and backups — the comparison is here:\n→ " + app.DocsHosting).
					Value(&a.Hosting).
					Options(options...),
			}
		},
	}}
}

// project is phase two: everything else, in the order the decisions
// depend on each other.
func (f *projectFlow) project() []forms.Step {
	steps := []forms.Step{f.yourProject(), f.identity()}
	steps = append(steps, f.hostnames()...)
	steps = append(steps, f.mail()...)
	steps = append(steps, f.family()...)
	steps = append(steps, f.backups()...)
	steps = append(steps, f.remote())
	return steps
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
			Hide:  func() bool { return a.StandardHostnames },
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
	countOptions := make([]huh.Option[int], 0, project.MaxUsers)
	for n := 1; n <= project.MaxUsers; n++ {
		countOptions = append(countOptions, huh.NewOption(fmt.Sprintf("%d", n), n))
	}
	steps := []forms.Step{
		{
			Title: "Family accounts",
			Fields: func() []huh.Field {
				return []huh.Field{
					huh.NewSelect[int]().
						Title("How many family members will use domus?").
						Description("The member screens follow this count; families beyond " +
							fmt.Sprint(project.MaxUsers) + " edit project.yaml by hand.").
						Value(&a.UserCount).
						Options(countOptions...),
				}
			},
		},
		{
			Title: "Existing family accounts",
			Hide:  func() bool { return !a.ShowKeepUsers() },
			Fields: func() []huh.Field {
				seedCount := func() string {
					return fmt.Sprintf("Keep the existing user list (%d users)?", len(a.SeedUsers))
				}
				return []huh.Field{
					huh.NewConfirm().Title(seedCount()).TitleFunc(seedCount, a).Value(&a.KeepUsers),
				}
			},
		},
	}

	// One stage per member slot. The count select writes a.UserCount
	// through its native accessor, so in styled mode the member stages
	// appear and vanish as the cursor moves, and a stage past the answered
	// size simply does not exist: never rendered, never tabbed into.
	for i := 0; i < project.MaxUsers; i++ {
		u := &a.Users[i]
		steps = append(steps, forms.Step{
			Title: fmt.Sprintf("Family member %d", i+1),
			Hide: func() bool {
				return (a.KeepUsers && a.ShowKeepUsers()) || i >= a.VisibleUserCount()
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

// resolve settles phase two before the review shows anything: EOF guards
// for the fields that had to be answered, then project.Answers.Resolve —
// derive-from-blank plus normalization. Checks run on settled values, so
// the review can only ever be shown what the writer can produce.
func (f *projectFlow) resolve() error {
	a := f.a
	if err := requireAnswered("Project name", a.ProjectName); err != nil {
		return err
	}
	if err := requireAnswered("Primary domain", a.Domain); err != nil {
		return err
	}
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
	keeping := a.KeepUsers && a.ShowKeepUsers()
	if !keeping {
		for i := 0; i < min(a.VisibleUserCount(), len(a.Users)); i++ {
			if err := requireAnswered(fmt.Sprintf("Family member %d login id", i+1), a.Users[i].ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// review is phase three and the write gate: the summary of the RESOLVED
// answers, then one confirmation whose validation is the real render —
// confirming can only approve what the writer can produce, and a failure
// keeps the user in the form (back is one keystroke away) instead of
// aborting the wizard. The admin-grant question lives here too: it can
// only be judged once the logins it names are settled.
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
								return nil // declining writes nothing, renderable or not
							}
							return f.render()
						}),
				}
			},
		},
	}
}

// render normalizes the answers and produces the exact bytes the command
// writes, so the confirmed review and the written file can never differ.
// run calls it once the review commits; it is idempotent, so the styled
// confirmation's validating pass and this one cannot disagree.
func (f *projectFlow) render() error {
	f.a.Normalize()
	data, err := f.a.ToSpec(f.existing.Shared).YAML()
	if err != nil {
		return err
	}
	f.rendered = data
	return nil
}
