// Package onboard is the onboarding domain: the stage table and the
// Resolver that derives a checklist from artifacts, files and probes.
// Progress is derived, never recorded, so the honest answer holds in any
// clone at any interruption point.
//
// The package computes only — no rendering, no execution. It says WHAT
// IS TRUE; the walk (internal/app/walk.go) decides WHEN things run.
package onboard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"

	"github.com/dazedword/domus/internal/command"
	"github.com/dazedword/domus/internal/compose"
	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/control"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/dazedword/domus/internal/project"
	"github.com/dazedword/domus/internal/render"
)

// ID names one onboarding stage.
type ID string

const (
	Config     ID = "config"     // user config file (informational: every key has a default)
	Project    ID = "project"    // project.yaml exists and loads
	Generation ID = "generation" // deploy/ matches the render plan (zero drift)
	// ControlTools: this machine (the control node) carries the toolchain
	// pinned in the project's generated mise.toml.
	ControlTools ID = "control-tools"
	Keys         ID = "keys"       // per env: age key + creation rule + encrypted secrets
	Secrets      ID = "secrets"    // per env: decrypts, and every required key is set
	Mail         ID = "mail"       // per env: an SMTP relay is configured and its handshake answers
	Provision    ID = "provision"  // per env: the remote machine is ready (docker answers over ssh)
	Deployment   ID = "deployment" // per env: stack up and running
	Bootstrap    ID = "bootstrap"  // per env: the AUTOMATED first-startup steps, verified
)

// Scope says how often a stage is evaluated.
type Scope uint8

const (
	UserScope    Scope = iota // once per machine
	ProjectScope              // once per project.yaml
	EnvScope                  // once per environment discovered from it
)

// Status is the derived verdict for one stage. Unverified is the zero
// value on purpose: an unset verdict means "no verdict", never a silent
// pass — and never a silent failure either.
type Status uint8

const (
	// Unverified: no verdict available — the probe failed, tooling is
	// absent, or this build does not check the stage yet.
	Unverified Status = iota
	// Done: the check passed.
	Done
	// Missing: the condition is false; Hint names the completing command.
	Missing
	// Blocked: an upstream stage is Missing, so this check was not run.
	Blocked
	// Deferred: the row's live probe is held back because the walk has
	// not ENTERED this environment yet — work moves one environment at a
	// time, and nothing is dialled out of turn. Whole-truth surfaces
	// (status, receipts, --stage) never produce it.
	Deferred
)

// Result is one checklist row.
type Result struct {
	Stage  ID
	Env    string // "" for user- and project-scope rows
	Status Status
	Detail string
	Hint   string // copy-pasteable completing command; set only for Missing rows, so it never advertises a command for a verdict we do not have
}

// Report is a checklist in table order.
type Report []Result

func Failed(res Result) bool {
	if byID[res.Stage].informational {
		return false
	}
	return res.Status == Missing || res.Status == Blocked
}

// ForEnv narrows the report to one environment, keeping the user- and
// project-scope rows.
func (rep Report) ForEnv(name string) Report {
	out := make(Report, 0, len(rep))
	for _, res := range rep {
		if res.Env == "" || res.Env == name {
			out = append(out, res)
		}
	}
	return out
}

// DeploymentProbe reports the compose health verdict for one
// environment's stack. The CLI wires it to deploy.Service.Health —
// including the --fast policy: remote environments are not dialed in a
// fast run, and the resulting error is an unverified row, never a
// guessed one.
type DeploymentProbe func(ctx context.Context, envName string) (compose.HealthReport, error)

// Progress receives one row label immediately before each probe that can
// take real time (mise, decrypt, compose/SSH, step probes). The walk
// feeds it to the spinner, so waiting names its subject. Feedback, never
// truth: nothing in the report depends on it, and nil silences it.
type Progress func(phase string)

// ControlChecker answers the control-node question: one machine, the
// project's pinned toolchain, the full verdict. It is exactly what
// internal/control.Service already does — production passes the real
// thing, tests pass a frozen Report, and neither side adapts.
type ControlChecker interface {
	Check(ctx context.Context) control.Report
}

// The seam is the service's own shape, not a translation layer.
var _ ControlChecker = (*control.Service)(nil)

// stageDef is one row of the single source of truth: order, scope, the
// completing command and the dependency edges that drive short-circuiting.
type stageDef struct {
	id       ID
	scope    Scope
	hint     string // %s is the environment name for env-scoped stages
	upstream []ID   // a Missing upstream blocks this stage; unverified and
	// blocked upstreams do not — their own rows already tell the truth, and
	// the check here would merely repeat it
	// informational: the stage is never a strict-mode failure. Config's
	// keys all have built-in defaults, so its absence is a hint, never a
	// failure.
	informational bool
}

var table = []stageDef{
	{id: Config, scope: UserScope, hint: "domus config init", informational: true},
	{id: Project, scope: ProjectScope, hint: "domus init"},
	{id: Generation, scope: ProjectScope, hint: "domus env generate --all", upstream: []ID{Project}},
	// The control-node toolchain is a project fact the moment mise.toml is
	// generated: derived per machine against the project's pins, completing
	// every later probe that shells out to sops, age or ansible.
	{id: ControlTools, scope: ProjectScope, hint: "domus control install", upstream: []ID{Project, Generation}},
	// Environment discovery reads project.yaml; everything else below is
	// pure filesystem stats. Generation IS a keys upstream: 'deploy
	// setup' ends by copying the rendered dev env file, so with
	// generation open the hint it advertises would half-scaffold and die.
	{id: Keys, scope: EnvScope, hint: "domus deploy setup -e %s", upstream: []ID{Project, Generation, ControlTools}},
	// Decrypt runs through env.Loader, which parses the generated .env
	// first: with generation open the attempt fails on plumbing, not
	// secrets. Empty-but-decryptable values make Secrets Missing; that
	// does NOT block Deployment — a stack can be up with empty keys, and
	// the checklist reports both truths side by side.
	{id: Secrets, scope: EnvScope, hint: "domus secrets check -e %s", upstream: []ID{Project, Generation, Keys, ControlTools}},
	// Outbound mail is mandatory for the platform to work — password
	// resets, invites and alerts all ride on it — so the row is a real
	// verdict, not an informational note: skipping it in the walk leaves
	// it Missing and blocks sign-off until a relay is configured AND the
	// handshake proves it. Dev's Mailpit answers Done without a dial:
	// the capture box is the relay there.
	{id: Mail, scope: EnvScope, hint: "domus init", upstream: []ID{Project, Generation, Keys, Secrets, ControlTools}},
	// Provisioning is the remote machine's own row: a deploy target must
	// be able to RUN docker before a stack can land on it. Local
	// environments answer trivially (this machine is the host); remote
	// ones are judged by live ssh/docker facts, never by a marker file.
	{id: Provision, scope: EnvScope, upstream: []ID{Project, Generation, ControlTools}},
	// Provision sits upstream of Deployment on purpose: a fresh VPS with
	// no docker must read "blocked — waiting on provision", not a failed
	// deployment probe and not an offer that dies mid-rsync.
	{id: Deployment, scope: EnvScope, hint: "domus deploy up -e %s", upstream: []ID{Project, Generation, Keys, Provision}},
	// Bootstrap judges the first-startup step registry, which holds only
	// automated steps; the human validation is never a row — the walk
	// closes the journey with its sign-off outro (see internal/app/walk.go)
	// pointing at the guide.
	{id: Bootstrap, scope: EnvScope, hint: "domus deploy bootstrap -e %s", upstream: []ID{Deployment}},
}

var byID = func() map[ID]stageDef {
	m := make(map[ID]stageDef, len(table))
	for _, def := range table {
		m[def.id] = def
	}
	return m
}()

// Order returns the stage IDs in checklist order — the CLI walk's
// --from gate and flag parsing read the table through this instead of
// hardcoding a list that could drift.
func Order() []ID {
	out := make([]ID, 0, len(table))
	for _, def := range table {
		out = append(out, def.id)
	}
	return out
}

// Valid reports whether s names a stage.
func Valid(s string) bool {
	_, ok := byID[ID(s)]
	return ok
}

// Invalidate drops every memoized read (project load, vault decrypts,
// step probes). The CLI walk calls it after a stage that REWRITES sources
// of truth — the project wizard regenerating project.yaml — so the next
// Check sees the new world instead of the cached old one. Everything else
// the walk runs is monotonic and needs no invalidation.
func (r *Resolver) Invalidate() {
	r.proj, r.projErr, r.loaded = nil, nil, false
	r.secrets = nil
}

func (d stageDef) hintFor(envName string) string {
	if d.scope == EnvScope {
		return fmt.Sprintf(d.hint, envName)
	}
	return d.hint
}

// Resolver computes reports for one project. Build one per CLI run: the
// project load is memoized, and the later increments (decrypt, compose
// probes) attach their caches here.
type Resolver struct {
	Paths project.Paths
	// UserConfigPath is the resolved user config file. "" means it could
	// not be determined and the config row reports unverified.
	UserConfigPath string

	FS     file.FileManager
	Config *config.Manager
	Render *render.Service

	// Loader is the vault decrypt seam (env.Loader in production; a fake
	// in tests) and LookPath the tooling preflight seam. Both exist so a
	// check never dies on a spawn error: missing binaries yield
	// unverified rows. The audit built on them lives in internal/env.
	Loader   env.VaultLoader
	LookPath func(string) (string, error)

	// Control answers the control-node verdict for this machine:
	// internal/control's Service in production (it satisfies the
	// interface by construction), a scripted fake in tests. nil means
	// this build does not check the toolchain — an unverified row,
	// never a guessed one.
	Control ControlChecker

	// PsProbe is the deployment listing seam: it returns the typed
	// health verdict for an environment, dialing the remote daemon when
	// the deployment names one. The CLI wires it to deploy.Service.Health
	// (see DeploymentProbe); nil means this build cannot check
	// deployments (an unverified row, never a guessed one). An error
	// means the daemon/SSH was unreachable — or this run chose not to
	// dial (--fast) — also unverified, not "missing".
	PsProbe DeploymentProbe

	// StepsProbe reports the first-startup step registry for an
	// environment (see bootstrap.go). The CLI wires it to the registry
	// in internal/deploy; this package adapts it through StepsProbe so
	// the model stays free of the deploy service's execution machinery.
	StepsProbe StepsProbe

	// ProvisionProbe answers what an environment's deployment target
	// says about itself (deploy.HostInfo, see provision.go). The CLI
	// wires it to deploy.Service with the --fast policy, like the other
	// live probes; nil means this build cannot check hosts (an
	// unverified row, never a guessed one).
	ProvisionProbe ProvisionProbe

	// MailProbe runs the relay handshake for an environment's configured
	// SMTP block (see mail.go). The CLI wires it to internal/notifications
	// over the decrypted vault; nil means this build cannot dial relays —
	// a configured relay then reads unverified, an unconfigured one still
	// reads missing from project.yaml alone.
	MailProbe MailProbe

	// Targets names where an environment deploys ("root@203.0.113.7");
	// "" means this machine. Rows and offers name the WHERE; nil speaks
	// generically.
	Targets func(envName string) string

	// Dial proves an environment's endpoint is reachable — bounded,
	// explicit, its failure a full sentence naming endpoint, remedy, and
	// docs. The walk's entry question runs it before touching a remote
	// environment's rows; nil means this build cannot prove anything.
	Dial func(ctx context.Context, envName string) error

	// Active confines live dials (deployment listing, step probes) to the
	// environments a caller is working on right now; the rest read
	// Deferred. The walk enters one at a time. nil — status, receipts,
	// --stage — dials everything.
	Active func(envName string) bool

	// Progress receives one row label before each slow probe runs. nil
	// silences it.
	Progress Progress

	proj    *config.Project // memoized project.yaml load
	projErr error
	loaded  bool

	// secrets memoizes decryption per environment (perf trick #2): one
	// sops run serves the stage-5 row, the secrets check, and — once the
	// deployment probe lands — the compose env load.
	secrets map[string]vaultLoad
}

// NewResolver wires a resolver with production dependencies.
func NewResolver(paths project.Paths, userConfigPath string) *Resolver {
	return &Resolver{
		Paths:          paths,
		UserConfigPath: userConfigPath,
		FS:             file.NewFileManager(),
		Config:         &config.Manager{},
		Render:         render.NewService(paths, console.Nop),
		Loader:         env.NewLoader(&command.Manager{Dir: paths.ProjectRoot}, paths.ProjectRoot),
		LookPath:       exec.LookPath,
		Control:        control.NewService(paths.ProjectRoot),
	}
}

// Project returns the memoized project.yaml load — nil until LoadProject
// or Check has run, or when the file does not load. Callers render
// headers from it; the report is derived, this is just what the report
// was derived from.
func (r *Resolver) Project() *config.Project { return r.proj }

// Target answers where "domus deploy up -e X" lands: the remote endpoint,
// or "" for this machine. Offer prose uses it so the destination is on
// screen before the yes.
func (r *Resolver) Target(envName string) string {
	if r.Targets == nil {
		return ""
	}
	return r.Targets(envName)
}

// report announces a probe about to run; see the Progress field.
func (r *Resolver) report(stage ID, envName string) {
	if r.Progress != nil {
		if envName == "" {
			r.Progress(string(stage))
		} else {
			r.Progress(string(stage) + " " + envName)
		}
	}
}

// worksOn reports whether this derivation may dial the environment's
// live probes; see the Active field.
func (r *Resolver) worksOn(envName string) bool {
	return r.Active == nil || r.Active(envName)
}

// deferredRow is the held-back verdict of an un-entered environment: no
// probe ran, so no verdict exists — and no hint, never.
func deferredRow(def stageDef, envName string) Result {
	return Result{Stage: def.id, Env: envName, Status: Deferred,
		Detail: "not dialled yet — checked when the walk enters"}
}

// LoadProject performs the project.yaml read and memoizes it — the
// cheap half of a Check, with no probes behind it. Callers that need
// the environment list (flag validation, header rendering) must not
// pay for the full checklist derivation they are not going to show:
// every probe the walk runs belongs to the walk, under its spinner.
func (r *Resolver) LoadProject() (*config.Project, error) {
	return r.project()
}

// Check evaluates every stage: user, project, then env-scoped stages per
// environment in sorted order. It never fails — a probe that cannot run
// degrades to an Unverified row, it does not abort the report. ctx
// threads cancellation into the decrypt probe now, and into the compose
// and HTTP probes as they land, without an API change.
func (r *Resolver) Check(ctx context.Context) Report {
	rep := make(Report, 0, 4+5*len(r.envNames()))
	rep = append(rep, r.checkConfig(), r.checkProject())
	rep = append(rep, r.checkGeneration(rep))
	rep = append(rep, r.checkControlTools(ctx, rep))

	// Environments are discovered FROM project.yaml: a file that does not
	// load leaves them unknown, and inventing env-scoped rows for envs we
	// cannot name would be exactly the lie this package exists to avoid.
	for _, name := range r.envNames() {
		for _, def := range table {
			if def.scope != EnvScope {
				continue
			}
			if up, blocked := missingUpstream(def, name, rep); blocked {
				rep = append(rep, blockedRow(def, name, up))
				continue
			}
			switch def.id {
			case Keys:
				rep = append(rep, r.checkKeys(def, name))
			case Secrets:
				rep = append(rep, r.checkSecrets(ctx, def, name))
			case Mail:
				rep = append(rep, r.checkMail(ctx, def, name))
			case Provision:
				rep = append(rep, r.checkProvision(ctx, def, name))
			case Deployment:
				rep = append(rep, r.checkDeployment(ctx, def, name))
			case Bootstrap:
				rep = append(rep, r.checkBootstrap(ctx, def, name))
			default:
				rep = append(rep, unwiredRow(def, name))
			}
		}
	}
	return rep
}

// checkControlTools judges this machine against the project's mise.toml
// through internal/control — the same computation 'domus control check'
// renders, so the row and the verb can never disagree. Warnings (version
// drift, native shadows) keep the row Done: the toolchain ANSWERS, the
// detail says how well. Errors (absent tools, absent mise, no manifest)
// make it Missing, and the env-scoped rows that shell out to sops, age or
// ansible block behind it.
func (r *Resolver) checkControlTools(ctx context.Context, rep Report) Result {
	def := byID[ControlTools]
	if up, blocked := missingUpstream(def, "", rep); blocked {
		return blockedRow(def, "", up)
	}
	if r.Control == nil {
		return unwiredRow(def, "")
	}
	r.report(ControlTools, "")
	ctl := r.Control.Check(ctx)
	if counts := ctl.Counts(); counts[control.Missing]+counts[control.Blocked] > 0 {
		var names []string
		for _, row := range ctl.Rows {
			if row.Status.IsError() {
				names = append(names, row.Tool)
			}
		}
		return Result{Stage: ControlTools, Status: Missing,
			Detail: "missing: " + strings.Join(names, ", "),
			Hint:   def.hint}
	}
	if warns := ctl.Counts()[control.Notice]; warns > 0 {
		return Result{Stage: ControlTools, Status: Done,
			Detail: fmt.Sprintf("toolchain answers, %d warning(s) — see 'domus control check'", warns)}
	}
	return Result{Stage: ControlTools, Status: Done, Detail: "pinned toolchain ready"}
}

func (r *Resolver) envNames() []string {
	proj, _ := r.project()
	if proj == nil {
		return nil
	}
	return proj.SortedEnvironmentNames()
}

func (r *Resolver) project() (*config.Project, error) {
	if !r.loaded {
		r.proj, r.projErr = r.Config.Load(r.Paths.ProjectFile)
		r.loaded = true
	}
	return r.proj, r.projErr
}

func (r *Resolver) checkConfig() Result {
	if r.UserConfigPath == "" {
		return Result{Stage: Config, Detail: "config path could not be determined"}
	}
	_, err := r.FS.Stat(r.UserConfigPath)
	switch {
	case err == nil:
		return Result{Stage: Config, Status: Done, Detail: "user config present"}
	case errors.Is(err, fs.ErrNotExist):
		return Result{Stage: Config, Status: Missing,
			Detail: "no user config — built-in defaults in effect", Hint: byID[Config].hint}
	default:
		return Result{Stage: Config, Detail: "user config unreadable: " + brief(err)}
	}
}

func (r *Resolver) checkProject() Result {
	def := byID[Project]
	_, err := r.FS.Stat(r.Paths.ProjectFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Result{Stage: Project, Status: Missing, Detail: "project.yaml not found", Hint: def.hint}
	case err != nil:
		return Result{Stage: Project, Detail: "project.yaml unreadable: " + brief(err)}
	}
	if _, err := r.project(); err != nil {
		return Result{Stage: Project, Status: Missing,
			Detail: "project.yaml does not load: " + brief(err), Hint: def.hint}
	}
	return Result{Stage: Project, Status: Done,
		Detail: "project.yaml loads (envs: " + strings.Join(r.envNames(), ", ") + ")"}
}

func (r *Resolver) checkGeneration(rep Report) Result {
	def := byID[Generation]
	if up, blocked := missingUpstream(def, "", rep); blocked {
		return blockedRow(def, "", up)
	}
	drifted, err := r.Render.Check(nil) // all environments
	switch {
	case len(drifted) > 0:
		// Check also returns a count-summary error here; at least these
		// files are demonstrably open, whatever else it hit on the way.
		return Result{Stage: Generation, Status: Missing,
			Detail: fmt.Sprintf("%d generated file(s) drift from project.yaml/payload", len(drifted)),
			Hint:   def.hint}
	case err != nil:
		return Result{Stage: Generation, Detail: "drift check failed: " + brief(err)}
	}
	return Result{Stage: Generation, Status: Done, Detail: "deploy/ matches project.yaml/payload"}
}

// checkKeys verifies the three artifacts deploy setup produces per
// environment: the age identity key, its .sops.yaml creation rule and the
// encrypted secrets file. (The env file belongs to generation: the render
// manifest produces it; setup only copies a missing one from dev.)
func (r *Resolver) checkKeys(def stageDef, envName string) Result {
	var absent []string
	missing, err := r.statAbsent(r.Paths.SopsKeysFile(envName))
	if err != nil {
		return Result{Stage: def.id, Env: envName, Detail: "keys check failed: " + brief(err)}
	}
	if missing {
		absent = append(absent, "age key")
	}
	recipient, recipientErr := env.AgeRecipientForEnv(r.FS, r.Paths.SopsConfigFile(), envName)
	if recipientErr != nil {
		// Absent file, absent rule or unreadable yaml — all mean the same
		// thing for this row: this env is not registered in .sops.yaml.
		absent = append(absent, "creation rule")
	}
	missing, err = r.statAbsent(r.Paths.SecretsFile(envName))
	if err != nil {
		return Result{Stage: def.id, Env: envName, Detail: "keys check failed: " + brief(err)}
	}
	if missing {
		absent = append(absent, "encrypted secrets")
	}
	if len(absent) > 0 {
		return Result{Stage: def.id, Env: envName, Status: Missing,
			Detail: "missing: " + strings.Join(absent, ", "),
			Hint:   def.hintFor(envName)}
	}
	// Coherence, not just existence: a vault sealed to a foreign recipient
	// (the leftover of a regenerated age keypair) is every bit as open as
	// a missing one — nothing can read it. The secrets row's decrypt probe
	// would drown that fact in sops' raw stderr; saying it HERE lets the
	// stage model block the secrets row on a Missing keys row whose hint
	// ('domus deploy setup -e %s') carries the repair. Unparseable files
	// and non-age backends defer to the decrypt probe, as before.
	if recipientErr == nil {
		if sealed, err := env.AgeVaultRecipients(r.FS, r.Paths.SecretsFile(envName)); err == nil &&
			len(sealed) > 0 && !env.HasAgeRecipient(sealed, recipient) {
			return Result{Stage: def.id, Env: envName, Status: Missing,
				Detail: "encrypted secrets sealed to a different age key",
				Hint:   def.hintFor(envName)}
		}
	}
	return Result{Stage: def.id, Env: envName, Status: Done,
		Detail: "age key, creation rule, encrypted secrets present"}
}

// statAbsent reports whether path does not exist; any other stat error
// surfaces so an unreadable file never reads as an absent one.
func (r *Resolver) statAbsent(path string) (bool, error) {
	if _, err := r.FS.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// missingUpstream reports the first upstream whose row is Missing.
// Env-scoped upstreams are matched within the same environment.
func missingUpstream(def stageDef, envName string, rep Report) (ID, bool) {
	for _, up := range def.upstream {
		for i := range rep {
			row := &rep[i]
			if row.Stage != up {
				continue
			}
			if byID[up].scope == EnvScope && row.Env != envName {
				continue
			}
			if row.Status == Missing {
				return up, true
			}
			break
		}
	}
	return "", false
}

func blockedRow(def stageDef, envName string, upstream ID) Result {
	detail := "waiting on " + string(upstream)
	if byID[upstream].scope == EnvScope {
		detail += " " + envName
	}
	return Result{Stage: def.id, Env: envName, Status: Blocked, Detail: detail}
}

// unwiredRow is what a stage still without a checker owes the user: an
// honest "no verdict" — no hint, no claim. As of the bootstrap
// increment every stage has a checker; this remains the safe answer for
// a seam a caller never wired (tests, foreign embeds) and for any stage
// the table grows later.
func unwiredRow(def stageDef, envName string) Result {
	return Result{Stage: def.id, Env: envName,
		Detail: "not checked by this build"}
}

// brief flattens an error onto one short line for a checklist row: full
// detail belongs in the dedicated command (secrets check, deploy ps), not
// in a status table.
func brief(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if r := []rune(s); len(r) > 100 {
		return string(r[:100]) + "…"
	}
	return s
}
