# Domus - Your Private Google Replacement

A complete, self-hosted solution for family communication, photo storage, calendar management, and file backup. Built on open-source software and deployed on a single machine — an affordable VPS or a box you own at home.

## Features

### Core Services

- **📅 Radicale** - Calendar & Contacts (CalDAV/CardDAV)
  - Sync across all devices
  - Organize family events
  - Birthday reminders and more

- **📸 Immich** - Photo Management
  - Automatic photo/video upload
  - Advanced search and recognition
  - Organize by albums, dates, locations
  - Mobile app support

- **💾 Seafile** - File Storage & Sync
  - Dropbox-like file synchronization
  - Team/family libraries
  - Version control
  - Desktop and mobile apps

- **📝 AFFiNE** - Wiki & Knowledge Base
  - Docs, kanban boards, and whiteboards
  - Collaborative editing
  - OIDC single sign-on via Authelia
  - Desktop and mobile apps

- **💰 Firefly III** - Personal Finance Manager
  - Track income, expenses, and budgets
  - Multi-account support
  - Automated transaction rules
  - Web interface

- **🛒 KitchenOwl** - Shopping List & Meal Planner
  - Shared family shopping lists, meal plans, pantry
  - Live sync (WebSocket) for all devices
  - OIDC single sign-on via Authelia (web + mobile)
  - Web, iOS, Android apps

- **👥 LLDAP** - Lightweight LDAP Directory
  - Centralized user management
  - Web UI for user/admin operations
  - Bootstrap users from JSON configs
  - Integrates with Authelia for SSO

- **🔐 Authelia** - Centralized Authentication
  - Single sign-on for all services
  - TOTP 2FA for enhanced security
  - User/group management
  - Password policies

- **🔄 Caddy** - Reverse Proxy & SSL
  - Automatic HTTPS via Let's Encrypt
  - Load balancing
  - Access control
  - Automatic certificate renewal

- **🛡️ Restic** - Automated Backups
  - Daily encrypted backups to Backblaze B2 (plus a local copy on a mounted disk in homelab)
  - Automatic retention policies
  - Point-in-time recovery
  - Minimal bandwidth usage

> **Want to add your own app?** Beyond these bundled services, Domus can expose any other
> self-managed stack you run — a Caddy edge that routes a hostname to a container on a shared
> Docker network, with that stack keeping its own repo, database, secrets, and auth. See
> [External services](#external-services-edge-hosted-out-of-stack).

## Architecture

Everything runs as Docker Compose services on a single machine — a VPS or a
homelab box. Caddy terminates TLS and
routes each subdomain through Authelia (forward auth), which authenticates against
LLDAP's directory. Apps share a VectorChord-enabled Postgres instance and a Valkey cache, with
MariaDB dedicated to Seafile. Restic snapshots all volumes to Backblaze B2
(homelab additionally mirrors them to a local disk).

### Components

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

### DNS-01 & LAN / remote access (homelab model)

In the homelab model, Caddy runs as `caddy-desec`, which completes Let's Encrypt **DNS-01** challenges through the
deSEC API instead of exposing ports (the VPS `prod` model uses plain Caddy with
**HTTP-01**: DNS points at the public IP, ports 80/443 carry the traffic).
That frees the public DNS records to point straight at a
**private LAN IP**: a router's DNS/DHCP resolves every `*.homelab.example.net` name to the host
locally, so on the LAN all services work by real hostname with valid wildcard certs and no
hairpin NAT. Off-LAN devices open a WireGuard tunnel and become "just another LAN client" — the
exact same names resolve to the same private IPs, so remote access is secure without any public
ingress. Every HTTPS request, local or remote, still funnels through Caddy's `forward_auth` to
the Authelia portal (backed by LLDAP) for SSO / TOTP before the app is reached.

```mermaid
flowchart TD
    LAN(["📱💻 Devices on the LAN"])
    REM(["🌍 Devices off-LAN"])

    subgraph Public["Public DNS · deSEC"]
        DESEC["deSEC zone<br/>A/AAAA *.homelab.example.net → 192.168.1.10<br/>TXT _acme-challenge via caddy-desec"]
        LE["Let's Encrypt<br/>DNS-01 validation"]
    end

    subgraph Router["Router network services"]
        RDNS["Router DNS + DHCP option 6<br/>homelab.example.net → 192.168.1.10<br/>for every LAN client"]
        WG["WireGuard<br/>tunnels off-LAN devices in<br/>same names · same private IPs"]
    end

    subgraph Home["Homelab @ 192.168.1.10"]
        Caddy["Caddy (caddy-desec)<br/>TLS · per-subdomain virtual hosts"]
        Authelia["Authelia portal<br/>auth.homelab.example.net<br/>SSO · TOTP 2FA"]
        LLDAP["LLDAP<br/>LDAP user directory"]
        Apps["Radicale · Immich · Seafile · AFFiNE · Firefly III · KitchenOwl"]
    end

    LAN -.->|"DNS query"| RDNS
    REM ==>|"tunnel home"| WG
    WG -.->|"now a LAN client"| RDNS
    RDNS ==>|"resolves to private IP"| Caddy

    DESEC -.->|"TXT + A records"| LE
    LE ==>|"wildcard cert"| Caddy

    Caddy -.->|"forward_auth"| Authelia
    Authelia -->|"LDAP lookup"| LLDAP
    Authelia -.->|"Remote-* headers · OIDC"| Apps
    Caddy ==>|"authenticated"| Apps
```

### External services (edge-hosted, out-of-stack)

Some services run _outside_ this compose project — deployed and operated from
their own repository, with their own stack, database, and secrets. The cloud
contributes only the **edge** for them: a Caddy site block that terminates TLS
and reverse-proxies to the service's container over a shared external Docker
network. Declare them per environment in `project.yaml`:

```yaml
external_services:
  my-app:
    subdomain: app # becomes app.<domain>
    upstream: my-app-nginx:8080 # resolvable over the edge network
    description: ... # optional; rendered in the Caddyfile comment
```

Rules and semantics:

- **Presence = exposed.** An entry renders redirect + site blocks; deleting it
  removes the hostname. There is deliberately no `enabled` flag and no auth
  knob — the edge does nothing beyond routing, and half-declared entries fail
  at config load (subdomain/upstream required, no collision with managed
  services).
- **Never behind Authelia.** External services own their own auth. No Authelia
  route, LLDAP user/group, or OIDC client is ever added for them; Authelia's
  `access_control` is an explicit domain allowlist, so an absent hostname is
  structurally outside SSO's reach.
- **Shared edge network, name derived from the project slug**
  (`<project-slug>-edge` — slug `familycloud` gives `familycloud-edge`). Environments that declare
  external services make their Caddy join it (per-env compose overlays — an
  environment with none never sees the network); the external stack joins the
  same network from its own compose project and publishes no host ports.
  Create it once per host — deliberately manual, not scripted; compose fails
  loudly when it is missing. Two cloud projects on one host get two networks:
  no collision, no cross-talk.
- **Everything else is the stack's business** — rate limiting, basic auth,
  static file serving live in the external service's own edge container, never
  in the cloud Caddyfile.
- Until the stack is up, the edge answers `502` for that hostname only; no
  other service is affected.

**What this looks like in practice:** a stack that lives in its own repo declares one
`external_services` entry per environment; on deploy, `domus` renders a Caddy site block for
`<subdomain>.<domain>` that reverse-proxies to that stack's container over the shared edge
network. The app owns its auth end to end — a native mobile client that can never complete a
portal-based `forward_auth` is the canonical case, but any service with its own login works.
Reach follows each environment's network model: WireGuard/LAN-only structurally in homelab/dev
(private-IP DNS, no port forwards), internet-exposed in prod. Nothing in this project deploys,
backups, or secrets the external stack — those stay in its own repository.

### Request lifecycle

```mermaid
sequenceDiagram
    autonumber
    participant U as User browser
    participant C as Caddy
    participant A as Authelia
    participant L as LLDAP
    participant S as Service (e.g. Immich)

    U->>C: https://photos.example.com
    C->>A: forward_auth (subrequest)
    alt no session
        A-->>U: redirect to auth portal
        U->>A: credentials + TOTP
        A->>L: LDAP bind / group check
        L-->>A: user verified
        A-->>U: session cookie, back to service
    end
    C->>S: reverse_proxy (original request)
    S-->>U: app content
```

### Observability

```mermaid
flowchart LR
    subgraph Producers["Instrumented services"]
        Apps["Caddy · Authelia · Immich · Seafile · AFFiNE · cAdvisor"]
    end

    Apps -->|"OTLP gRPC :4317"| Collector["OTel Collector"]
    Collector --> Metrics["Prometheus"]
    Collector --> Traces["Tempo"]
    Collector --> Logs["Loki"]
    Alloy["Alloy<br/>(docker logs)"] --> Logs
    Metrics & Traces & Logs --> Grafana["Grafana"]
```

## Requirements

### Hardware

- **Minimum**: 2GB RAM, 2 CPU cores, 50GB storage
- **Recommended**: 4GB RAM, 2 CPU cores, 100GB storage
- Hosting: a single $10-15/month VPS, **or** any Linux box you own at home
  (homelab profile — deSEC DNS-01 means it needs no public IP or open ports)

### Software

- Ubuntu 24.04+
- Docker & Docker Compose
- Git (for deployment)
- Go 1.27+ (to build the `domus` CLI and run Mage dev tasks)
- [domus CLI](#installing-the-cli) (operations: deploy, backup, restore, secrets, provisioning)
- [Mage](https://magefile.org/) (development task runner only, `go install github.com/magefile/mage@v1.17.2`)
- [restic](https://restic.net/) (backup management, `brew install restic` or `sudo apt install restic`)
- [mise](https://mise.jdx.dev) + [`domus control install`](#preparing-the-control-node) — the
  operation tools themselves (SOPS, age, ansible-core) are **pinned per project** in the
  generated `mise.toml`; the CLI installs them, version-matched, never via loose
  package-manager channels
- [shellcheck](https://github.com/koalaman/shellcheck) (shell script linting, `brew install shellcheck`)
- [yamllint](https://github.com/adrienverge/yamllint) (YAML linting, `brew install yamllint`)
- [ansible-lint](https://github.com/ansible/ansible-lint) (Ansible linting, `pipx install ansible-lint`)
- [svu](https://github.com/caarlos0/svu) (semantic versioning, `go install github.com/caarlos0/svu/v3@v3.4.1`)
- [GoReleaser](https://goreleaser.com/) (release automation, `brew install goreleaser`)
- [golangci-lint](https://golangci-lint.run/) (Go linting, `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest`)
- [Prettier](https://prettier.io/) (YAML formatting, via `npx prettier` — requires Node.js)

> **Contributing to domus itself?** These dev tools are pinned two equivalent,
> CI-guarded ways: open the **DevContainer**, or run `MISE_ENV=dev mise install`
> with the repo's opt-in `mise.dev.toml` (the *development* mise — never a
> project manifest; see [CONTRIBUTING.md](CONTRIBUTING.md)).

### External Services

- Domain name (with DNS) — on [deSEC](https://desec.io/) for the homelab profile's
  DNS-01 issuance; any provider works for prod
- Backblaze B2 account (~$0.50-5/month for backups)
- SMTP credentials (Gmail, Mailgun, etc.)

## Installing the CLI

All operational commands (deploy, backup, restore, secrets, provisioning) run
through the `domus` CLI. Install a release binary from
[GitHub Releases](https://github.com/DazEdword/domus/releases), or
build from source:

```bash
go install github.com/dazedword/domus/cmd/domus@latest
```

The module path is all lowercase (`dazedword`) even though the repository is
`DazEdword`. Go module paths are case-sensitive, so copy the command above
rather than retyping the name from the address bar.

The CLI locates the project by searching upward from the current directory for
`project.yaml` (the source of truth); override per invocation with `--dir` or
`DOMUS_DIR`. Release binaries embed the project payload — the templates and
static deploy files every project is generated from — so a self-hosted
checkout is just `project.yaml` plus the `deploy/` tree the CLI renders
(`domus upgrade` keeps it in step with the binary).

### Verifying a release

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
is cryptographically tied to one version.

`verify-blob` proves who published the checksum file; `sha256sum --check` then
proves your downloads match it. On macOS, `shasum -a 256 -c` substitutes for the
`sha256sum` command. A `go install` build needs neither step: Go verifies every
module against the public checksum database, and a published module version can
never be republished with different code.

Output is styled with lipgloss by default. Use `--plain` (or `DOMUS_PLAIN=1`,
`NO_COLOR`, or piping output) for ANSI-free, script-friendly text.

### Environment variables

Every CLI setting has a flag and an `DOMUS_`-prefixed env var, so
`DOMUS_*` vars are the non-interactive form of the persistent flags. Stable
preferences (`env`, `theme`, `plain`) may also live in
`$XDG_CONFIG_HOME/domus/config.yaml`, the lowest layer (flag > env > config
file > default). The execution-context keys `--dir`/`DOMUS_DIR` and
`--local`/`DOMUS_LOCAL` stop at the env var on
purpose: a globally pinned project root silently re-targets every other
checkout and deadens the per-project memory below, and a stale `local: true`
keeps running remote-targeted deploys against the local Docker context. The user
config is optional — absent means flags and env drive everything — but a
config file that exists and fails to parse is an error, not a silent fallback
to defaults. The active environment has
one extra level: `domus env activate` remembers an environment per checkout
in `workspaces.yaml` beside the config file (see below), which outranks the
global `env:` key and the `dev` default but not an explicit `-e`/`--env` or
`DOMUS_ENV`:

| Env var       | Flag           | Purpose                                              |
| ------------- | -------------- | ---------------------------------------------------- |
| `DOMUS_DIR`   | `--dir`        | domus project root                                   |
| `DOMUS_ENV`   | `-e` / `--env` | target environment                                   |
| `DOMUS_PLAIN` | `--plain`      | ANSI-free output                                     |
| `DOMUS_THEME` | `--theme`      | `light` / `dark` / `auto` styled output              |
| `DOMUS_LOCAL` | `--local`      | force local execution even when `remote_host` is set |

A handful of variables are read **directly** rather than through Viper, on
purpose. They are not domus settings, but shared conventions owned by
other tools or the OS, so binding them to the `DOMUS_` namespace (or a config
file) would be wrong and would fight those tools:

| Env var             | Read by                                 | Why it stays external                                                                                                                                      |
| ------------------- | --------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `SOPS_AGE_KEY_FILE` | secrets service + env loader            | Standard SOPS variable. The external `sops` binary we shell out to reads it too, so the CLI must honor the same name rather than invent an `DOMUS_` alias. |
| `EDITOR` / `VISUAL` | secrets service                         | The universal "which editor?" convention; `sops edit` respects it directly.                                                                                |
| `NO_COLOR`          | UI renderer                             | Cross-tool color spec honored by hundreds of CLIs; plain mode is _also_ available as `DOMUS_PLAIN`.                                                        |
| `XDG_CONFIG_HOME`   | config loading (via `os.UserConfigDir`) | OS-defined location for user config; not ours to namespace.                                                                                                |

The rule of thumb: **domus's own knobs live in Viper (`DOMUS_*`); variables
that belong to SOPS, the terminal, or the OS are read as-is** so the CLI stays
compatible with the tools and conventions around it.

```bash
domus env list                           # list environments (dev, prod, homelab)
domus env get prod                       # show full config for an environment
domus env activate prod                  # remember prod as this project's active env
domus env generate                       # render deploy/ files for the active env from project.yaml
domus env generate --all                 # render every environment
domus env generate --check --all         # CI: fail if generated files drift from project.yaml
domus config init                        # create the optional CLI user config file with documented defaults
domus config set                         # edit every key through a wizard (same flow as domus init)
domus config set theme dark              # ...or change a single key and rewrite the file
domus config edit                        # edit it live ($VISUAL/$EDITOR, validated on save)
domus config remove                      # delete it (asks first; flags/env/defaults then drive everything)
domus deploy up                          # deploy the active environment
domus deploy ps -e dev                   # service status (flag overrides active)
domus deploy logs -e dev                 # follow logs
domus backup run                         # run backup for the active environment
domus secrets edit -e prod               # edit encrypted secrets in place (SOPS + $EDITOR)
domus secrets decrypt -e prod            # print decrypted secrets to stdout
domus control check                      # verify this machine against the project's mise.toml
domus control install                    # realize the pinned toolchain via mise (git/rsync via the OS)
```

Per-project memory lives in `workspaces.yaml`, in the same directory as the
config file actually loaded (an explicit `--config` gets its own workspace
file beside it). One entry per checkout, keyed by absolute project root; two
independent projects sharing one user account never inherit each other's
active environment. The CLI maintains the whole file, and deleting a stale
entry is always safe — it just forgets that workspace. The config file itself
is generated from the CLI's own struct — `domus config init` writes it,
`domus config set` edits it (all keys through a wizard shaped like
`domus init`, or one key with `set <key> <value>`),
`domus config --help` lists every key, and
`domus config edit` opens it in your editor and validates what you saved:

```yaml
# $XDG_CONFIG_HOME/domus/workspaces.yaml
/home/me/work/domus:
  env: homelab
```

`prod` and `homelab` are **protected environments**: destructive or
disruptive commands (`deploy up|down|restart|destroy`, `secrets edit`,
`secrets decrypt`) print the operation details (target, effect) and require
confirmation first. Pass `--force` (`-y`) to skip the prompt in automation.

Development tasks (format, lint, test) remain Mage targets: `mage lint:all`,
`mage test:unit`, `mage format:run`.

## Quick Start

### 1. Get the CLI and a Project Directory

Install `domus` (release binary or `go install` — see **Installing the
CLI** above), then make a directory for your project. The release binary
embeds the whole payload — templates and the static deploy files (Ansible
tree, OTEL configs, entrypoint scripts) — so there is **nothing to clone**:
your project is only the files the CLI generates.

```bash
mkdir -p ~/my-homecloud && cd ~/my-homecloud
```

### 2. Initialize Your Project

```bash
domus init
```

The interactive setup writes `project.yaml` — your source of truth. The
first screen, **Your project**, asks for a human-readable **project name**
(your family sees it; it seeds the auth realm). From it the wizard
generates the **project slug** — the machine name that becomes the
`/opt/<slug>` deploy folder, the docker compose project name, and the
volume prefix. The generated slug is shown prefilled: press Enter to keep
it or type your own. Either way validation is tight: lowercase letters,
digits, hyphens, and underscores, starting with a letter or digit (max 63
characters). A slug you hand-tuned in `project.yaml` survives re-runs —
only slugs that still match their name are re-derived when you rename.

Then comes the foundational question: **where does this live?**

- **homelab** — hardware you own at home. deSEC DNS-01 TLS (no open ports),
  backups to the cloud _plus_ a local copy, one-factor auth (the network is
  yours).
- **vps** — a public server. Let's Encrypt HTTP-01, strict two-factor,
  off-site backups only, tight resource limits.

Pick one; the wizard always generates `dev` alongside it. Then: your domain,
auth realm, admin/TLS emails, timezone, service hostnames, SMTP, expected
users (the family members and their LLDAP identities), and a backup
repository.
Everything else comes from profile presets sized by user count. Ctrl+C
cancels at any point — nothing is written until you approve the review
screen. Re-running `domus init` loads your current `project.yaml` values
into the forms, so an update means reviewing, not re-typing. `--plain`
(or `DOMUS_PLAIN=1`) runs the same wizard as ANSI-free line prompts.
See [docs/ENVIRONMENTS.md](docs/ENVIRONMENTS.md) for the full comparison.

### 3. Generate & Set Up Environments

```bash
domus env generate --all     # render deploy/ from your project.yaml
domus control install        # this machine: pinned sops/age/ansible-core via mise
domus deploy setup -e dev       # age keys + encrypted secrets per env
domus secrets edit -e dev       # fill in DB/OIDC/SMTP secrets (SOPS)
```

`control install` realizes the `mise.toml` generation just wrote — the
version-pinned toolchain every later step shells out to (see
[Preparing the Control Node](#preparing-the-control-node)).
`deploy setup` creates the directory structure and generates secure secrets
for the specified environment (`dev`, `homelab` or `prod` — whatever init
generated for you).

### 4. Deploy

```bash
domus deploy up -e dev
docker compose ps  # Verify all services are running
```

### 5. Access Services

After deployment (may take 2-3 minutes for all services to start):

| Service     | URL                                 | Purpose                                   |
| ----------- | ----------------------------------- | ----------------------------------------- |
| Auth Portal | `https://auth.yourdomain.com`       | Login & 2FA management                    |
| Calendar    | `https://calendar.yourdomain.com`   | Family calendar & events                  |
| Contacts    | `https://contacts.yourdomain.com`   | Phone & email contacts                    |
| Photos      | `https://photos.yourdomain.com`     | Photo storage & management                |
| Drive       | `https://drive.yourdomain.com`      | File storage & sync                       |
| Wiki        | `https://wiki.yourdomain.com`       | Knowledge base & docs                     |
| Accounting  | `https://accounting.yourdomain.com` | Personal finance manager                  |
| Shopping    | `https://shopping.yourdomain.com`   | KitchenOwl shopping lists & meal planning |

Any other hostname you route via `external_services` (e.g. `https://app.yourdomain.com`) is
served by your own stack over the shared `<project-slug>-edge` Docker network — no SSO, no
network setup beyond creating it once per host. Absent upstream = `502` on that
hostname only. See [External services](#external-services-edge-hosted-out-of-stack).

## Configuration

### Source of truth: `project.yaml`

**`project.yaml`** (the instance repo root) is the single source of truth for all
environment-specific values: domains, TLS mode, SMTP, admin emails, image tags,
backup targets, timezone policy, resource/log settings, and remote
host/port/dir. It also marks
a Domus project checkout.

Everything environment-specific under `deploy/` is **generated**: rendered
from `project.yaml` by the templates embedded in the CLI
(`internal/assets/templates/`), or copied verbatim from the same embedded
payload (`internal/assets/static/` — the Ansible tree, OTEL configs,
entrypoint scripts and backup hooks). The mapping lives in
`internal/assets/templates/manifest.yaml`, whose entries now include `copy:`
records for the managed static files. Generated files carry a `GENERATED …
do not edit` header. To change a deployed value:

```bash
# 1. edit project.yaml
domus env generate --all       # 2. regenerate deploy/
git diff                           # 3. review, then commit
```

`domus env generate --check --all` renders in memory and exits non-zero on
drift; it is wired into CI so a hand-edit or an unregenerated file fails the
build. Because the payload ships inside the binary, upgrading the CLI and
upgrading a project are the same act: install the new release, run
`domus upgrade`, and every managed file re-syncs against it — with
`.domus/state.json` recording what was written so your hand edits surface
as conflicts instead of silent overwrites. Secrets never enter templates:
they stay in SOPS (`deploy/env/secrets.<env>.enc.yaml`) and are referenced
by `${VAR}` / `__PLACEHOLDER__` as before.

### Timezone policy

Everything defaults to **UTC**; a local timezone is opt-in and only ever
applied to the application layer — never to the databases.

| `project.yaml` key | Value              | Applies to                                                                                                                            |
| ------------------ | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| `timezone`         | `Etc/UTC`          | `TZ=` on infra containers (caddy, authelia, radicale, lldap, immich-ml, affine, seafile): log timestamps only                         |
| `app_timezone`     | `Europe/Amsterdam` | `TZ=` on user-facing apps and their schedulers (immich-server, firefly-app, firefly-cron, restic-scheduler) and seafile's `TIME_ZONE` |

Rationale:

- Databases (`postgres`, `seafile-db`) run with no `TZ` → timestamps are stored
  and dumped in UTC, so data survives host/timezone changes and DST is a
  non-issue for storage.
- App containers need local time only to _render_ things (photo timelines for
  EXIF-less images, financial day boundaries) and to schedule crons in the
  user's wall-clock terms (backups at 03:00 Amsterdam, DST-safe because the
  scheduler container itself keeps `app_timezone`).
- Infrastructure logs stay UTC so they correlate cleanly in Loki/Grafana
  (dashboards render in the viewer's browser timezone anyway).

Do not add `TZ=<local>` to new services by default; a service joins
`app_timezone` only when a user-visible clock depends on it. `internal/config`
defaults the two keys (`app_timezone` falls back to `timezone`, `timezone` to
`Etc/UTC`), so generated compose files can never render an empty `TZ=`.

### Runtime files

1. **`deploy/docker/docker-compose.yml`** - Service orchestration
2. **`deploy/configs/caddy/Caddyfile`** - Reverse proxy & SSL
3. **`deploy/configs/authelia/configuration.yml`** - Auth & access control
4. **`deploy/env/secrets.<env>.enc.yaml`** - SOPS-encrypted credentials (the only secrets the CLI reads/writes)

For detailed guides, see:

- **[Deployment Guide](docs/DEPLOYMENT.md)** - Full deployment instructions
- **[Environment Profiles](docs/ENVIRONMENTS.md)** - Dev/homelab/production configurations
- **[Production Operations](docs/PRODUCTION.md)** - User admin, troubleshooting
- **[Quick Reference](docs/QUICK_REF.md)** - Command cheat sheet
- **[Onboarding Architecture](docs/ONBOARDING.md)** - Derived state, the three surfaces, layering rules
- **[Project Structure](docs/STRUCTURE.md)** - Codebase layout

### DNS Configuration

**Prod (VPS):** point your domain at the server IP:

```text
yourdomain.com          A  123.45.67.89
*.yourdomain.com        A  123.45.67.89
```

**Homelab:** the zone lives on deSEC (DNS-01 issuance never touches ports), but the
_records that matter_ are the LAN ones — your router's DNS/DHCP must resolve
`*.<domain>` to the box's private IP, and off-LAN devices get the same answers
through the WireGuard tunnel.

### User Management

User management is handled by **LLDAP** (Lightweight LDAP), not YAML files.

**Via Web UI:**

- Access LLDAP via SSH tunnel: `ssh -L 17170:localhost:17170 <remote_user>@<remote_host>`
- Login with admin credentials from secrets
- Create/edit users, set passwords, manage groups
- Users can reset their own passwords via email

**Via Bootstrap (declarative, from `project.yaml`):**
Declare users under `lldap.users` (and `lldap.groups`); `domus env generate` renders
them into `deploy/configs/lldap/bootstrap/<env>/user-configs/` — those JSON files are
generated, never hand-written:

```yaml
# project.yaml — environments.<env>.lldap.users
- { id: newuser, email: user@example.com, display_name: New User, groups: [family] }
```

Then regenerate, deploy, and re-run the seed:

```bash
domus env generate -e homelab
domus deploy up -e homelab
domus deploy bootstrap --step lldap-admin -e homelab
```

**Important:**

- User passwords are stored in LLDAP's database, not in config files
- Adding users via LLDAP UI will **not** affect existing users' passwords

### Connecting Clients

#### Calendar & Contacts (CalDAV/CardDAV)

**Mac Calendar/Contacts:**

- Server: `https://calendar.yourdomain.com/` (or `/contacts/`)
- Username: your-username
- Password: your-password
- 2FA: Use app-specific password if 2FA enabled

**Thunderbird:**

- CalDAV: `https://calendar.yourdomain.com/`
- CardDAV: `https://contacts.yourdomain.com/`

**Android (Open Mobile Integration):**

- DAVx5: Add Radicale addresses
- Sync with built-in calendar/contacts

#### Photos (Immich)

**Mobile App:**

1. Download Immich from App Store/Play Store
2. Add server: `https://photos.yourdomain.com`
3. Login with your credentials
4. Enable backup for auto-upload

#### Files (Seafile)

**Desktop Sync:**

1. Download Seafile client
2. Add server: `https://drive.yourdomain.com`
3. Login and select libraries to sync

**Mobile App:**

1. Download Seafile from App Store/Play Store
2. Add server
3. Access files on the go

#### Wiki (AFFiNE)

**First-Time Setup:**
AFFiNE requires creating the first admin account via the web UI — it cannot be preseeded.

1. Visit `https://wiki.yourdomain.com`
2. You'll be redirected to Authelia for SSO login
3. After authentication, you'll be prompted to create the first admin account
4. Follow the on-screen prompts to complete setup

**Admin Panel:** `https://wiki.yourdomain.com/admin/auth`

**Configuring OIDC (one-time):**
AFFiNE's config file (`deploy/configs/affine/config.<env>.json`) has empty `clientId` and `clientSecret` for the OIDC provider. After creating the admin account:

1. Go to **Admin Panel** → **Settings** → **OAuth** (at `https://wiki.yourdomain.com/admin/settings`)
2. Find the **OIDC** provider entry and click to edit
3. Fill in:
   - **Client ID**: `affine`
   - **Client Secret**: from `domus secrets decrypt -e <env> | grep AFFINE_OIDC_SECRET`
4. Save — the provider activates immediately, no restart needed

Once configured, all Authelia users can log in to AFFiNE via OIDC with JIT provisioning (auto-created on first login).

**Desktop App:**

1. Download AFFiNE Desktop from [affine.pro/download](https://affine.pro/download)
2. Open the workspace list panel (top-left corner)
3. Click "Add Self-hosted Server"
4. Enter your server URL: `https://wiki.yourdomain.com`
5. Log in with your credentials

**Mobile App:**

1. Download AFFiNE from App Store/Play Store
2. Add self-hosted server: `https://wiki.yourdomain.com`
3. Log in and start collaborating

#### Shopping Lists (KitchenOwl)

**First-Time Setup:**

1. Visit `https://shopping.yourdomain.com` — Authelia SSO gate lets you through
2. On the KitchenOwl login page, click **sign in via OpenID Connect**
3. Authelia approves silently (you already have a session) — your KitchenOwl
   account is created on first sign-in; follow the prompts to create the household

**Sharing with the family:**

1. Open **Settings → Household** and invite family members (link or QR)
2. Each member signs in the same way (OIDC button → their Authelia identity is
   linked automatically); everyone lands in the same shopping list
3. Registration is closed by default — only Authelia users can get in

**Mobile App:**

1. Download KitchenOwl from App Store/Play Store
2. Add server: `https://shopping.yourdomain.com`
3. Choose OIDC login — the Authelia page opens in the system browser and the
   app receives the session via the `kitchenowl:` callback

#### Self-managed external apps (any stack via `external_services`)

**Client:** point your app's server/API URL at `https://app.yourdomain.com` (whatever subdomain
you declare). Such services run their own login — no Authelia SSO or LLDAP account is involved.

**Prerequisites:** the stack deploys from its own repository, attached to the shared
`<project-slug>-edge` network (create once per host: `docker network create <project-slug>-edge` —
intentionally manual, setup-specific, never scripted). Until the stack is running, the edge
returns `502` for that hostname only.

**Off-LAN (homelab):** reach it over the WireGuard tunnel, exactly like every other service — the
hostname resolves to the private IP there, so it is not crawlable from the public internet.

## Security

### Built-In Security

✅ Automatic HTTPS (Let's Encrypt HTTP-01 in prod, wildcard DNS-01 via deSEC in homelab)
✅ TOTP 2-Factor Authentication (required in prod; optional one-factor on the LAN in homelab)
✅ Strong password requirements
✅ Centralized access control
✅ Encrypted backups to Backblaze B2 (plus local copy in homelab)
✅ Automatic security updates

### Hardening

Host hardening is scripted, not hand-worked — the Ansible playbooks provision each
model before the first deploy:

```bash
domus provision vps --bootstrap       # VPS: updates, admin user, key-only SSH on a
                                      # custom port, UFW (80/443/SSH), Fail2Ban, Docker,
                                      # ClamAV, unattended-upgrades, sysctl, Lynis
domus provision homelab --bootstrap   # Homelab: updates, admin user, SSH keys, Docker,
                                      # Lynis, NFS backup mount — no public-facing
                                      # services to firewall, so no UFW/Fail2Ban
```

## Secrets Management

All credentials live in a single SOPS-encrypted file per environment,
`deploy/env/secrets.<env>.enc.yaml`, which is committed to your instance repo. The
`domus` CLI reads and writes that encrypted file **directly**
Each environment is decrypted with its own age
identity key at `.sops/<env>/keys.txt` (gitignored).

```bash
domus deploy setup -e prod        # scaffold env: age key + bootstrap encrypted secrets
domus secrets edit -e prod        # decrypt -> open $EDITOR -> re-encrypt on save
domus secrets decrypt -e prod     # print decrypted secrets to stdout (protected: confirms)
domus secrets encrypt -e prod     # create-only bootstrap (refuses to overwrite existing)
```

> ⚠️ **The age key is the only way to decrypt your secrets. There is no back
> door and no reset.** If `.sops/<env>/keys.txt` is lost, every
> `secrets.<env>.enc.yaml` it protects is **permanently unreadable** including
> database passwords, OIDC keys, session secrets, and your Backblaze B2 account
> key. Losing it means rebuilding the whole environment from scratch (see
> [Recovering from a lost key](#recovering-from-a-lost-key)).

### Backing up your keys (do this now)

Store these **out-of-band** from the git repository — a password manager, an
encrypted disk, or printed on paper in a safe. Never commit them.

1. **Every age identity key**: the whole `.sops/` directory
   (`dev`, `prod`, `homelab` → `keys.txt`).
2. **Backblaze B2 credentials** (`B2_ACCOUNT_ID`, `B2_ACCOUNT_KEY`) and the
   **restic repository password** (`RESTIC_PASSWORD`, `RESTIC_REPOSITORY`).
   These guard your off-site backups; if they leak, an attacker can read every
   snapshot, and if they're lost with the age key, recovery is impossible.
3. A copy of the current `deploy/env/secrets.<env>.enc.yaml` files (they are in
   git, but keep an offline snapshot in case of history rewrite).

A quick, safe bundle:

```bash
tar czf - .sops | age -r <your-personal-age-pubkey> -o ~/domus-keys.tar.gz.age
```

### Recovering from a lost key

A vault sealed to a stale key (the usual result of regenerating
`.sops/<env>/keys.txt`) is detected, not tripped over: `domus status`,
`domus onboard` and the stage checklist report the keys row as *sealed to a
different age key*, and `domus deploy setup -e <env>` repairs what it can —
if the identity file can still open the vault it re-keys it in place
(`sops --rotate --add-age`, non-destructive). When nothing on the machine
can open it, **which recovery you pick depends on whether the environment
has live data**:

### Case A — the key backup exists (any environment)

Restore `.sops/<env>/keys.txt` from your backup and re-run
`domus deploy setup -e <env>`. It re-keys the vault in place; values,
volumes, and the running stack are untouched. This is the entire reason
setup nags "Back up this key now".

### Case B — key lost, environment is scratch (fresh dev/demo)

Re-seal a brand-new vault; the data is worth less than the time to
rotate, so destroy and rebuild:

```bash
# 1. Create a new age identity for the environment (or let `deploy setup` do it)
mkdir -p .sops/prod
age-keygen -o .sops/prod/keys.txt            # prints the new public key
#    .sops.yaml: let `domus deploy setup` register the recipient, or update
#    the age: value of the secrets.prod.enc.yaml rule with the new pubkey

# 2. Bootstrap a brand-new encrypted secrets file (fresh random keys)
rm deploy/env/secrets.prod.enc.yaml
domus deploy setup -e prod     # re-seals the vault; also guarantees the env file

# 3. Fill in the non-guessable values you still control (SMTP password, B2
#    account id/key, immich admin email, etc.)
domus secrets edit -e prod

# 4. The old volumes were initialized with the LOST secrets — wipe and rebuild
domus deploy destroy -e prod   # typed-word confirmation: this deletes volumes
domus deploy up -e prod
```

### Case C — key lost, environment has live data (prod/homelab)

**Never run `deploy destroy` to make a fresh vault match.** The database
passwords are stored *in the volumes* (`init-databases.sh` applies
passwords only when it first creates each role), so a new vault silently
mismatches the running stack — `postgres-init` fails with `password
authentication failed`, and the fix is rotating secrets **at their source**,
in place:

1. Re-seal the vault as in Case B steps 1–2 (values are placeholders for
   now), then `domus secrets edit -e prod` and *choose* the new value for
   each secret before applying it below.
2. **Postgres-bound values** (`POSTGRES_PASSWORD`, `AUTHELIA_DB_PASSWORD`,
   `IMMICH_DB_PASSWORD`, `LLDAP_DB_PASSWORD`, `AFFINE_DB_PASSWORD`,
   `FIREFLY_DB_PASSWORD`, `KITCHENOWL_DB_PASSWORD`): local socket auth
   still works without the old password —
   `docker exec postgres psql -U postgres -c "ALTER USER postgres WITH PASSWORD '…'"`
   and likewise `ALTER USER authelia|immich|lldap|…`. The vault and the
   volume now agree; `domus deploy up -e prod` recreates the services onto
   the new values.
3. **Seafile's MariaDB** (`SEAFILE_DB_ROOT_PASSWORD`): reset via
   `unix_socket` auth (`docker exec seafile-db mysql -u root -e "ALTER USER 'root'@'localhost' IDENTIFIED VIA unix_socket OR PASSWORD '…'"`);
   worst case a one-off `--skip-grant-tables` restart — no data loss.
4. **Boot-time-only values** (valkey `REDIS_PASSWORD`, JWT/session
   secrets, OIDC client secrets, SMTP/B2/DESEC credentials): the new vault
   value is authoritative the moment containers recreate. Cost is churn,
   not data — users re-login, issued tokens die. Exceptions with teeth:
   changing `AUTHELIA_JWT_SECRET` forces re-auth, and a rotated
   `RESTIC_PASSWORD` means old snapshots stay sealed (see below).
5. Rotate the credentials whose *other* side you also lost control of
   (B2 master key, SMTP app password), then `domus deploy up -e prod`.

Old restic snapshots encrypted with a lost `RESTIC_PASSWORD` are
unrecoverable — treat them as gone and start a new repository (rotate the
B2 master key too, since the buckets are the shared secret).

## Preparing the Control Node

The **control node** (bastion) is the machine you operate from — the laptop or
VPS where `domus` runs. It needs the vault tools (SOPS + age), the provisioning
tool (ansible-core), and the transport tools (git + rsync). After `domus init`
and `domus env generate`, the project carries a generated **`mise.toml`**
pinning exact, tested versions of the first three — one source of truth,
refreshed by `domus upgrade` — and one command realizes it:

```bash
domus control check      # verify this machine against the project's pins (exit 1 on gaps)
domus control install    # mise installs the pinned tools; git/rsync come from your package manager
domus control uninstall  # remove exactly what was installed — never your system git, never the pins
```

- **mise is the bootstrap, and it stays yours**: domus verifies it (with a minimum
  version) and points at [mise.jdx.dev](https://mise.jdx.dev/installing-mise.html),
  but never pipes an installer into your shell.
- **Resolution is mise first, PATH second**: `check` judges the exact binaries
  `domus` subprocesses run (mise's install metadata, not a binary's self-report).
  A native copy of a pinned tool never satisfies the project — it is reported as
  a shadow, and the CLI's own subprocesses still resolve the pinned copy.
- **Warnings vs. errors**: a wrong version or an unactivated shell warns; a tool
  absent from both worlds (or a missing `mise.toml`) fails the check and blocks
  the onboarding rows that need it.
- `git` and `rsync` deliberately stay system packages — mise must not own them,
  and `domus control uninstall` therefore never touches them.

### Bastion vs. same-machine deploy

`domus deploy up` picks its transport from `remote_host` in `project.yaml`:

- **No `remote_host` (e.g. `dev`)** → deploys on the machine you run the CLI
  on. That machine must hold the age key (`.sops/<env>/keys.txt`, or a path via
  `SOPS_AGE_KEY_FILE`).
- **`remote_host` set (e.g. `prod`, `homelab`)** → the CLI runs on your control
  node, decrypts **locally**, and injects secrets into the remote
  `docker compose` as environment variables over SSH. The target server never
  needs the age key, so the private key is deliberately **not** synced to it.

To deploy **from the target machine itself** (no separate control node), run the
CLI there in local mode and point it at a key you provisioned out-of-band:

```bash
# on the server: provision the age identity key securely (scp / Ansible secret /
# a mounted file), never via git — the repo sync excludes .sops/.
export SOPS_AGE_KEY_FILE=/etc/domus/prod.keys.txt   # or place it at .sops/prod/keys.txt
domus deploy up -e prod --local                     # --local (or DOMUS_LOCAL=1) bypasses remote_host
```

If `deploy/env/secrets.<env>.enc.yaml` exists but no usable key is found, the
CLI now **fails loudly** instead of deploying with empty secrets. On a
multi-user host, keep the key readable only by the deploy user (`chmod 600`).

## Backup & Recovery

### Backup Status

The CLI wraps the common operations for any environment (local or remote); the raw
`docker compose exec` forms below are what runs on the host:

```bash
# Check backup logs
domus deploy logs restic-scheduler -e <env>

# List all backups
domus backup list -e <env>

# Trigger a backup now (the repository must exist first: one-time
# `domus deploy bootstrap --step backup-init -e <env>`, offered by the onboarding wizard)
domus backup run -e <env>

# Verify backup integrity
domus backup verify -e <env>
```

### Recovery

```bash
# Restore an environment's OWN backup into its primary volumes (overwrite; each env
# restores only itself). Optional snapshot ID/prefix from `backup list`.
domus restore -e <env>
domus restore -e <env> 4f3a2b91

# Verify a backup end-to-end without touching live data: restores it into dev's
# disposable _restored volumes (the only cross-env path), then bring the stack down
domus restore verify --from <env>
domus restore verify destroy

# Selective restore from the host: mount the repo read-only and copy what you need
docker compose exec restic-scheduler restic mount /mnt/backup
cp -r /mnt/backup/latest/data/photos/specific-album ./
docker compose exec restic-scheduler umount /mnt/backup
```

## Maintenance

### Regular Tasks

**Weekly:**

- Verify backups completed successfully
- Check disk space

**Monthly:**

- Review access logs
- Test restore procedure
- Update passwords if needed

**Quarterly:**

- Update all Docker images
- Security audit
- Performance review

### Monitoring

```bash
# Service health / status (local or remote)
domus deploy health -e <env>
domus deploy ps -e <env>

# Service / backup / caddy logs (local or remote)
domus deploy logs <service> -e <env>
domus deploy logs restic-scheduler -e <env>
domus deploy logs caddy -e <env>

# Resource usage (on the host)
docker stats --no-stream
```

### Updates

```bash
# Pull latest images and recreate — works locally (dev) and remotely (homelab/prod)
domus deploy up -e <env>

# Verify all running
domus deploy ps -e <env>
```

(Raw `docker compose pull && docker compose up -d` only applies on the host the stack
runs on — and needs the env file + overlay flags there; the CLI wraps both paths.)

## Troubleshooting

### Seafile OIDC Login Fails with SSL Certificate Error (Dev)

**Symptoms:**

- Seafile logs: `SSLCertVerificationError: certificate verify failed: unable to get local issuer certificate`
- Login redirects to Authelia successfully but fails on callback

**Root cause:**

- In dev, Caddy uses `tls internal` (self-signed certificates)
- Seafile's OAuth callback reaches Authelia via Caddy's HTTPS endpoint
- Python's `requests` library doesn't trust Caddy's self-signed root CA by default

**Fix (applied in dev compose):**

- The `caddy_data` volume is mounted read-only into the Seafile container
- `REQUESTS_CA_BUNDLE` is set to `/caddy_data/caddy/pki/authorities/local/root.crt`
- This lets Python's `requests` library verify Caddy's certificates at runtime without hardcoding any cert files
- `OAUTH_ENABLE_INSECURE_TRANSPORT` is set to `false` in `seahub_oauth.py` (all OAuth traffic goes through Caddy HTTPS)

**If this breaks in the future, verify:**

```bash
# Check the CA cert is accessible inside Seafile
docker exec seafile ls -la /caddy_data/caddy/pki/authorities/local/root.crt

# Verify the env var is set
docker exec seafile printenv REQUESTS_CA_BUNDLE

# Test the connection manually
docker exec seafile python3 -c "import requests; r = requests.get('https://auth.dev.home/api/oidc/authorization?response_type=code&client_id=seafile&redirect_uri=https://drive.dev.home/oauth/callback/&scope=openid&state=test', allow_redirects=False); print(r.status_code)"
```

**Production note:** Production uses Let's Encrypt certificates which are trusted by default, so no `REQUESTS_CA_BUNDLE` or `caddy_data` volume is needed.

### Seafile OIDC Login Fails ("Client secret did not match")

**Symptoms:**

- Authelia logs: `Client authentication failed... The provided client secret did not match the registered client secret.`
- Seafile shows "Page unavailable" after login

**Root cause:**

- The OIDC client secret is **fully automated** — you never hash it by hand. The
  same plaintext secret lives once in `deploy/env/secrets.prod.enc.yaml` and is
  injected everywhere at deploy time: Authelia reads it via
  `client_secret: '{{ env "SEAFILE_OIDC_SECRET" }}'` in `configuration.prod.yml`,
  and Seafile sends the identical value from its `OIDC_CLIENT_SECRET` env var
  (`${SEAFILE_OIDC_SECRET}` in compose). Authelia accepts the plaintext secret
  and hashes it internally.
- A "did not match" error therefore means the two sides temporarily disagree —
  almost always a **stale config or env after a secret change** (the new value
  wasn't redeployed), or the secret contains `+`/`/` (standard base64) that gets
  mangled during Seafile's HTTP form submission.
- Failed login attempts can also create duplicate user profiles in Seafile's DB,
  causing a 500 on subsequent logins.

**Fix:**

1. **Use a URL-safe secret** (no `+`, `/`, or `=`). Edit the encrypted file and
   set `SEAFILE_OIDC_SECRET` to the output of:

   ```bash
   domus secrets edit -e prod          # set SEAFILE_OIDC_SECRET to:
   openssl rand -base64 32 | tr '+/' '-_' | tr -d '='
   ```

2. **Redeploy so both sides pick up the new value** (Authelia config and the
   Seafile container read it from the same injected env var):

   ```bash
   domus deploy up -e prod
   ```

3. **Clear duplicate profiles** (if "Page unavailable") — the DB root password is
   already in the container's environment:

   ```bash
   domus deploy shell seafile-db -e prod
   mysql -uroot -p"$MYSQL_ROOT_PASSWORD" seahub_db \
     -e "DELETE FROM profile_profile WHERE contact_email = '<USER_EMAIL>';"
   ```

4. **Recreate containers** (host-side escape hatch when you need per-service
   `--force-recreate`; the CLI's `deploy restart` recreates the whole stack):

   ```bash
   cd /opt/<project_slug> && docker compose -f deploy/docker/docker-compose.yml -f deploy/docker/docker-compose.prod.yml --env-file deploy/env/.env.prod up -d --force-recreate authelia seafile
   ```

   (In homelab swap the `prod` file names for `homelab`.)

**Important notes:**

- Do **not** pre-hash OIDC client secrets for this project — Authelia 4.39
  hashes the plaintext secret internally. The only manual requirement is keeping
  the secret URL-safe for POST-based clients.
- After changing the secret, redeploy so the single encrypted value propagates to
  both Authelia and the relying party.

### Common Issues

**SSL Certificate Not Renewing**

```bash
docker compose logs caddy
docker compose exec caddy rm -rf /data/caddy/certificates
docker compose restart caddy
```

**Can't Login**

- Verify user exists in LLDAP: SSH tunnel to `http://localhost:17170`
- Check Authelia logs: `docker compose logs authelia`
- Check LLDAP logs: `docker compose logs lldap`
- Reset 2FA if needed
- Re-seed users: `domus deploy bootstrap --step lldap-admin -e <env>`
  (by hand: `docker compose exec lldap /app/bootstrap.sh`)

**Services Won't Start**

```bash
# Check specific service (works locally and remotely)
domus deploy logs <service> -e <env>

# Follow everything
domus deploy logs -e <env>
```

**Backup Failing**

```bash
# Verify B2 credentials (decrypted from the SOPS file)
domus secrets decrypt -e prod -y | grep B2_ACCOUNT

# Check B2 connectivity
domus backup list -e prod

# Manual backup run (full, through the CLI)
domus backup run -e prod

# Path-scoped test, on the host
docker compose exec restic-scheduler restic backup /data/immich
```

## Performance Optimization

### Tight-memory hosting (e.g. 2GB RAM VPS)

Tune `project.yaml` (per environment), then `domus env generate -e <env>` and redeploy —
these values are rendered into the generated compose files:

```yaml
# project.yaml — environments.prod
immich_workers:
  1 # preview/thumbnail workers (rendered as
  # IMMICH_WORKERS_PREVIEW / _THUMBNAIL)
compose:
  shared_buffers: 64MB # PostgreSQL
  valkey_memory: 256mb # cache ceiling (maxmemory, allkeys-lru)
  immich_node_options: --max-old-space-size=512
  resources: # hard caps per service
    immich-server: { memory: 1G, cpus: '1.0' }
    seafile: { memory: 1G, cpus: '0.5' }
```

The hosting tiers `domus init` picks from your expected user count already set these;
lower a tier (or upgrade the box) before you start seeing OOM kills. Homelab usually
has headroom — limits there protect the box, not a rental quota.

### Docker Monitoring

```bash
# Check memory usage
docker stats --no-stream

# Identify resource hogs
docker inspect $(docker ps -q) | grep -A 2 "Memory"
```

## Cost Breakdown

| Service      | Cost               | Purpose               |
| ------------ | ------------------ | --------------------- |
| VPS (prod)   | $10-15/month       | Server hosting        |
| Homelab box  | Hardware, one-time | Server hosting (LAN)  |
| Backblaze B2 | $0.50-5/month      | Backup storage        |
| Domain       | $10-15/year        | Custom domain         |
| **Total**    | **~$11-20/month**  | Complete family cloud |

## Alternatives & Comparisons

### vs. Google Suite

- ✅ Full control of your data
- ✅ No ads or tracking
- ✅ Lower cost
- ✅ Same functionality
- ❌ Requires self-management

### vs. Commercial Self-Hosted

- ✅ 100% open-source
- ✅ No vendor lock-in
- ✅ Community support
- ❌ No commercial support included

## Support & Resources

### Documentation

- [Caddy Docs](https://caddyserver.com/docs)
- [Authelia Docs](https://www.authelia.com/)
- [Immich Docs](https://immich.app/docs)
- [Radicale Docs](https://radicale.org/)
- [Seafile Docs](https://manual.seafile.com/)
- [AFFiNE Docs](https://docs.affine.pro/)
- [Restic Docs](https://restic.readthedocs.io/)

### Community

- GitHub Discussions
- Docker Community
- Self-Hosted subreddits

### Getting Help

1. **Check Logs**: `docker compose logs <service>`
2. **Review Documentation**: Check service-specific docs
3. **GitHub Issues**: Open an issue with logs & configuration
4. **Community Forums**: Ask on relevant community boards

## Contributing

Contributions welcome! Areas for improvement:

- [ ] Monitoring/alerting setup
- [ ] Multi-server federation
- [ ] Additional service integrations
- [ ] Disaster recovery procedures

## License

This project is provided as-is for personal/family use. See LICENSE file.

## Disclaimer

⚠️ **Important**:

- Self-hosting requires technical knowledge
- You are responsible for security and backups
- Ensure compliance with local laws regarding data storage
- Regular testing of backup recovery is essential
- Keep systems updated with security patches

## Roadmap

### v1.1

- [x] Monitoring dashboard (Grafana + Prometheus)
- [ ] Advanced backup scheduling
- [ ] Email integration with Roundcube

### v2.0

- [ ] Kubernetes deployment option
- [ ] Multi-region replication
- [ ] Advanced analytics
- [ ] Custom LDAP backend

## Changelog

### v1.0

- Initial release
- Core services: Caddy, Authelia, Radicale, Immich, Seafile, Restic
- Full documentation and setup automation

### v1.1

- Added AFFiNE wiki/knowledge base service
- Replaced SeaDoc with AFFiNE for better docs experience

---

**Built with ❤️ for family privacy**

Made to help families take control of their digital life.
