# Onboarding Architecture

`domus onboard` walks the user to a working domus setup across their envs,
from an empty folder or mid-onboarding. It is idempotent: progress is
derived from artifacts — files, the vault, live probes — never a state
file. Verdicts: `done | missing | blocked | unverified` (zero value).

## The three surfaces

| Surface | Mechanism | Where |
| --- | --- | --- |
| **Wizard** — multi-field forms | huh via `internal/forms`, driven from `internal/cli` | `domus init`, `domus config set` |
| **Walk** — sequence of confirmations | one `Confirm` per open row, same `forms.Session` (`internal/app/walk.go` choreography, `internal/cli/adapter.go` asks) | `domus onboard` only |
| **Verb** — single-shot command | flags, `--yes`/`--force`, risk gates (`ConfirmYesNo`/`ConfirmText`) | everything else |

Wizards and walk questions share one mechanism, so a question can never
look two ways. Offers default to **no**: EOF must decline, never run a
stage.

Rules that keep the surfaces from diverging:

1. **Every stage has a plain verb.** The row's hint command is the scripted
   path; the walk conducts, never owns.
2. **Performers, not copies.** Each verb's body — wiring, risk gate,
   rendering — lives in one function in `internal/app`. Cobra is flags +
   the app call; the walk is stage actions over the same app functions. A
   gate exists in both surfaces or neither.
3. **`--yes` accepts offers, never gates.** Protected environments and
   plaintext-exposure prompts always ask; editors open only for humans.
4. **Capabilities come from one map.** `app.StageActions`
   (`map[onboard.ID]StageAction`): offered iff registered. `--skip-deploy`
   just leaves the entry out. Unregistered stages (`config`) are still
   *reported*, never pretended to run.

## Layering

Arrows point down; depguard enforces the laws.

```text
cmd/domus             main + signal context
internal/cli          human edge: cobra adapters, the terminal UI
                      implementation (adapter.go), huh wizards, user-config
                      self-management
internal/app          WORKFLOWS: performers, the walk, risk policy, service
                      composition — headless, front-end agnostic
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
   (+ `app.WalkUI` for the guided walk) — confirmations answer from the
   wire, `Show*` methods serialize typed domain results.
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

The **bootstrap** stage is the first-startup step registry
(`internal/deploy/bootstrap.go`, `domus deploy bootstrap`). Mechanically
convergeable steps carry `Done`+`Run` and are automatable (LLDAP seed,
Immich admin signup, restic init, Seafile first-run restart); the rest
ship as guidance rows. The runner is onboarding-scoped: it is offered by
the walk and by its own verb, never hooked into `deploy up`, and every
Run is create-if-not-exists so re-running on a settled stack converges
nothing.

## Adding a stage

1. Add the row to the table in `internal/onboard/onboard.go` and its
   checker.
2. To make it walkable, register the action in `stageRunner.actions()`
   (`internal/cli/onboard.go`); the sequencer never changes.
3. Write its question in `stageAsk` (`internal/app/walk.go`) — unlisted
   stages stay walkable but read like a database field.
4. `--stage`/`--from` derive from `onboard.Order()`; hardcoding the list
   anywhere else is drift.
