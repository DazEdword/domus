package cli

// The guided walk: `domus onboard` renders the derived checklist and
// completes open stages one confirmation each. Everything resumable
// falls out of the model for free: the walk's starting state is a fresh
// Resolver.Check, so "start over" and "pick up where I left off" are
// the same act, never a mode.
//
// This is CLI choreography, not domain state: it renders through the
// renderer, asks through the same huh session the interviews use, and
// executes through the same performers (and risk gates) the individual
// commands use. The onboard package decides WHAT IS TRUE; the walk decides
// WHEN to ask and WHAT TO RUN NEXT.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/huh/v2"

	"github.com/dazedword/domus/internal/forms"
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

// walkUI is the human interface of the walk. Ask returns an error
// (forms.ErrAborted among others) when there is no answer at all —
// Ctrl+C, EOF, a broken shell. The walk then ends, softly, exactly as if
// the user quit.
type walkUI interface {
	// Show renders the current checklist.
	Show(rep onboard.Report)
	// Ask poses one yes/no offer and reports whether to run it.
	Ask(q question) (bool, error)
	// Note writes a single line of walk commentary.
	Note(text string)
	// Wait animates while a blocking derivation runs and returns its
	// stop function; callers defer it. The fake is a no-op.
	Wait(text string) func()
}

// question is one offer: a clear question, a plain line about what saying
// yes does, and the derived verdict that makes the row open. The meaning
// lives in these fields — never in a bracket of typed keys — so one offer
// reads the same in a huh form, in huh's accessible line prompt, and in
// the walk's tests.
type question struct {
	Title   string // "Run project generation?"
	Purpose string // what saying yes does, in human terms
	Detail  string // the derived verdict that makes this row open
	Affirm  string // the yes answer's own word, required: "Run", "Open"
}

// description is the offer's supporting text: what running does, then
// what the checker actually found.
func (q question) description() string {
	lines := make([]string, 0, 2)
	if q.Purpose != "" {
		lines = append(lines, q.Purpose)
	}
	if q.Detail != "" {
		lines = append(lines, q.Detail)
	}
	return strings.Join(lines, "\n")
}

// askShape is how one stage gets asked about: a question phrased in the
// stage's own terms rather than in its row label, and the line that
// explains what running it does. "%s" is the environment name, filled in
// for env-scoped rows.
type askShape struct {
	title   string
	purpose string
	// inside marks a stage that confirms itself deeper in its action, so
	// the walk does not ALSO offer it: the Secrets row audits the vault
	// and lists the unset keys before it offers the editor, and --yes
	// must never mean "type into my editor".
	inside bool
}

// stageAsk is the walk's question vocabulary. It keys off the stage table
// and falls back to the stage's own label for anything unlisted, so a new
// row is always askable even before it has prose written for it.
var stageAsk = map[onboard.ID]askShape{
	onboard.Project: {
		title:   "Run the project wizard?",
		purpose: "Writes the project file every stage under it reads.",
	},
	onboard.Generation: {
		title:   "Run project generation?",
		purpose: "Rebuilds the deploy/ tree from project.yaml.",
	},
	onboard.Keys: {
		title:   "Set up the vault for %s?",
		purpose: "Creates %s's age key, registers it in .sops.yaml, and seeds its secrets file.",
	},
	onboard.Secrets: {
		title:   "Fill in %s's secrets?",
		purpose: "Names the required keys that are unset, then opens the editor; SOPS re-encrypts on save.",
		inside:  true,
	},
	onboard.Deployment: {
		title:   "Bring up the %s stack?",
		purpose: "Pulls the images and starts the services.",
	},
	onboard.Bootstrap: {
		title:   "Run %s's first-startup steps?",
		purpose: "Initializes the app — the steps 'domus deploy bootstrap' lists.",
	},
}

// asksInside reports a stage whose action carries its own confirmation.
func (w *walk) asksInside(id onboard.ID) bool {
	shape, ok := stageAsk[id]
	return ok && shape.inside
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
	// enough that stopping with Ctrl+C must not re-pay it for a map that
	// has not changed. stale is set by execute and starts true, so the
	// walk opens on fresh truth and re-dials after everything it does;
	// between confirmations the last honest answer IS the honest
	// answer, and the next command's Check catches the outside world.
	last  onboard.Report
	stale bool

	// derived counts the reports this walk has computed; displayed the one
	// it last painted. The closing checklist exists to prove what the walk
	// did, so it renders whenever the screen is behind — and "behind"
	// includes a fresh derivation nobody looked at yet: the loop checks
	// before every offer, and that report is not the map on screen.
	derived   int
	displayed int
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
	w.derived++
	return w.last
}

// run walks the checklist. It returns nil for every human outcome
// (finished, skipped, declined, out of input, interrupted-by-answer);
// errors surface only for real faults. A closing checklist receipts the
// walk — unless the map already on screen is still the truth, in which
// case printing it twice says nothing new.
func (w *walk) run(ctx context.Context, opts walkOptions) error {
	w.opts = opts
	err := w.loop(ctx)
	if !w.current() {
		w.show(w.check(ctx))
	}
	return err
}

// current reports whether the checklist on screen is still the freshest
// answer the walk has: nothing pending a re-derivation, and no derivation
// computed but never painted.
func (w *walk) current() bool { return !w.stale && w.derived == w.displayed }

// show paints the checklist and records that this derivation is now on
// the screen.
func (w *walk) show(rep onboard.Report) {
	w.displayed = w.derived
	w.ui.Show(rep)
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
		w.show(w.check(ctx))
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

		// One confirmation per stage — and for Secrets that confirmation
		// lives inside the stage, after the audit has named the keys, so
		// the walk never asks the same question twice.
		if !w.asksInside(next.Stage) {
			run, err := w.offer(next)
			if err != nil {
				// Ctrl+C, EOF, or a broken shell all end the walk the
				// same way: softly. Nothing is recorded, so stopping
				// here IS resuming later.
				return nil
			}
			if !run {
				// "No" leaves this row open and walks on: the later rows
				// are the human's to decline one at a time, and the
				// closing checklist says what remains.
				w.tried[rowKey(next)] = true
				continue
			}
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

func (w *walk) offer(res onboard.Result) (bool, error) {
	if w.opts.Yes {
		return true, nil
	}
	return w.ui.Ask(w.questionFor(res))
}

// questionFor phrases one offer. The stage's own words come from
// stageAsk; an unlisted stage falls back to its row label, which is
// robotic but never wrong — and it is the checklist, not this map, that
// decides what the walk is allowed to ask about.
func (w *walk) questionFor(res onboard.Result) question {
	shape, ok := stageAsk[res.Stage]
	if !ok {
		title := "Run " + string(res.Stage) + "?"
		if res.Env != "" {
			title = "Run " + string(res.Stage) + " for " + res.Env + "?"
		}
		shape = askShape{title: title, purpose: "Runs " + res.Hint + "."}
	}
	if res.Env != "" {
		shape.title = strings.ReplaceAll(shape.title, "%s", res.Env)
		shape.purpose = strings.ReplaceAll(shape.purpose, "%s", res.Env)
	}
	return question{
		Title:   shape.title,
		Purpose: shape.purpose,
		Detail:  res.Detail,
		Affirm:  "Run",
	}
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
	// Anything a stage does — or tries and fails to do — may have moved
	// the derived state, deployment probes included: the next check
	// re-dials, which is exactly what makes the closing checklist a
	// verification rather than a repeat. A human "no" ran nothing, so the
	// map already on screen stays the truth.
	if !errors.Is(err, ErrDeclined) {
		w.stale = true
		if err != nil {
			w.note(fmt.Sprintf("Stage %s%s did not complete: %v", res.Stage, envSuffix(res.Env), err))
		}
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

		open, err := w.ui.Ask(question{
			Title:   "Open the editor for " + envName + "?",
			Purpose: "SOPS re-encrypts the vault when you save.",
			Detail:  fmt.Sprintf("%d required key(s) still unset", len(rep.Open)),
			Affirm:  "Open",
		})
		if err != nil || !open {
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

// formWalk is the production walkUI. Output — the checklist, the notes,
// the spinner — is the renderer's; questions are huh, run through the same
// forms.Session the interviews use, so the walk's offer and init's
// "Write project.yaml?" gate are one mechanism with two sentences on it.
type formWalk struct {
	render ui.Renderer
	forms  *forms.Session
}

func (s formWalk) Show(rep onboard.Report) {
	s.render.Blank()
	renderChecklist(s.render, rep)
}

func (s formWalk) Note(text string) {
	s.render.Note(text)
}

func (s formWalk) Ask(q question) (bool, error) {
	desc := q.description()
	// huh's accessible line prompt renders titles only, so the offer's
	// supporting lines arrive as ordinary output there; a styled form
	// shows them inside the field.
	if s.forms.Accessible() && desc != "" {
		s.render.Note(desc)
	}
	// No is the default, and it is not a style choice: huh's line prompt
	// answers an EOF with the field's default, so a yes-default would let
	// a dead terminal RUN a stage. Absence of input never approves — the
	// same law readConfirm holds the risk gates to. Running is one
	// deliberate keystroke: y, or the arrow onto Yes and enter.
	run := false
	if err := s.forms.Group("", huh.NewConfirm().
		Title(q.Title).
		Description(desc).
		Affirmative(q.Affirm).
		Negative("Skip").
		Value(&run)); err != nil {
		return false, err
	}
	return run, nil
}

// Wait is the dot spinner on the renderer's own stream — plain output
// never animates, matching what the plain renderer already promises.
func (s formWalk) Wait(text string) func() {
	if s.render.Plain() {
		return func() {}
	}
	return ui.Spin(s.render.Out(), text)
}
