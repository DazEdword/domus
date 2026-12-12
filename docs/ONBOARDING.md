# Onboarding Architecture

`domus onboard` conducts the onboarding journey — the guided path to a
working domus setup across the user's envs, from an empty folder or
mid-onboarding. It is idempotent: progress is
derived from artifacts — files, the vault, live probes — never a state
file. Verdicts: `done | missing | blocked | unverified` (zero value).

## The three surfaces

| Surface | Shape | Commands |
| --- | --- | --- |
| **Wizard** | multi-field huh forms (`internal/forms`) | `domus init`, `domus config set` |
| **Onboarding Journey** | one confirm per open checklist row (conducted by `internal/app/walk.go`) | `domus onboard` |
| **Verb** | flags, risk gates, `--yes` | everything else |

- One performer per stage in `internal/app`; verbs and journey offers call
  it. A gate exists in both surfaces or neither.
- Offers default to no (EOF declines). `--yes` accepts offers, never
  gates or editors.
- Journey stages are exactly `app.StageActions`: offered iff registered;
  unregistered ones (`config`) are reported, never run.
- `domus init` is the project wizard alone: writes project.yaml plus the
  safety `.gitignore`, hands off in words. It runs no other stage and
  derives no checklist — `domus onboard` and `domus status` own receipts.
- The user config is CLI self-management (`skipsUserConfigSeed`,
  `internal/cli/root.go`), never a step a verb executes.

## Documentation links

User-facing documentation lives on domuscloud.cc (the `domus-website`
repo, `content/docs/`). Every URL that interactive flows quote is written
exactly once in `internal/app/userdocs.go` (`DocsBase`, `DocsHosting`,
`DocsProvision`, …): walk offers via `askShape.docs`, connectivity-fault
sentences, the wizard's step hints, and the non-TTY handoff all read from
there, so adding or moving a page is a one-file edit — and no surface
can invent a drifting URL.

`domus onboard` opens with a welcome panel (`views.RenderWelcome`, content
from `onboardWelcome()` in the CLI): the journey's framing — a derived
walk, safe to stop and resume — plus the preparation rows no command can
do for the human: the hosting decision, the domain and its DNS, root SSH
to the target machine, the SMTP relay's four values, and the backup
bucket, each with its guide link. The panel is skipped for targeted runs
(`--stage`/`--from`), and its "Begin the guided setup?" ask obeys the
same offer law as every stage: default no, `--yes` waives it.

## Layering

Arrows point down; depguard enforces the laws.

```text
cmd/domus             main + signal context
internal/cli          human edge: cobra adapters, the terminal UI
                      implementation (adapter.go), huh wizards, user-config
                      self-management
internal/app          WORKFLOWS: performers, the onboarding journey, risk
                      policy, service composition — headless, front-end
                      agnostic
internal/ui           renderer vocabulary (leaf: no domain imports)
internal/ui/views     domain-aware terminal presentation (typed results →
                      renderer calls; never prompts, never executes)
internal/forms        huh session machinery          ─┐
charm.land/huh        form widgets                   ─┘ CLI edge only
internal/onboard      derived stage model
internal/control      control-node toolchain domain (mise pins, probes, install plans)
internal/deploy secrets render backup provision       services
─────────────────────────────────────────────────────────────
internal/project    env    config    compose file command console state assets
```

- **presentation-at-the-edge**: `ui`, `ui/views`, `forms`, `huh` are
  importable only by `internal/cli` (plus `cmd/`, `magefiles/` hosts).
  Domain packages and `internal/app` can never drag presentation into
  anyone's graph.
- **app-stays-headless**: `internal/app` imports neither cobra nor viper
  (nor, by the rule above, any presenter). It drives humans through
  `app.UI` / `app.WalkUI` ports and receives its configuration on a
  resolved `app.Session`.
- **ui-never-knows-cli**: presentation is a leaf — views render what they
  are handed, and ask nothing of the command layer.
- **domain-floor**: the bottom block describes things, imports nothing
  from above it.

### Plugging in a second front end

The seam a React (or CI, or JSON-RPC) host uses already exists:

1. Build an `app.Session` (paths, env, settings) and implement `app.UI`
   (+ `app.WalkUI` for the onboarding journey) — confirmations answer from
   the wire, `Show*` methods serialize typed domain results.
2. Call the same `app.*` functions. Nothing in `internal/app` knows a
   terminal exists.
3. Typed outcomes are already the contract: `deploy.UpResult`,
   `onboard.Report`, `backup.RestorePlan`, `app.Risk`, `app.Offer` are
   plain data; progress streams over `console.Progress`; every interactive
   verb also runs non-interactively (`--yes`/`--force`/`--stage`).

Terminal-only surfaces (subprocess streaming via `console.Streams`, raw
`deploy shell`/`logs`, the spinner) simply stay unimplemented elsewhere —
the ports never require what a host cannot do.

`internal/onboard` imports the floor directly; deploy is reached through
the `StepsProbe`/`PsProbe` seams wired by `app.NewResolver` (a
convention, not a law — the resolver builds a render service directly
where honest).

The **control-tools** stage is the machine check: the project's generated
`mise.toml` pins sops, age, and ansible-core (mise's `github:`/`pipx:`
backends — the only sanctioned install path), while git and rsync are
floored against the OS. `internal/control` computes it; `domus control
check|install|uninstall` and this row are the same computation, and the
env-scoped rows that shell out to those tools block behind it.

The **provision** stage is the remote machine's own row: the deploy
target must run docker before a stack lands on it. The verdict is
derived live — ssh dials, and `docker info` answers over that channel
(`deploy.Service.HostFacts`) — never from a marker file; a local
environment is trivially complete. Provisioning sits upstream of
deployment, so a fresh VPS reads "blocked — waiting on provision"
instead of dying mid-rsync. The walk's entry proof was split to match:
`dialAccess` shows ssh only (a reachable-but-unprovisioned host walks
on to its provision row), while `dialTarget` — the deploy-up preflight —
still demands ssh AND docker, and its sentence names the playbook fix.
`app.ProvisionRun` is the single performer (verb and walk alike); the
walk's offer carries the endpoint, and the plan confirmation (root-SSH
prerequisite) stays inside it.

The **bootstrap** stage is the first-startup step registry
(`internal/deploy/bootstrap.go`, `domus deploy bootstrap`). Mechanically
convergeable steps carry `Done`+`Run` and are automatable (LLDAP seed,
Immich admin signup, restic init, Seafile first-run restart); the rest
ship as guidance rows. The runner is onboarding-scoped: it is offered by
the journey and by its own verb, never hooked into `deploy up`, and every
Run is create-if-not-exists so re-running on a settled stack converges
nothing. The checklist row judges only the automatable steps.

## Sign-off: the outro

The registry's guidance steps (`auth-portal`, `calendar-check`,
`smtp-proof`…) are distinct checks. They are work that belongs to the domus instance administrator, according to their instance's needs.

The `how-to/sign-off-the-stack` page links to common next steps and hints to ensure non-automatable steps don't get in the way of a functioning instance.

## Adding a stage

1. Add the row to the table in `internal/onboard/onboard.go` and its
   checker.
2. To make it part of the journey, register the action in
   `stageRunner.actions()` (`internal/cli/onboard.go`); the sequencer
   never changes.
3. Write its question in `stageAsk` (`internal/app/walk.go`) — unlisted
   stages stay offerable but read like a database field.
4. `--stage`/`--from` derive from `onboard.Order()`; hardcoding the list
   anywhere else is drift.
