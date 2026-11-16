package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
	"github.com/spf13/cobra"
)

func newOnboardCommand(root *RootCommand) *cobra.Command {
	var stageFlag, fromFlag string
	var yes, skipDeploy bool

	cmd := &cobra.Command{
		Use:   "onboard",
		Short: "Walk the project's remaining onboarding stages, one confirmation each",
		Long: "The guided path from empty directory to running stack. onboard shows\n" +
			"the derived checklist, then offers each open stage — wizard for\n" +
			"project.yaml when it is missing, env generate, deploy setup, the\n" +
			"secrets check→edit→re-audit loop, and deploy up — one confirmation\n" +
			"each. Nothing here is recorded: progress is derived from files and\n" +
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
			// Like init, onboard may run BEFORE a project marker exists:
			// the walk itself creates it.
			paths, err := root.initPaths()
			if err != nil {
				return err
			}

			// Validate selection and flags BEFORE the interactivity gate:
			// a typo is a hard error in both modes, and the scripted
			// checklist path honors -e too.
			res := root.stageResolver(paths, false)
			_, _ = res.LoadProject() // project.yaml only — the probes belong to the walk
			if err := root.validateEnvSelection(res); err != nil {
				return err
			}
			opts, err := walkSelection(stageFlag, fromFlag, yes, root)
			if err != nil {
				return err
			}

			if !root.wizardAvailable(root.wizardOptions()) {
				root.render.Warn("onboard needs an interactive terminal — showing the checklist instead.")
				rep := root.stageResolver(paths, true).Check(cmd.Context())
				if root.envExplicit() {
					rep = rep.ForEnv(root.envName())
				}
				root.render.Blank()
				renderChecklist(root.render, rep)
				root.render.Blank()
				root.render.Note("Each open row lists the command that completes it; domus onboard walks them when you have a TTY.")
				return nil
			}

			// Ctrl+C is the walk's stop: the session carries the command's
			// context, so an interrupted offer ends the walk the same way
			// an interrupted interview does — softly, receipt included.
			w := newWalk(
				formWalk{render: root.render, forms: forms.New(cmd.Context(), root.wizardOptions())},
				stageRunner{root: root, paths: paths}.actions(skipDeploy),
				res,
			)
			return w.run(cmd.Context(), opts)
		},
	}

	cmd.Flags().StringVar(&stageFlag, "stage", "", "run exactly one stage and exit (one of: "+strings.Join(stageIDs(), "|")+")")
	cmd.Flags().StringVar(&fromFlag, "from", "", "start the walk at this stage, leaving earlier ones alone")
	cmd.Flags().BoolVar(&yes, "yes", false, "accept every stage offer (risk gates and editors stay interactive)")
	cmd.Flags().BoolVar(&skipDeploy, "skip-deploy", false, "stop before the deployment stage")
	return cmd
}

// validateEnvSelection fails a pinned -e that names no environment in
// the loaded project — the same contract status applies, so a typo is
// an error before any walk or checklist renders.
func (c *RootCommand) validateEnvSelection(res *onboard.Resolver) error {
	if !c.envExplicit() {
		return nil
	}
	if proj := res.Project(); proj != nil {
		if sel := c.envName(); proj.Environments[sel].Name == "" {
			return fmt.Errorf("invalid environment: %s", sel)
		}
	}
	return nil
}

// stageIDs lists the walk's vocabulary from the stage table itself — the
// flag help can never drift from what the walk accepts.
func stageIDs() []string {
	out := make([]string, 0, len(onboard.Order()))
	for _, id := range onboard.Order() {
		out = append(out, string(id))
	}
	return out
}

// walkSelection validates and translates the flags into the walk's
// vocabulary. Unknown stage names fail at the door, listing the truth.
func walkSelection(stageFlag, fromFlag string, yes bool, root *RootCommand) (walkOptions, error) {
	opts := walkOptions{Yes: yes}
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

// stageRunner executes each stage through the SAME services (and the
// SAME risk gates) the individual commands use — the walk is a
// conductor, never a bypass.
type stageRunner struct {
	root  *RootCommand
	paths project.Paths
}

// actions registers this walk's completing actions. --skip-deploy
// simply leaves the deploy-side stage out: an unregistered stage is
// never offered, only reported. Bootstrap is unregistered by design
// until its first automatable step ships a runner — until then the
// row's hint ('domus deploy bootstrap -e <env>') is the honest
// completing path.
func (a stageRunner) actions(skipDeploy bool) stageActions {
	r := stageActions{
		onboard.Project:    a.Wizard,
		onboard.Generation: a.Generate,
		onboard.Keys:       a.Scaffold,
		onboard.Secrets:    a.EditSecrets,
	}
	if !skipDeploy {
		r[onboard.Deployment] = a.Deploy
	}
	return r
}

func (a stageRunner) Wizard(ctx context.Context, _ string) error {
	_, err := runInitWizard(ctx, a.root, a.paths)
	if errors.Is(err, forms.ErrAborted) {
		return ErrDeclined
	}
	return err
}

func (a stageRunner) Generate(_ context.Context, _ string) error {
	svc := render.NewService(a.paths, a.root.progress())
	res, err := svc.GenerateAll(render.ApplyOptions{})
	if err != nil {
		return err
	}
	if len(res.Conflicts) > 0 {
		// Honest partial success: conflicts keep files stale; the walk's
		// final checklist shows the remaining drift instead of nagging.
		a.root.render.Warn(fmt.Sprintf("%d file(s) conflicted — 'domus upgrade' resolves them.", len(res.Conflicts)))
	}
	return nil
}

func (a stageRunner) Scaffold(ctx context.Context, envName string) error {
	// performEnvSetup runs on the WALK's resolved paths — the same root
	// every row was derived from, never a re-discovery from cwd.
	_, err := performEnvSetup(ctx, a.root, a.paths, envName)
	return err
}

func (a stageRunner) EditSecrets(ctx context.Context, envName string) error {
	// The plaintext-exposure gate runs for every editor launch — walk
	// offers, --yes, everything included.
	completed, err := performSecretsEdit(ctx, a.root, a.paths, envName, false)
	if err != nil {
		return err
	}
	if !completed {
		return ErrDeclined
	}
	return nil
}

func (a stageRunner) Deploy(ctx context.Context, envName string) error {
	// Same performer as `domus deploy up`, same gate: the walk never
	// bypasses approve() — even under --yes, a protected environment
	// confirms this run explicitly.
	completed, err := performDeployUp(ctx, a.root, a.paths, envName, true, false)
	if err != nil {
		return err
	}
	if !completed {
		return ErrDeclined
	}
	return nil
}
