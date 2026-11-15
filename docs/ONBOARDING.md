# Onboarding Architecture

`domus onboard` walks an empty directory to a running, usable stack. The
design has one spine and three interaction surfaces; this document is the
contract that keeps them from blurring.

## The spine: derived state, never recorded state

Progress is **derived** from artifacts — files, `project.yaml`, the vault,
live probes — by `internal/onboard` (the stage model in `onboard.go`, the
walk in `sequence.go`). Nothing about onboarding is written to a state
file: the same honest answer holds in any clone, at any interruption point
and under any binary, and "start over" is just re-running the idempotent
command a row hints at.

Verdicts are `done | missing | blocked | unverified`, and `unverified` is
the zero value on purpose: a probe that cannot run yields "no verdict",
never a silent pass, a silent failure, or an error. The checklist renders
on every exit path of every surface — `domus status`, the walk's map and
receipt, and the tails of `init`, `deploy setup` and friends all show the
same rows because `renderChecklist` in `internal/cli` is the only place
onboarding semantics meet styling.

## The three surfaces, and where each may appear

| Surface | Mechanism | Where allowed |
| --- | --- | --- |
| **Interview** — many fields, forms | huh via `internal/wizard` | `domus init`, `domus config set` |
| **Walk** — a sequence of confirmations | `ui.Renderer.Choose` line prompts, driven by `onboard.Sequence` | `domus onboard` only |
| **Verbs** — single-shot commands | flags, `--yes`/`--force`, exit codes | everything else |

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

```
internal/env        vault schema (requirements table + audit), loader, age helpers
internal/onboard    the onboarding domain: derived stage model + sequencer (no ui)
internal/wizard     the project.yaml interview (no deploy/secrets onboarding knowledge)
internal/deploy     deployment services + the first-startup step registry (guidance Phase 0)
internal/secrets    SOPS service (edit stays the only writer path)
internal/cli        cobra adapters, performers, renderers — presentation, wiring, no domain policy
internal/ui         the renderer vocabulary: Table, Checklist, Choose, wizard styling
```

Enforced by `depguard` (`.golangci.yml`): services are presentation-free;
`internal/env` is the base layer and imports no onboarding, deploy or
secrets packages; `internal/onboard` and `internal/wizard` never touch
`internal/cli` presentation.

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
3. The flag vocabulary (`--stage`, `--from`) and help derive from
   `Order()`; hardcoding the list anywhere else is drift.
