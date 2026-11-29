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
		Short: "Run the project's onboarding that ensures a working stack.",
		Long: "The guided path from empty directory to running stack. onboard shows\n" +
			"the derived checklist, then offers each open stage — wizard for\n" +
			"project.yaml when it is missing, env generate, deploy setup, the\n" +
			"secrets check→edit→re-audit loop, deploy up, and the first-startup\n" +
			"bootstrap steps.\n" +
			"Nothing here is recorded: progress is derived from files and\n" +
			"probes on every pass, so interruption, resume, and 'start over'\n" +
			"are all just walking again. Each stage asks once, in its own\n" +
			"words: y runs it, n or enter leaves the row open and walks on,\n" +
			"Ctrl+C stops — and the checklist you are left looking at is the\n" +
			"honest one. --plain (or DOMUS_PLAIN=1) asks through huh's\n" +
			"accessibility mode, the same line prompts init uses. --yes\n" +
			"accepts the walk's offers but never a risk gate: protected\n" +
			"environments still confirm explicitly, and secrets stay hands-on\n" +
			"— the editor opens only when a human asked for it. --stage runs\n" +
			"exactly one stage; --from starts the walk at one; --skip-deploy\n" +
			"stops before deploy up. Without an\n" +
			"interactive terminal onboard degrades to the checklist with\n" +
			"per-row commands — the scripted path is every stage's own verb.",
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
				return nil
			}

			// The session carries the command context: Ctrl+C ends the
			// walk softly, receipt included.
			runner := stageRunner{root: root, sess: sess, paths: paths}
			return app.Walk(cmd.Context(),
				terminalWalk{render: root.render, forms: forms.New(cmd.Context(), root.wizardOptions())},
				res, runner.actions(skipDeploy), opts)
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

// actions registers this walk's capabilities. --skip-deploy leaves the
// deployment entry out; the Bootstrap action runs the automatable
// first-startup steps (Run: true — this walk already posed the offer,
// and the protected-environment gate still fires inside).
func (a stageRunner) actions(skipDeploy bool) app.StageActions {
	r := app.StageActions{
		onboard.Project:      a.Wizard,
		onboard.Generation:   a.Generate,
		onboard.ControlTools: a.ControlTools,
		onboard.Keys:         a.Scaffold,
		onboard.Secrets:      a.EditSecrets,
		onboard.Bootstrap:    a.Bootstrap,
	}
	if !skipDeploy {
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
