package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/app"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/ui/views"
	"github.com/spf13/cobra"
)

func newOnboardCommand(root *RootCommand) *cobra.Command {
	var stageFlag, fromFlag string
	var yes, skipDeploy bool

	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "Run the project's onboarding that leads toward a working stack.",
		Long: `The guided path from empty directory to running stack. Onboard shows
the operational checklist, then offers to run every pending stage, such as the wizard for
project.yaml when it is missing, env generate, deploy setup, secret audit, the mandatory
outbound-mail relay check, provisioning the
host (the Ansible playbook that prepares a remote machine), deploy up, and the automated
first-startup bootstrap steps. A dev deployment in the control node is offered optionally before you actually deploy (prod or
homelab). When the checklist runs out of machine work, the journey closes with a sign-off:
the guide to hand over to the instance admin.
Progress is derived programmatically from files and
probes on every pass idempotently.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Like init, onboard may run before project.yaml exists.
			paths, err := root.initPaths()
			if err != nil {
				return err
			}
			sess := root.session(paths)

			// Validate before the interactivity gate: a typo is a hard
			// error in both modes.
			res := app.NewResolver(sess, false)
			_, _ = res.LoadProject() // reads project.yaml only
			if err := app.ValidateEnvSelection(sess, res); err != nil {
				return err
			}
			opts, err := walkSelection(stageFlag, fromFlag, yes, root)
			if err != nil {
				return err
			}

			if !root.wizardAvailable(root.wizardOptions()) {
				root.render.Warn("onboard needs an interactive terminal — showing the checklist instead.")
				rep := app.NewResolver(sess, true).Check(cmd.Context())
				if root.envExplicit() {
					rep = rep.ForEnv(root.envName())
				}
				root.render.Blank()
				views.RenderChecklist(root.render, rep)
				root.render.Blank()
				root.render.Note("Each open row lists the command that completes it; domus onboard walks them when you have a TTY.")
				root.render.Note("The journey and its preparation guides: " + app.DocsBase)
				return nil
			}

			// The session carries the command context: Ctrl+C ends the
			// walk softly, receipt included.
			runner := stageRunner{root: root, sess: sess, paths: paths}
			walkUI := terminalWalk{render: root.render, forms: forms.New(cmd.Context(), root.wizardOptions())}

			// The journey opens with its own map and a preparation list.
			// Targeted runs (--stage/--from) already know why they are
			// here and skip the door.
			if opts.Only == "" && opts.From == "" {
				views.RenderWelcome(root.render, onboardWelcome())
				if !yes {
					run, err := walkUI.Ask(app.Offer{
						Title:   "Begin the guided setup?",
						Purpose: "You can stop and resume at any time.",
						Affirm:  "Continue",
					})
					if err != nil {
						return nil // Ctrl+C at the door: nothing has run
					}
					if !run {
						root.render.Note("Standing by — 'domus onboard' walks these stages whenever you're ready.")
						return nil
					}
				}
			}

			return app.Walk(cmd.Context(), walkUI, res, runner.actions(skipDeploy), opts)
		},
	}

	cmd.Flags().StringVar(&stageFlag, "stage", "", "run exactly one stage and exit (one of: "+strings.Join(stageIDs(), "|")+")")
	cmd.Flags().StringVar(&fromFlag, "from", "", "start the walk at this stage, leaving earlier ones alone")
	cmd.Flags().BoolVar(&yes, "yes", false, "accept every stage offer (risk gates and editors stay interactive)")
	cmd.Flags().BoolVar(&skipDeploy, "skip-deploy", false, "stop before the deployment stage")
	return cmd
}

// stageIDs lists the walk's vocabulary from the stage table itself.
func stageIDs() []string {
	out := make([]string, 0, len(onboard.Order()))
	for _, id := range onboard.Order() {
		out = append(out, string(id))
	}
	return out
}

// onboardWelcome is the journey's opening panel: what the walk is — the
// site's framing, a walk not a waypoint — and the human-side preparation
// no command can do for anyone. Content as typed data; views draw it.
func onboardWelcome() views.Welcome {
	return views.Welcome{
		Title: "Welcome to Domus",
		Intro: []string{
			"This onboarding command takes you from an empty folder to a running domus cloud instance.",
			"Progress is derived on every pass — from files and live probes, never recorded — so stopping anywhere is safe, and resuming is just running this again.",
			"",
			"Learn more about the full journey: " + app.DocsJourney,
		},
		Rows: []views.WelcomeRow{
			{Item: "Choose a hosting model", Note: "homelab (own machine in your local network) or VPS (remote server)", Guide: app.DocsHosting},
			{Item: "Prepare your domain and ensure DNS access", Note: "you will point the domain at the host's address", Guide: app.DocsDomain},
			{Item: "Gain SSH access to the target machine", Note: "a fresh host must answer root SSH on port 22 — connect manually once to accept its host key", Guide: app.DocsSSH},
			{Item: "Configure outbound mail relay", Note: "required — password resets, invites and alerts depend on it", Guide: app.DocsSMTP},
			{Item: "Create a backup bucket (recommended)", Note: "Backblaze B2: bucket name, key id, and application key", Guide: app.DocsB2},
		},
	}
}

// walkSelection translates the flags into the walk's vocabulary; unknown
// stage names fail at the door, listing the truth.
func walkSelection(stageFlag, fromFlag string, yes bool, root *RootCommand) (app.WalkOptions, error) {
	opts := app.WalkOptions{Yes: yes}
	if root.envExplicit() {
		opts.Envs = []string{root.envName()}
	}
	if stageFlag != "" {
		if !onboard.Valid(stageFlag) {
			return opts, fmt.Errorf("unknown stage %q — stages are: %v", stageFlag, onboard.Order())
		}
		opts.Only = onboard.ID(stageFlag)
	}
	if fromFlag != "" {
		if !onboard.Valid(fromFlag) {
			return opts, fmt.Errorf("unknown stage %q — stages are: %v", fromFlag, onboard.Order())
		}
		opts.From = onboard.ID(fromFlag)
	}
	return opts, nil
}

// stageRunner executes each stage through the same app workflows (and
// gates) the verbs use: a conductor, never a bypass.
type stageRunner struct {
	root  *RootCommand
	sess  *app.Session
	paths project.Paths
}

func (a stageRunner) actions(skipDeploy bool) app.StageActions {
	r := app.StageActions{
		onboard.Project:      a.Wizard,
		onboard.Generation:   a.Generate,
		onboard.ControlTools: a.ControlTools,
		onboard.Keys:         a.Scaffold,
		onboard.Secrets:      a.EditSecrets,
		onboard.Mail:         a.MailVerify,
		onboard.Bootstrap:    a.Bootstrap,
	}
	if !skipDeploy {
		// --skip-deploy stops at this machine's edge: the rows that touch
		// a remote host are left out together, and both stay open in the
		// checklist for a later walk.
		r[onboard.Provision] = a.Provision
		r[onboard.Deployment] = a.Deploy
	}
	return r
}

func (a stageRunner) Wizard(ctx context.Context, _ string) error {
	_, err := runInitWizard(ctx, a.root, a.paths)
	if errors.Is(err, forms.ErrAborted) {
		return app.ErrDeclined
	}
	return err
}

func (a stageRunner) Generate(_ context.Context, _ string) error {
	return app.GenerateTree(a.sess)
}

// ControlTools runs the same performer as the verb — mise installs stay
// behind the confirmation the service itself asks for.
func (a stageRunner) ControlTools(ctx context.Context, _ string) error {
	return app.ControlInstall(ctx, a.sess, false)
}

func (a stageRunner) Scaffold(ctx context.Context, envName string) error {
	// Runs on the walk's resolved session, never a re-discovery from cwd.
	_, err := app.EnvSetup(ctx, a.sess, envName)
	return err
}

func (a stageRunner) EditSecrets(ctx context.Context, envName string) error {
	// The plaintext gate runs for every editor launch.
	completed, err := app.SecretsEdit(ctx, a.sess, envName, false)
	if err != nil {
		return err
	}
	if !completed {
		return app.ErrDeclined
	}
	return nil
}

// MailVerify runs the same handshake the mail row derives from; it never
// sends mail and never records a verdict — the checklist re-derives on
// the walk's next pass.
func (a stageRunner) MailVerify(ctx context.Context, envName string) error {
	return app.MailVerify(ctx, a.sess, envName)
}

// Provision runs the same performer as the verb: the plan, the
// root-SSH warning, and the confirmation all live inside
// app.ProvisionRun. The walk only offers this row for a machine that is
// not provisioned, so no flag is forced: the performer's identity ladder
// detects bootstrap mode and the plan panel states what will run.
func (a stageRunner) Provision(ctx context.Context, envName string) error {
	profile := onboard.ProvisionProfile(envName)
	if profile == "" {
		return nil // no playbook for this environment: nothing to run
	}
	return app.ProvisionRun(ctx, a.sess, profile, app.ProvisionOptions{Bootstrap: false})
}

func (a stageRunner) Deploy(ctx context.Context, envName string) error {
	// Same performer and gate as `deploy up`: even under --yes, a
	// protected environment confirms explicitly.
	completed, err := app.DeployUp(ctx, a.sess, envName, app.DeployUpOptions{Wait: true})
	if err != nil {
		return err
	}
	if !completed {
		return app.ErrDeclined
	}
	return nil
}

func (a stageRunner) Bootstrap(ctx context.Context, envName string) error {
	return app.Bootstrap(ctx, a.sess, envName, app.BootstrapOptions{Run: true})
}
