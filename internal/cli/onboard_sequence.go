package cli

// The guided walk: `domus onboard` renders the derived checklist and
// completes open stages one confirmation each. Everything resumable
// falls out of the model for free: the walk's starting state is a fresh
// Resolver.Check, so "start over" and "pick up where I left off" are
// the same act, never a mode.
//
// This is CLI choreography, not domain state: it touches the human
// through the renderer and executes through the same performers (and
// risk gates) the individual commands use. The onboard package decides
// WHAT IS TRUE; the walk decides WHEN to ask and WHAT TO RUN NEXT.

import (
	"context"
	"errors"
	"fmt"

	"github.com/dazedword/domus/internal/onboard"
	"github.com/dazedword/domus/internal/ui"
)

// ErrDeclined reports a human "no" — a risk gate that declined, an
// interrupted wizard, an editor offer skipped. It ends one stage's turn,
// never the walk: the stage is marked tried and the checklist stays
// honest about what remains.
var ErrDeclined = errors.New("declined")

// stageAction completes one stage for the named environment ("" for
// user- and project-scope stages). Implementations are the same
// performers the individual commands use, idempotent, and they never
// bypass a risk gate.
type stageAction func(ctx context.Context, envName string) error

// stageActions is the walk's ONE capability list. A stage is offered
// only when it appears here, so --skip-deploy is expressed by leaving
// the deploy-side entries out, not by a second hardcoded switch that
// can drift from the first. Two stages get walk attention beyond their
// entry: Secrets is a check→edit→re-audit loop around its action (the
// action opens the editor; trust lands in the re-audit), and a clean
// Project run invalidates the resolver, the wizard having rewritten the
// source of truth.
type stageActions map[onboard.ID]stageAction

// walkUI is the human interface of the walk. Prompt returns an error
// (ui.ErrNoInput among others) when there is no interactive input —
// the walk then ends, softly, exactly as if the user quit.
type walkUI interface {
	// Show renders the current checklist.
	Show(rep onboard.Report)
	// Prompt asks one question and returns the chosen Key.
	Prompt(prompt string, choices ...ui.Choice) (string, error)
	// Note writes a single line of walk commentary.
	Note(text string)
	// Wait animates while a blocking derivation runs and returns its
	// stop function; callers defer it. The fake is a no-op.
	Wait(text string) func()
}

// walkOptions is the walk's selection: which stage(s) are in play and
// how much asking is waived.
type walkOptions struct {
	// Only names a single stage to run and exit (--stage).
	Only onboard.ID
	// From starts the walk at a stage, skipping anything earlier (--from).
	From onboard.ID
	// Envs restricts environment-scoped stages (-e). Empty: all.
	Envs []string
	// Yes accepts every offer. Risk gates stay interactive regardless.
	Yes bool
}

type walk struct {
	ui       walkUI
	actions  stageActions
	resolver *onboard.Resolver
	opts     walkOptions
	tried    map[string]bool // "stage/env" rows already offered or attempted

	// last is the most recent derivation, fresh until a stage runs.
	// A derivation means the whole checklist's probes: a decrypt and a
	// compose listing per environment, SSH dials included — expensive
	// enough that quitting with "q" must not re-pay it for a map that
	// has not changed. stale is set by execute and starts true, so the
	// walk opens on fresh truth and re-dials after everything it does;
	// between confirmations the last honest answer IS the honest
	// answer, and the next command's Check catches the outside world.
	last  onboard.Report
	stale bool
}

func newWalk(u walkUI, actions stageActions, resolver *onboard.Resolver) *walk {
	return &walk{ui: u, actions: actions, resolver: resolver,
		tried: map[string]bool{}, stale: true}
}

// check derives the report through the seam, animating the wait —
// unless nothing has run since the last derivation, in which case the
// fresh answer is the one already on screen.
func (w *walk) check(ctx context.Context) onboard.Report {
	if !w.stale && w.last != nil {
		return w.last
	}
	stop := w.ui.Wait("Deriving onboarding state…")
	defer stop()
	w.last = w.resolver.Check(ctx)
	w.stale = false
	return w.last
}

// run walks the checklist. It returns nil for every human outcome
// (finished, skipped, declined, out of input, interrupted-by-answer);
// errors surface only for real faults. The final checklist renders on
// every exit path — that is the walk's receipt.
func (w *walk) run(ctx context.Context, opts walkOptions) error {
	w.opts = opts
	err := w.loop(ctx)
	w.ui.Show(w.check(ctx))
	return err
}

func rowKey(res onboard.Result) string { return string(res.Stage) + "/" + res.Env }

var fromIndex = func() map[onboard.ID]int {
	m := map[onboard.ID]int{}
	for i, id := range onboard.Order() {
		m[id] = i
	}
	return m
}()

// runnable is registration, not a switch: the command decided what this
// walk can complete when it built the stageActions map.
func (w *walk) runnable(id onboard.ID) bool {
	_, ok := w.actions[id]
	return ok
}

func (w *walk) visible(res onboard.Result) bool {
	if w.opts.Only != "" {
		return res.Stage == w.opts.Only
	}
	// --from hides everything BEFORE the named stage. No exception list:
	// unrunnable stages (config) are never offered anyway, and project
	// honouring --from is the point of the flag.
	if fromIndex[res.Stage] < fromIndex[w.opts.From] {
		return false
	}
	if res.Env != "" && len(w.opts.Envs) > 0 {
		found := false
		for _, e := range w.opts.Envs {
			if e == res.Env {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (w *walk) loop(ctx context.Context) error {
	if w.opts.Only == "" {
		// Open by showing where we are; the checklist is the walk's map.
		w.ui.Show(w.check(ctx))
	}
	if w.opts.Only != "" {
		return w.runOnly(ctx)
	}

	for {
		rep := w.check(ctx)
		next, ok := w.firstOpen(rep)
		if !ok {
			return nil
		}

		decision, err := w.offer(next)
		if err != nil {
			// No input (EOF), Ctrl+C, or a broken shell all end the walk
			// the same way a quit answer would — softly, receipt included.
			return nil
		}
		switch decision {
		case "n":
			w.tried[rowKey(next)] = true
			continue
		case "s":
			w.note("Rest of the walk skipped — the checklist shows what is left.")
			return nil
		case "q":
			return nil
		}

		if err := w.execute(ctx, next); err != nil && !errors.Is(err, ErrDeclined) {
			// Hard faults end the walk; declines and skipped rows just
			// mark it tried and move on.
			return err
		}
		w.tried[rowKey(next)] = true
	}
}

// runOnly executes exactly one stage everywhere it is open (--stage).
// No offers: naming the stage IS the confirmation; risk gates still run.
func (w *walk) runOnly(ctx context.Context) error {
	rep := w.check(ctx)
	var open []onboard.Result
	var seen *onboard.Result
	for _, res := range rep {
		if res.Stage != w.opts.Only || !w.visible(res) {
			continue
		}
		row := res
		seen = &row
		if res.Status == onboard.Missing {
			open = append(open, res)
		}
	}
	if seen == nil {
		w.note(fmt.Sprintf("Nothing to report for stage %s under this selection.", w.opts.Only))
		return nil
	}
	if len(open) == 0 {
		w.note(stageStateNote(*seen))
		return nil
	}
	for _, res := range open {
		if !w.runnable(res.Stage) {
			w.note(fmt.Sprintf("Stage %s has no completing action in this build.", res.Stage))
			return nil
		}
		if err := w.execute(ctx, res); err != nil && !errors.Is(err, ErrDeclined) {
			return err
		}
		w.tried[rowKey(res)] = true
	}
	return nil
}

func stageStateNote(res onboard.Result) string {
	switch res.Status {
	case onboard.Done:
		return "Stage " + string(res.Stage) + " is already complete."
	case onboard.Blocked:
		return "Stage " + string(res.Stage) + " cannot run yet — " + res.Detail + "."
	default:
		return "Stage " + string(res.Stage) + " is not open: " + res.Detail + "."
	}
}

// firstOpen finds the first checklist row the walk should offer. The
// report's own order (env-major after the project rows) is the walk's
// order: finish one environment before starting the next.
func (w *walk) firstOpen(rep onboard.Report) (onboard.Result, bool) {
	for _, res := range rep {
		if res.Status != onboard.Missing || !w.runnable(res.Stage) || !w.visible(res) || w.tried[rowKey(res)] {
			continue
		}
		return res, true
	}
	return onboard.Result{}, false
}

// stageChoices: y runs the stage, n skips this row, s stops the walk
// (the receipt still lists what remains), q ends now.
var stageChoices = []ui.Choice{
	{Key: "y", Default: true},
	{Key: "n"},
	{Key: "s"},
	{Key: "q"},
}

func (w *walk) offer(res onboard.Result) (string, error) {
	if w.opts.Yes {
		return "y", nil
	}
	where := string(res.Stage)
	if res.Env != "" {
		where += " for " + res.Env
	}
	return w.ui.Prompt(where+" — "+res.Detail+". Run now?", stageChoices...)
}

// execute runs the stage's registered completing action, reporting
// through notes. ErrDeclined means a human said no somewhere in the
// chain (wizard abort, risk gate, editor skip): the walk continues, the
// row is tried.
func (w *walk) execute(ctx context.Context, res onboard.Result) error {
	fn, ok := w.actions[res.Stage]
	if !ok {
		return ErrDeclined
	}
	// Anything a stage does — or tried and failed to do — may have
	// moved the derived state, including the deployment probes: the
	// next check re-dials, which is exactly the point. Between
	// confirmations nothing has, and check() says so.
	w.stale = true
	var err error
	switch res.Stage {
	case onboard.Secrets:
		// The registered action opens the editor; the loop around it
		// re-audits, which is where trust actually lands.
		err = w.secretsLoop(ctx, res.Env, fn)
	default:
		err = fn(ctx, res.Env)
		if err == nil && res.Stage == onboard.Project {
			// The wizard rewrote the source of truth: every memoized
			// read — environment lists included — must go.
			w.resolver.Invalidate()
		}
	}
	if errors.Is(err, ErrDeclined) {
		return ErrDeclined
	}
	if err != nil {
		w.note(fmt.Sprintf("Stage %s%s did not complete: %v", res.Stage, envSuffix(res.Env), err))
	}
	return err
}

func envSuffix(env string) string {
	if env == "" {
		return ""
	}
	return " (" + env + ")"
}

// secretsLoop is the check → edit → re-audit loop: SOPS stays the only
// writer, and trust lands in the RE-audit, not in a clean editor exit.
// Guidance for every unset key comes from the requirements table's
// Purpose column; a second round labels the stubborn ones "still empty".
func (w *walk) secretsLoop(ctx context.Context, envName string, edit stageAction) error {
	first := true
	prev := map[string]bool{}
	for {
		rep, err := w.resolver.AuditSecrets(ctx, envName)
		if err != nil {
			w.note(err.Error())
			return ErrDeclined
		}
		if len(rep.Open) == 0 {
			if !first {
				w.note("Vault for " + envName + " is complete.")
			}
			return nil
		}

		for _, f := range rep.Open {
			guidance := f.Purpose
			if guidance == "" {
				guidance = "required, unset (normally generated at setup — unset is unexpected)"
			}
			if prev[f.Key] {
				guidance += " — still empty"
			}
			w.note(f.Key + ": " + guidance)
			prev[f.Key] = true
		}

		if w.opts.Yes {
			// --yes accepts offers; it does not type into an editor on
			// the human's behalf.
			w.note("Secrets still unset for " + envName + " — fill them: domus secrets edit -e " + envName)
			return ErrDeclined
		}

		key, err := w.ui.Prompt("Open the editor for "+envName+"?",
			ui.Choice{Key: "e", Default: true},
			ui.Choice{Key: "s"})
		if err != nil {
			return ErrDeclined
		}
		if key != "e" {
			return ErrDeclined
		}
		if err := edit(ctx, envName); err != nil {
			if !errors.Is(err, ErrDeclined) {
				w.note("Editor run failed for " + envName + ": " + err.Error())
			}
			return ErrDeclined
		}
		// The vault changed on disk — the memoized decrypt must go with
		// it, or the re-audit would compare against the pre-edit world.
		w.resolver.Invalidate()
		first = false
	}
}

func (w *walk) note(text string) { w.ui.Note(text) }

// rendererWalk is the production walkUI: the checklist renders through
// renderChecklist, exactly as `status` and the command tails do; the
// rest is the renderer's own vocabulary.
type rendererWalk struct {
	render ui.Renderer
}

func (s rendererWalk) Show(rep onboard.Report) {
	s.render.Blank()
	renderChecklist(s.render, rep)
}

func (s rendererWalk) Note(text string) {
	s.render.Note(text)
}

func (s rendererWalk) Prompt(prompt string, choices ...ui.Choice) (string, error) {
	c, err := s.render.Choose(prompt, choices...)
	if err != nil {
		return "", err
	}
	return c.Key, nil
}

// Wait is the dot spinner on the renderer's own stream — plain output
// never animates, matching what the plain renderer already promises.
func (s rendererWalk) Wait(text string) func() {
	if s.render.Plain() {
		return func() {}
	}
	return ui.Spin(s.render.Out(), text)
}
