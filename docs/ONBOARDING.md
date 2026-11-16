# Onboarding Architecture

`domus onboard` takes guides the user towards a fully functional domus cloud setup.
It can be run from an empty folder or after a partial onboarding, and designed to be idempotent.

## Detecting state

Progress is derived from artifacts such as files, the secret vault,
and live probes. Nothing about onboarding is written to a state
file.

Verdicts are `done | missing | blocked | unverified`, with `unverified` as the zero value.

## The three surfaces, and where each may appear

| Surface | Mechanism | Where allowed |
| --- | --- | --- |
| **Interview** — many fields, forms | huh via `internal/forms`, driven from `internal/cli` | `domus init`, `domus config set` |
| **Walk** — a sequence of confirmations | huh via `internal/forms` too: one `Confirm` per open row, driven by `internal/cli/onboard_sequence.go` | `domus onboard` only |
| **Verbs** — single-shot commands | flags, `--yes`/`--force`, exit codes, and the line-based risk gates (`ConfirmYesNo`/`ConfirmText`) | everything else |

Interviews and walk questions are one mechanism on purpose: `domus onboard`
asks through the same `forms.Session`, the same palette, and the same
accessible line prompts `domus init` uses, so a question can never look or
behave two ways. An offer defaults to **no**: huh's line prompt answers an
EOF with the field's default, and a dead terminal must never run a stage.
The risk gates stay line reads for the same reason — EOF must decline, not
hang or approve, in scripts and CI, and `--force` has to skip them without
a terminal.

Rules that keep them from diverging:

1. **Every stage has a plain verb.** The scripted path of each row is the
   command its hint advertises (`domus env generate`, `domus deploy setup
   -e X`, …). The walk is a conductor, never the only way.
2. **Performers, not copies.** Each verb's body — service wiring, risk
   gate, rendering — lives in exactly one `perform*` function in
   `internal/cli`. The cobra command is flags + perform; the walk's
   `Runner` map entry is paths + perform. A gate can never exist in one
   surface but not the other.
3. **`--yes` accepts offers, never gates.** Walk confirmations and risk
   gates are different confirmations: a protected environment and any
   plaintext-exposure prompt always ask explicitly, under `--yes`
   included. Editors open only when a human asked for it.
4. **The sequencer knows capabilities only from its map.**
   `onboard.Runner` is `map[ID]StageFunc`: a stage is offered iff the CLI
   registered an action for it. `--skip-deploy` means "leave the
   deploy-side entry out", not a policy inside the walker. Unregistered
   (or unwalkable, like `config`) stages are still *reported* by the
   checklist — the walk just never pretends to run them.

## Layering

Two laws, one direction: arrows point down, and depguard says so.

```text
internal/cli        the human edge: cobra adapters, performers, renderers, and the
                    interviews (init_interview.go, config_interview.go)
internal/ui         the renderer vocabulary — reachable from the CLI edge only
internal/forms      huh session machinery — reachable from the CLI edge only
internal/onboard    the onboarding domain: derived stage model + sequencer
internal/deploy secrets render backup provision     the services
─────────────────────────────────────────────────────────────────────────
internal/project    what a project IS: location (marker, paths, discovery) and
                    source-of-truth authoring (spec, defaults, profiles)
internal/env        the vault vocabulary: Secrets schema, requirements table, audit
internal/config     the file schemas and stores (project.yaml loader, user config)
internal/compose file command console state assets   the seams
```

- **presentation-at-the-edge**: `ui`, `forms` and `charm.land/huh` may be
  imported only by `internal/cli` (and the terminal hosts in `cmd/`,
  `magefiles/`). Interviews used to live inside domain packages —
  `config/wizard.go` dragged huh's engine into every service's transitive
  dependency graph through the config import — and this law is what stops
  that ever being merely a style preference again.
- **domain-floor**: the bottom block describes things and imports nothing
  from above it — no services, no onboarding, no CLI, no presentation.
  (Most violations here are also import cycles; Go itself refuses, and the
  law catches the rest.)

`internal/onboard` imports the floor directly (env, project, config,
compose) and reaches the deploy step registry and deployment listing
through the neutral `StepsProbe`/`PsProbe` seams, wired by the CLI. That
one is a *convention* (it keeps the model fake-able and the resolver
constructible without service plumbing), not a law — the resolver already
builds a render service directly where the dependency is honest.

The first-startup **bootstrap stage** is deliberately a guidance table
today (`domus deploy bootstrap`, Phase 0): the registry in
`internal/deploy/bootstrap.go` carries the ordered, accurate human
checklist, and automation lands per step by implementing `Done`+`Run` and
flipping `Auto` in the same change — the walk registers a bootstrap action
only once runners exist, never before.

## Adding a stage

1. Add the row to the table in `internal/onboard/onboard.go` (order,
   scope, hint, upstreams) and its checker.
2. If the walk should run it, register the action in `stageRunner.runner`
   in `internal/cli/onboard.go` — that single registration is the whole
   capability story; the sequencer never changes.
3. Write its question in `stageAsk` (`internal/cli/onboard_sequence.go`):
   the sentence the walk asks and one line on what saying yes does. An
   unlisted stage is still walkable — it falls back to its row label and
   the completing command — but it reads like a database field until
   someone writes the prose.
4. The flag vocabulary (`--stage`, `--from`) and help derive from
   `Order()`; hardcoding the list anywhere else is drift.
