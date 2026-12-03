# Domus

A complete, self-hosted family cloud: communication, photos, calendar, files,
finance, and backup. Built on open-source software, deployed as a single Docker
Compose stack on one machine, either a rented VPS or a box you own at home.

> **Documentation split.** _Using_ Domus (setup guides, operations, references,
> explanations) lives at **[domuscloud.cc/docs](https://domuscloud.cc/docs)**.
> Everything in this repo, README and `docs/` included, is about **building and
> changing the code**: the CLI, the templates, and the tooling around them.

## What This Is

This repository builds the `domus` CLI, which is also the tool you operate a
deployment with. It renders a per-project deploy tree from `project.yaml`,
deploys locally or over SSH, and covers day-2 operations (secrets, backups,
restores, provisioning). The stack it deploys:

- **Caddy**: edge TLS (HTTP-01 on VPS, deSEC DNS-01 on homelab) and per-subdomain routing
- **Authelia + LLDAP**: SSO portal, TOTP 2FA, OIDC provider; LDAP user directory
- **Apps**: Radicale (calendar/contacts), Immich (photos), Seafile (files),
  AFFiNE (wiki), Firefly III (finance), KitchenOwl (shopping)
- **Shared stores**: VectorChord Postgres, Valkey cache, MariaDB (Seafile only)
- **Restic**: scheduled encrypted backups to Backblaze B2, plus a local copy on homelab
- **OTel stack**: Collector, Prometheus, Tempo, Loki, Grafana, started on demand

`external_services` entries in `project.yaml` route self-managed stacks that
live in their own repositories through the edge, over a shared
`<project-slug>-edge` Docker network. Those services keep their own auth; Domus
never puts them behind Authelia.

## Architecture

Caddy terminates TLS and routes each subdomain through Authelia (forward auth),
which authenticates against LLDAP's directory. Apps share a VectorChord-enabled
Postgres instance and a Valkey cache, with MariaDB dedicated to Seafile. Restic
snapshots all volumes to Backblaze B2; homelab mirrors them to a local disk too.

```mermaid
flowchart TD
    Users(["📱💻 Family devices<br/>browsers · mobile apps · CalDAV/CardDAV clients"])

    subgraph Edge["Edge"]
        Caddy["Caddy<br/>TLS · per-subdomain virtual hosts"]
    end

    subgraph Access["Identity & Access"]
        Authelia["Authelia<br/>SSO portal · TOTP 2FA · OIDC provider"]
        LLDAP["LLDAP<br/>LDAP user directory"]
    end

    subgraph Apps["Applications"]
        Radicale["Radicale<br/>calendar + contacts"]
        Immich["Immich<br/>photos + ML worker"]
        Seafile["Seafile<br/>file sync"]
        AFFiNE["AFFiNE<br/>wiki"]
        Firefly["Firefly III<br/>finance"]
        KitchenOwl["KitchenOwl<br/>shopping lists"]
    end

    subgraph External["External stacks<br/>(own compose · shared <slug>-edge net)"]
        SelfManaged["Self-managed app<br/>your stack, own auth"]
    end

    subgraph Data["Data Stores"]
        Postgres[("PostgreSQL<br/>VectorChord")]
        Valkey[("Valkey<br/>cache / queues")]
        MariaDB[("MariaDB<br/>Seafile only")]
    end

    subgraph Backup["Backup"]
        Restic["Restic scheduler<br/>daily encrypted snapshots"]
        B2[("Backblaze B2")]
    end

    Users -->|"HTTPS 443"| Caddy
    Caddy -.->|"forward_auth"| Authelia
    Caddy ==>|"authenticated"| Radicale & Immich & Seafile & AFFiNE & Firefly & KitchenOwl
    Caddy -->|"own hostname · no SSO"| SelfManaged

    Authelia -->|"LDAP lookup"| LLDAP
    Authelia -.->|"OIDC SSO"| Immich & Seafile & AFFiNE & KitchenOwl
    Authelia -.->|"Remote-Email header"| Firefly
    Authelia -.->|"basic auth (CalDAV/CardDAV)"| Radicale

    Authelia & LLDAP & Immich & AFFiNE & Firefly & KitchenOwl --> Postgres
    Seafile --> MariaDB
    Immich & Seafile & AFFiNE & Firefly --> Valkey

    Restic -->|"rest: b2"| B2
    Restic ~~~ Data
    Restic ~~~ Apps
```

The site covers the deeper models: the homelab DNS-01 / LAN / WireGuard design,
the request lifecycle, and the observability plumbing
([domuscloud.cc/docs/explanation/architecture](https://domuscloud.cc/docs/explanation/architecture/)).

## Development Setup

### Prerequisites

- Go 1.27+
- Docker & Docker Compose
- [Mage](https://magefile.org/) (development task runner,
  `go install github.com/magefile/mage@v1.17.2`)
- The dev tools (shellcheck, yamllint, ansible-lint, golangci-lint, svu,
  GoReleaser, restic, Node.js for Prettier and the Playwright e2e suite) are
  pinned two equivalent, CI-guarded ways; pick one:
  - **DevContainer**: open the repo in VS Code / Codespaces, everything preinstalled.
  - **mise**: `MISE_ENV=dev mise install` with the repo's opt-in `mise.dev.toml`
    (the _development_ mise, not a project manifest; see [CONTRIBUTING.md](CONTRIBUTING.md)).

### Build and Install the CLI

```bash
go build ./cmd/domus           # or install as a tool:
go install github.com/dazedword/domus/cmd/domus@latest
```

The module path is all lowercase (`dazedword`) even though the repository is
`DazEdword`. Go module paths are case-sensitive, so copy the command above
rather than retyping the name from the address bar.

Release binaries embed the **distribution payload** (the templates under
`internal/assets/templates/` and the static deploy files under
`internal/assets/static/`), so an end user's project is only `project.yaml`
plus the `deploy/` tree the CLI renders. Changing a template or a payload file
changes what every future `domus env generate` writes; the mapping lives in
`internal/assets/templates/manifest.yaml`.

### Verifying a Release

Releases sign their checksum file with keyless
[Sigstore](https://www.sigstore.dev/), so you can prove the archives came from
this repository's release workflow before installing one. For the latest
release:

```bash
# resolve the newest release tag from its redirect target
VER=$(curl -fsSI -o /dev/null -w '%{redirect_url}' \
  https://github.com/DazEdword/domus/releases/latest | sed 's|.*/v||')
BASE=https://github.com/DazEdword/domus/releases/download/v${VER}

curl -fsSL -o domus_${VER}_checksums.txt ${BASE}/domus_${VER}_checksums.txt
curl -fsSL -o domus_${VER}_checksums.txt.sigstore.json ${BASE}/domus_${VER}_checksums.txt.sigstore.json

cosign verify-blob \
  --bundle domus_${VER}_checksums.txt.sigstore.json \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity "https://github.com/DazEdword/domus/.github/workflows/release.yml@refs/tags/v${VER}" \
  domus_${VER}_checksums.txt

sha256sum --check --ignore-missing domus_${VER}_checksums.txt
```

The identity pins the exact tag: the release pipeline tags `main` only after
the CI gates pass, and that tag push triggers the signing run, so a signature
is cryptographically tied to one version. A `go install` build needs neither
step: Go verifies every module against the public checksum database.

### Day-to-Day Tasks

```bash
mage -l                # list all targets
mage format:run        # format Go, YAML, Markdown (Prettier)
mage lint:all          # golangci-lint, shellcheck, yamllint, ansible-lint
mage test:unit         # unit tests
mage demo:bootstrap    # seed the ephemeral dev instance (what CI e2e runs)
mage demo:up           # deploy + first-startup seed + readiness gate
mage test:e2e          # Playwright suite against the demo stack
```

[tests/e2e/README.md](tests/e2e/README.md) covers the suite and its CI memory
budget.

## The domus CLI

`domus <cmd> --help` documents each command, flags and behavior included; the
CLI is its own reference. The groups:

| Command group                          | What it covers                                                                                                           |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `domus init`                           | interactive wizard → `project.yaml` (the source of truth)                                                                |
| `domus env`                            | `list` / `get` / `activate` / `generate [--check]`                                                                       |
| `domus config`                         | optional user config file: `init` / `set` / `edit` / `remove`                                                            |
| `domus deploy`                         | `up` / `down` / `restart` / `destroy` / `setup` / `bootstrap` / `ps` / `health` / `logs` / `shell` / `validate` / `otel` |
| `domus secrets`                        | SOPS vaults: `edit` / `encrypt` / `decrypt` / `check`                                                                    |
| `domus backup` / `domus restore`       | restic runs, snapshots, restores, `restore verify`                                                                       |
| `domus provision`                      | Ansible playbooks: `vps` / `homelab` (`--bootstrap`)                                                                     |
| `domus control`                        | control-node toolchain: `check` / `install` / `uninstall`                                                                |
| `domus onboard` / `status` / `upgrade` | guided setup walk, derived report, payload re-sync                                                                       |

These behaviors are enforced in code:

- **Config layering**: precedence is flag, then `DOMUS_*` env, then
  `$XDG_CONFIG_HOME/domus/config.yaml`, then the default. Variables owned by
  other tools (`SOPS_AGE_KEY_FILE`, `EDITOR`, `NO_COLOR`, `XDG_CONFIG_HOME`) are
  read directly, never namespaced.
- **Protected environments** (`prod`, `homelab`): destructive or disruptive
  verbs confirm first; `--force` (`-y`) skips the prompt in automation.
- **Generated `deploy/` tree**: `env generate` renders it from `project.yaml`,
  drift fails CI (`--check --all`), and `domus upgrade` re-syncs managed files
  against the running binary, keeping `.domus/state.json` as the conflict
  baseline.
- **Timezone policy**: `internal/config` defaults `timezone` to `Etc/UTC` and
  falls `app_timezone` back to it, so a generated compose file can never render
  an empty `TZ=`. Infrastructure containers get `timezone` (log timestamps
  only), databases get no `TZ` (always UTC), and user-facing apps plus their
  schedulers get `app_timezone`. Don't add `TZ=<local>` to a new service by
  default.

## Repository Layout

- `cmd/domus`: entry point
- `internal/cli`, `internal/app`, `internal/ui`: cobra wiring, headless
  workflows, and terminal presentation (layering laws in
  [docs/ONBOARDING.md](docs/ONBOARDING.md))
- `internal/…`: domain packages (project, config, env, deploy, backup, compose,
  provision, secrets, onboard, control, forms)
- `internal/assets/`: the distribution payload embedded into release binaries
- `magefiles/`: development task runner
- `project.sample.yaml`: sanitized manifest, used to seed new instances and as
  the drift-test fixture
- `docs/`: developer-facing documentation ([index](docs/README.md))

Full detail: [docs/STRUCTURE.md](docs/STRUCTURE.md).

## Contributing

Contributions welcome. See [CONTRIBUTING.md](CONTRIBUTING.md), including the
documentation policy (user-facing docs are PR'd to the website repo, not here).
Changelogs live with the
[GitHub Releases](https://github.com/DazEdword/domus/releases).

## License

GPL-3.0. See [LICENSE](LICENSE).
