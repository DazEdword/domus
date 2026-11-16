# Onboarding Architecture

`domus onboard` walks the user to a working domus setup across their envs,
from an empty folder or mid-onboarding. It is idempotent: progress is
derived from artifacts — files, the vault, live probes — never a state
file. Verdicts: `done | missing | blocked | unverified` (zero value).

## The three surfaces

| Surface | Mechanism | Where |
| --- | --- | --- |
| **Interview** — multi-field forms | huh via `internal/forms`, driven from `internal/cli` | `domus init`, `domus config set` |
| **Walk** — sequence of confirmations | one `Confirm` per open row, same `forms.Session` (`onboard_sequence.go`) | `domus onboard` only |
| **Verb** — single-shot command | flags, `--yes`/`--force`, risk gates (`ConfirmYesNo`/`ConfirmText`) | everything else |

Interviews and walk questions share one mechanism, so a question can never
look two ways. Offers default to **no**: EOF must decline, never run a
stage.

Rules that keep the surfaces from diverging:

1. **Every stage has a plain verb.** The row's hint command is the scripted
   path; the walk conducts, never owns.
2. **Performers, not copies.** Each verb's body — wiring, risk gate,
   rendering — lives in one `perform*` function in `internal/cli`. Cobra
   is flags + perform; the walk is paths + perform. A gate exists in both
   surfaces or neither.
3. **`--yes` accepts offers, never gates.** Protected environments and
   plaintext-exposure prompts always ask; editors open only for humans.
4. **Capabilities come from one map.** `stageActions`
   (`map[onboard.ID]stageAction`): offered iff registered. `--skip-deploy`
   just leaves the entry out. Unregistered stages (`config`, `bootstrap`)
   are still *reported*, never pretended to run.

## Layering

Arrows point down; depguard enforces two laws.

```text
internal/cli        human edge: cobra adapters, performers, interviews, the walk
internal/ui         renderer vocabulary          ─┐ CLI edge only
internal/forms      huh session machinery        ─┘
internal/onboard    derived stage model
internal/deploy secrets render backup provision  services
─────────────────────────────────────────────────────────────
internal/project    env    config    compose file command console state assets
```

- **presentation-at-the-edge**: `ui`, `forms`, `charm.land/huh` are
  importable only by `internal/cli` (plus `cmd/`, `magefiles/` hosts), so
  domain packages can never drag huh into every service's graph again.
- **domain-floor**: the bottom block describes things, imports nothing
  from above it.

`internal/onboard` imports the floor directly; deploy is reached through
the `StepsProbe`/`PsProbe` seams wired by the CLI (a convention, not a
law — the resolver builds a render service directly where honest).

The **bootstrap** stage is a guidance table (`internal/deploy/bootstrap.go`,
`domus deploy bootstrap`); automation lands per step by implementing
`Done`+`Run` and flipping `Auto`.

## Adding a stage

1. Add the row to the table in `internal/onboard/onboard.go` and its
   checker.
2. To make it walkable, register the action in `stageRunner.actions()`;
   the sequencer never changes.
3. Write its question in `stageAsk` (`onboard_sequence.go`) — unlisted
   stages stay walkable but read like a database field.
4. `--stage`/`--from` derive from `onboard.Order()`; hardcoding the list
   anywhere else is drift.
