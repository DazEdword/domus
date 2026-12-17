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

// requireAnswered guards a required field against a dead terminal: huh
// closes a line read on EOF leaving the stored value untouched.
func requireAnswered(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("input closed while answering %q", field)
	}
	return nil
}

// projectFlow is one init wizard run: three form phases — hosting,
// project, review — with plain Go settling consequences at the boundaries.
// Reactivity is pull-based: hides and suggestions ride on huh's live funcs,
// derive-from-blank answers land in project.Answers.Resolve.
type projectFlow struct {
	w        *projectWizard
	a        *project.Answers
	existing *config.Project

	// count mirrors Answers.UserCount because huh binds text fields to
	// strings; the member-stage hides and resolve() read it back through
	// visibleCount, so nothing but Answers holds the settled number.
	count string

	// the review's confirmation, and the YAML that confirmation validated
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

// run walks the phases. A nil error means the review committed and
// flow.rendered holds the confirmed bytes; the caller owns the write.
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
		// Styled already rendered through the confirm's Validate; line
		// confirms cannot run validators, so this pass settles both modes.
		return f.render()
	}
	return nil
}

// reseed lets the chosen hosting model decide which environment seeds the
// answers. It runs the moment phase one closes: no later answer exists yet
// for it to stomp, and the phase can never be revisited mid-form.
func (f *projectFlow) reseed() {
	f.a.Source = f.a.DefaultSource()
	f.a.ApplySource(f.existing)
	f.count = fmt.Sprint(f.a.VisibleUserCount())
	if len(f.a.SeedUsers) == 0 {
		f.a.Users[0].Admin = true // the fresh roster's first member is the admin
	}
}

// start is phase one. The hosting choice is a phase, not a group: its
// answer reseeds everything the later prompts bind, so a form must not
// offer back-navigation into it.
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
			// dev is intentionally automatic: a complete local environment,
			// not a second deployment target to configure.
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
	countDesc := "The member screens follow this count; families beyond " +
		fmt.Sprint(project.MaxUsers) + " edit project.yaml by hand."
	steps := []forms.Step{
		{
			Title: "Family accounts",
			Fields: func() []huh.Field {
				// One field, both modes: the line runner re-prompts on
				// invalid input and keeps the pre-filled count on blank or
				// EOF; the styled field writes the mirror per keystroke, so
				// the member stages below appear and vanish as it changes.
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

	// One stage per member slot; a stage past the answered count never
	// renders. The count field writes f.count per keystroke, so in styled
	// mode the member stages appear and vanish as it is edited.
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

// validateCount guards the family-size answer; blanks pass through, since
// the line runner restores the pre-filled value after validation.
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

// visibleCount reads the family-size answer back from its string mirror,
// flooring junk and clamping to the slot pool the Answers model holds.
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

// resolve settles phase two before the review shows anything: EOF guards,
// the model's derive-from-blank Resolve, then checks on settled values.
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

// review is phase three and the write gate: the summary of the RESOLVED
// answers, then one confirmation whose validation is the real render —
// a failure keeps the user in the form instead of aborting the wizard.
// The admin-grant question lives here: it needs settled logins to name.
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

// render produces the exact bytes the command writes, so the confirmed
// review and the written file can never differ.
func (f *projectFlow) render() error {
	f.a.Normalize()
	data, err := f.a.ToSpec(f.existing.Shared).YAML()
	if err != nil {
		return err
	}
	f.rendered = data
	return nil
}
