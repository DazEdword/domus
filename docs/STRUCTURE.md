# Project Structure

```
domus/
├── README.md                          # Project overview and quick start
├── CONTRIBUTING.md                    # Contribution guidelines
├── LICENSE                            # GPL-3.0 license
├── project.sample.yaml                  # Sanitized sample manifest: seeds new instances + drift-test fixture
├── demo/                                # gitignored; ephemeral dev instance seeded by `mage demo:bootstrap` — the CI e2e job boots this same shape via the same command
├── internal/assets/                   # the distribution payload, embedded into every release binary
│   ├── assets.go                      # //go:embed all:templates all:static
│   ├── templates/                     # Go text/templates that generate deploy/ artifacts
│   │   ├── manifest.yaml              # payload → output mapping ({{env}}, for, ensure_dirs, scope, copy, mode)
│   │   ├── env/dotenv.tmpl            # → deploy/env/.env.<env>
│   │   ├── caddy/Caddyfile.tmpl       # → deploy/configs/caddy/Caddyfile.<env>
│   │   ├── authelia/configuration.yml.tmpl # → deploy/configs/authelia/configuration*.yml
│   │   ├── affine/config.json.tmpl    # → deploy/configs/affine/config*.json
│   │   ├── immich/immich.json.tmpl    # → deploy/configs/immich/immich*.json
│   │   ├── backup/crontab.tmpl        # → deploy/configs/backup/crontab.<env>
│   │   ├── lldap/{user,group}.json.tmpl # → deploy/configs/lldap/bootstrap/<env>/*-configs/
│   │   ├── docker/docker-compose.yml.tmpl # → base compose (scope: shared)
│   │   ├── docker/compose-{dev,homelab,prod,dev-restore}.yml.tmpl # → per-env overrides + restore overlay
│   │   └── provision/*.tmpl           # → ansible host_vars/group_vars/inventory
│   └── static/                        # tool-owned deploy files copied VERBATIM (manifest `copy:` entries)
│       └── deploy/                    # mirrors the deploy/ layout: configs/{otel,backup,postgresql,…},
│                                      # provision/{homelab,vps}/ansible playbooks & roles
├── docs/                              # Documentation
│   ├── README.md                      # Documentation index
│   ├── DEPLOYMENT.md                  # Detailed deployment guide
│   ├── ENVIRONMENTS.md                # Environment profiles guide
│   ├── PRODUCTION.md                  # Operations guide (user admin, etc.)
│   ├── QUICK_REF.md                   # Command reference
│   └── STRUCTURE.md                   # This file
├── go.mod / go.sum                    # Go module dependencies
├── tools.go                           # Go tooling imports (mockgen, etc.)
├── .golangci.yml                      # golangci-lint configuration
├── .goreleaser.yaml                   # GoReleaser build config
├── .prettierrc / .prettierignore      # Prettier formatting config
├── .gitignore                         # Git ignore rules
│
├── .devcontainer/                     # Dev container configuration
│   ├── devcontainer.json              # Container spec
│   └── post-create.sh                 # Setup script
│
├── cmd/                               # Go binaries
│   └── domus/                       # Operations CLI (Cobra + Viper + Lipgloss)
│       └── main.go                    # Entry point (version injected via ldflags)
│
├── magefiles/                         # Mage task runner (development tasks only)
│   ├── common.go                      # Shared utilities
│   ├── lint.go                        # Linting tasks
│   ├── format.go                      # Code formatting tasks
│   ├── demo.go                        # Ephemeral dev instance (bootstrap/up/down) — shared with CI e2e
│   └── test.go                        # Test tasks
│
├── internal/                          # Go application code (not importable externally)
│   ├── backup/
│   │   ├── backup.go                  # BackupService (Run, List, Verify)
│   │   ├── backup_test.go
│   │   ├── fixtures_test.go
│   │   ├── mock_types.go              # Generated mocks
│   │   ├── restore.go                 # RestoreService (Ephemeral, Cleanup)
│   │   ├── restore_test.go
│   │   └── types.go
│   ├── cli/                           # domus CLI: cobra wiring + the terminal front end
│   │   ├── root.go                    # Root command, Viper config, plain/styled mode, Session builder
│   │   ├── adapter.go                 # terminal front end: app.UI/app.WalkUI over ui.Renderer + views + forms
│   │   ├── config.go                  # config init|set|edit|remove (CLI user config file)
│   │   ├── config_wizard.go           # the `config set` wizard (huh forms)
│   │   ├── init.go                    # init: gate + receipt around the project wizard
│   │   ├── init_wizard.go             # the `init` wizard (huh forms -> project spec)
│   │   ├── init_sections.go           # init form sections
│   │   ├── env.go                     # env list|get|activate|generate (gcloud-style)
│   │   ├── deploy.go                  # deploy up|down|destroy|logs|ps|shell|setup|bootstrap (verbs only)
│   │   ├── onboard.go                 # onboard: flags, walk selection, stageRunner (verbs + wizard closure)
│   │   ├── status.go                  # status: flags + app.Status
│   │   ├── backup.go                  # backup run|list|verify
│   │   ├── restore.go                 # restore -e <env> | restore verify --from | restore verify destroy
│   │   ├── secrets.go                 # secrets edit|encrypt|decrypt|check
│   │   ├── provision.go               # provision vps|homelab [--bootstrap]
│   │   └── version.go                 # version command
│   ├── app/                           # the workflow layer (headless: no ui/forms/huh/cobra/viper)
│   │   ├── app.go                     # Session (resolved run) + the UI port every front end implements
│   │   ├── risk.go                    # risk policy: Risk, gate builders, Approve
│   │   ├── deploy.go                  # DeployUp/Down/Destroy/Restart/Ps/Health/EnvSetup/Bootstrap performers
│   │   ├── secrets.go                 # SecretsEdit/Decrypt/Check performers
│   │   ├── backup.go                  # restore orchestration + backup run|list|verify
│   │   ├── upgrade.go                 # upgrade flow, scaffold staleness, the VCS gate
│   │   ├── status.go                  # the derived onboarding report flow
│   │   ├── envflow.go                 # env generate/check flows
│   │   ├── provision.go               # provision plan → gate → run
│   │   ├── onboard.go                 # resolver composition (probes, fast policy)
│   │   └── walk.go                    # the guided walk: offers, confirmations, stage actions
│   ├── command/
│   │   ├── runner.go                  # Runner interface + Manager (+ RunStream)
│   │   ├── mock_runner.go             # Generated mock (go:generate mockgen)
│   │   └── ssh.go                     # RemoteExecutor: system-ssh command/file sync
│   ├── compose/
│   │   ├── compose.go                 # ComposeManager (Up, Down, Exec, etc.)
│   │   └── compose_test.go
│   ├── config/                        # Both config surfaces: project.yaml + user config file
│   │   ├── manager.go                 # Config manager for deployment settings (project.yaml)
│   │   ├── set.go                     # `config set` store half: schema merge + value validation
│   │   ├── set_test.go
│   │   ├── manager_test.go
│   │   ├── userconfig.go              # CLI user config file: schema, commented rendering
│   │   ├── userconfig_test.go
│   │   ├── read_test.go
│   │   ├── workspaces.go              # workspaces.yaml: per-checkout state (activated env)
│   │   └── workspaces_test.go
│   ├── deploy/
│   │   ├── service.go                 # DeployService (local + remote orchestration, bounded health wait)
│   │   ├── setup.go                   # SetupService: per-env age keys + encrypted vault (+ re-key)
│   │   ├── bootstrap.go               # first-startup step registry (4 automated steps + guidance)
│   │   ├── otel.go                    # telemetry stack (deploy otel up|down)
│   │   └── service_test.go
│   ├── env/
│   │   ├── types.go                   # EnvName, EnvConfig, ResticConfig, etc.
│   │   ├── loader.go                  # EnvLoader (parse env files, decrypt secrets)
│   │   ├── secrets.go                 # SOPS/age helpers: recipients, key files, .sops.yaml rules
│   │   ├── requirements.go            # the vault schema: requiredness, purpose, seed per key
│   │   ├── audit.go                   # Auditor: preflight → decrypt → classify (secrets check's engine)
│   │   └── env_test.go
│   ├── onboard/                       # the onboarding domain: derived stage model
│   │   ├── onboard.go                 # stage table, scopes, verdicts; the Resolver that derives them
│   │   ├── audit.go                   # secrets row (views env.Auditor through a per-run decrypt cache)
│   │   ├── deployment.go              # deployment row (compose ps probe through PsProbe)
│   │   ├── bootstrap.go               # first-startup row (registry through StepsProbe)
│   │   └── *_test.go
│   ├── forms/
│   │   ├── forms.go                   # Shared huh wizard machinery (init + config set): theme, keymap, a11y
│   │   └── forms_test.go
│   ├── project/                       # what a project IS: location + source of truth
│   │   ├── project.go                 # marker, upward discovery, the path vocabulary
│   │   ├── defaults.go                # DefaultBase + Env* names; starting-point resolution
│   │   ├── presets.go                 # hosting profiles (homelab|vps)
│   │   ├── model.go                   # Answers: the project draft the wizard fills in
│   │   ├── generate.go                # the explicit project.yaml spec, slug contract, WriteSpec
│   │   └── project_test.go
│   ├── provision/
│   │   ├── service.go                 # Ansible playbook runner (vps, homelab)
│   │   └── service_test.go
│   ├── secrets/
│   │   ├── service.go                 # SOPS edit/decrypt (in-place) + bootstrap encrypt
│   │   └── service_test.go
│   └── ui/
│       ├── renderer.go                # Renderer interface + plain & styled impls
│       ├── styles.go                  # Shared lipgloss styles
│       ├── checklist.go               # CheckRow vocabulary drawn by both renderers
│       ├── spinner.go                 # self-overwriting wait animation
│       └── views/                     # domain-aware presentation (the only ui that imports domain/app types)
│           ├── deploy.go              # deploy outcome, health verdict, container & bootstrap tables, access URLs
│           ├── onboard.go             # checklist: onboard.Report → CheckRow mapping
│           ├── backup.go              # restore/destroy plan tables
│           ├── env.go                 # env list/get tables, status header, secrets audit rows
│           ├── upgrade.go             # sync summary, conflict receipts
│           ├── risk.go                # protected-environment details block (policy lives in internal/app)
│           ├── provision.go           # playbook plan header
│           └── help.go                # styled help sections from plain cobra usage text
│
├── .sops/                             # SOPS age keys (NEVER COMMIT)
│   ├── dev/keys.txt
│   ├── prod/keys.txt
│   └── homelab/keys.txt
│
├── secrets/                           # LEGACY plaintext working copies (NEVER COMMIT, unused)
│   ├── dev/secrets.yaml               # the CLI now reads/writes deploy/env/*.enc.yaml directly
│   ├── prod/secrets.yaml
│   └── homelab/secrets.yaml
│
├── .github/
│   ├── workflows/
│   │   ├── build-and-test.yml         # Build and run tests
│   │   ├── verify.yml                 # PR verification
│   │   ├── pr-lint.yml                # PR title/label linting
│   │   ├── pr-pipeline.yml            # PR CI pipeline
│   │   ├── main-cicd.yml              # Main branch CI/CD
│   │   └── release.yml                # Release pipeline (GoReleaser, on release tags)
│   ├── ISSUE_TEMPLATE/
│   │   ├── bug_report.yml             # Bug report template
│   │   └── feature_request.yml        # Feature request template
│   └── PULL_REQUEST_TEMPLATE.md       # PR template
│
├── tests/                             # Test suites
│   ├── e2e/                           # End-to-end tests (empty)
│   └── integration/                   # Integration tests (empty)
│
├── dist/                              # Build artifacts (GoReleaser output)
│
├── .ansible/                          # Ansible Galaxy cache (collections, modules, roles)
├── .vscode/                           # VS Code workspace settings
└── .opencode/                         # OpenCode IDE config and skills
```

## Instance layout

A `domus` project checkout — created by `domus init`, or by copying
`project.sample.yaml` to `project.yaml` and running `domus env generate
--all`. This is the artifact side of the split: the tooling repo ships no
`project.yaml`, `deploy/`, or `.sops.yaml`; the CLI manages them per
instance, and `.domus/state.json` records the sync baseline.

```
my-cloud/
├── project.yaml                       # SOURCE OF TRUTH: all env-specific values; marks a checkout
├── .domus/state.json                  # scaffold baseline: CLI version stamp + hashes of managed files
├── .sops.yaml                         # SOPS encryption rules
├── .sops/<env>/keys.txt               # age identity keys (gitignored)
└── deploy/                            # All deployment artifacts
    ├── docker/                        # Docker Compose configurations
    │   ├── docker-compose.yml         # Base (all services)
    │   ├── docker-compose.dev.yml     # Dev overrides
    │   ├── docker-compose.prod.yml    # Production overrides
    │   ├── docker-compose.homelab.yml # Homelab overrides
    │   ├── docker-compose.dev.restore.yml # Restore overlay (_restored volume swap on dev)
    │   └── docker-compose.otel.yml    # Observability stack
    │
    ├── env/                           # Environment variable files + encrypted secrets
    │   ├── .env.dev                   # GENERATED from project.yaml (safe to commit)
    │   ├── .env.prod                  # GENERATED from project.yaml (safe to commit)
    │   ├── .env.homelab               # GENERATED from project.yaml (safe to commit)
    │   ├── secrets.dev.enc.yaml       # Encrypted secrets (committed)
    │   ├── secrets.prod.enc.yaml
    │   └── secrets.homelab.enc.yaml
    │
    ├── configs/                       # Service configuration files
    │   ├── caddy/
    │   │   ├── Caddyfile.dev          # GENERATED: dev reverse proxy
    │   │   ├── Caddyfile.prod         # GENERATED: production reverse proxy
    │   │   └── Caddyfile.homelab      # GENERATED: homelab reverse proxy
    │   ├── authelia/
    │   │   ├── configuration.yml      # GENERATED: base/dev Authelia config
    │   │   ├── configuration.prod.yml # GENERATED: production Authelia config
    │   │   └── configuration.homelab.yml # GENERATED: homelab Authelia config
    │   ├── affine/
    │   │   ├── config.json            # Base AFFiNE config
    │   │   ├── config.dev.json
    │   │   ├── config.prod.json
    │   │   ├── config.homelab.json
    │   │   └── entrypoint.sh          # Injects config at runtime
    │   ├── immich/
    │   │   ├── immich.json            # Base OAuth config
    │   │   ├── immich.prod.json
    │   │   ├── immich.homelab.json
    │   │   └── entrypoint.sh          # Injects OIDC secret
    │   ├── seafile/
    │   │   ├── seahub_oauth.py        # OAuth settings template
    │   │   └── entrypoint.sh          # Patches seahub_settings.py
    │   ├── lldap/
    │   │   └── bootstrap/             # LLDAP user/group bootstrap configs
    │   │       ├── dev/
    │   │       ├── prod/
    │   │       └── homelab/
    │   ├── radicale/
    │   │   └── config                 # CalDAV/CardDAV server config
    │   ├── postgresql/
    │   │   └── init-databases.sh      # Creates DBs and users
    │   └── backup/
    │       ├── entrypoint.sh          # Container entrypoint (installs deps)
    │       ├── run-backup.sh          # Backup orchestration
    │       ├── pre-backup.sh          # Database dumps before backup
    │       ├── crontab.dev
    │       ├── crontab.prod
    │       └── crontab.homelab
    │
    └── provision/                     # Ansible infrastructure provisioning
        ├── homelab/
        │   └── ansible/
        │       ├── inventory.ini
        │       ├── test-inventory.ini
        │       ├── host_vars/
        │       │   └── homelab.yml
        │       └── playbook.yml
        │       └── tasks/
        │           ├── create-admin-user.yml
        │           ├── nfs-backup-mount.yml
        │           └── ssh-setup.yml
        │
        └── vps/
            ├── ansible/
            │   ├── inventory.ini
            │   ├── test-inventory.ini
            │   ├── group_vars/
            │   │   └── all.yml
            │   └── roles/
            │       └── vps/
            │           ├── playbook.yml
            │           └── tasks/
            │               ├── install-docker.yml
            │               ├── install-go.yml
            │               ├── install-sops-age.yml
            │               ├── install-fail2ban.yml
            │               ├── install-audit.yml
            │               ├── install-anti-malware.yml
            │               ├── install-deployment-tools.yml
            │               ├── ssh-hardening.yml
            │               ├── ufw.yml
            │               ├── system-updates.yml
            │               ├── create-admin-user.yml
            │               ├── security-wrap.yml
            │               └── show-logs.yml
            ├── Dockerfile             # VPS deploy container
            └── README.md
│
```

## Environments

Environments are **fixed by the engine** — `dev`, `prod`, `homelab`. A project hosts
in exactly one place: `domus init` generates `dev` plus one hosting model (`homelab`
or `prod`); there is no third, custom, or renamed environment.

| Environment | Purpose                             | Protected |
| ----------- | ----------------------------------- | --------- |
| `dev`       | Local development                   | No        |
| `prod`      | VPS hosting (public ingress)        | Yes       |
| `homelab`   | Family cloud on a box you own (LAN) | Yes       |

Restore is restricted to each environment: `restore -e <env>` (like every other command, it resolves the global `--env/-e`, default `dev`) restores that env's own backup into its primary volumes — the engine refuses cross-env primary restores outright. The only cross-environment path is `restore verify --from <env>`, which pours any env's backup into dev's disposable `_restored` volumes; `restore verify` and its `destroy` disable the global `--env/-e` flag in favor of `--from`.

To move hosting models, re-run `domus init` and pick the other profile — see
ENVIRONMENTS.md "Move between Homelab and VPS".

## Secret Management

This project uses **[SOPS](https://github.com/getsops/sops) + [age](https://age-encryption.org/)** for secret management. Secrets are encrypted at rest in Git and decrypted at deploy time.

### How It Works

1. **Encrypted secrets** live in `deploy/env/secrets.<env>.enc.yaml` — committed to Git and read/written **directly** by the CLI. This is the only secrets file the tooling touches.
2. **Age keys** live in `.sops/<env>/keys.txt` — gitignored, one per environment, used to decrypt.
3. **`.env.<env>` files** contain only non-secret configuration (domains, ports, feature flags) — safe to commit.
4. `secrets/<env>/secrets.yaml` is **legacy** — the CLI no longer writes plaintext working copies, but the folder stays gitignored for backwards compatibility.

> ⚠️ **Back up every `.sops/<env>/keys.txt` out-of-band.** Losing an age key
> makes its environment's encrypted secrets permanently unrecoverable. Also keep
> your Backblaze B2 account key and restic repository password safe — see the
> [Secrets Management](../README.md#secrets-management) section in the README.

### Deploy Flow

```
domus deploy up -e dev
  1. Load .env.dev (non-secret config)
  2. Decrypt secrets.dev.enc.yaml → export as env vars
  3. Run docker compose up (containers receive secrets via env vars)
  4. Plaintext secrets exist only in memory during deploy
```

### Editing Secrets

Edit the encrypted file in place — SOPS decrypts to a temp buffer, opens your
`$EDITOR`, and re-encrypts on save. No plaintext is ever persisted:

```bash
domus secrets edit -e dev        # decrypt -> $EDITOR -> re-encrypt (recommended)
sops edit deploy/env/secrets.dev.enc.yaml   # equivalent, raw SOPS
domus secrets decrypt -e dev     # print decrypted secrets to stdout
```

### Setting Up an Environment

You cannot mint new environment names — `dev`, `prod`, and `homelab` are the closed
set. What `domus deploy setup -e <env>` does is **activate** an environment that
exists in `project.yaml` (created there by `domus init`): it generates the age key,
registers the recipient in `.sops.yaml`, and bootstraps the encrypted secrets file
with fresh random values:

```bash
domus deploy setup -e homelab      # .sops/homelab/keys.txt + secrets.homelab.enc.yaml
domus secrets edit -e homelab      # fill the empty fields: SMTP_PASSWORD,
                                   # DESEC_TOKEN, B2_ACCOUNT_ID/KEY (AUTHELIA_OIDC_KEY
                                   # is generated as an RSA key, not left blank)
```

Everything else (the `deploy/` tree per environment) comes from `project.yaml` via
`domus env generate` — there are no per-environment files to copy by hand, and a
`-e <env>` that is not defined in `project.yaml` fails at config load.

## Directory Purposes

### `/cmd/domus` + `/internal/cli` + `/internal/app` + `/internal/ui`

The `domus` operations CLI (Cobra + Viper + Lipgloss). All product-operations
commands run through it, in styled (default) or plain (`--plain`) mode.
The split inside the binary: `internal/cli` is cobra wiring and the
terminal front end, `internal/app` holds the workflows (headless), and
`internal/ui` + `internal/ui/views` hold all terminal presentation — see
`docs/ONBOARDING.md` for the layering laws:

```bash
domus deploy setup -e dev       # Setup new environment (creates dirs + age keys)
domus deploy up -e dev          # Deploy dev environment
domus deploy down -e dev        # Stop dev environment
domus deploy health -e dev      # Check service health
domus deploy logs -e dev        # View logs
domus backup run -e dev         # Run backup for dev
domus restore -e dev                             # Restore dev's own backup into its primary volumes (overwrite)
domus restore verify --from homelab          # Restore into dev's _restored secondary volumes (verify a backup)
domus secrets edit -e dev       # Edit dev encrypted secrets in place (SOPS)
domus secrets encrypt -e dev    # Bootstrap dev encrypted secrets (create-only)
domus provision vps             # Provision VPS via Ansible
domus provision homelab         # Provision homelab via Ansible
```

### `/magefiles`

Mage task runner — development-time tasks only:

```bash
mage lint:all               # Run all linters
mage format:run             # Format code
mage test:unit              # Run unit tests
mage demo:bootstrap         # Seed the ephemeral dev instance (what CI e2e boots too)
mage demo:up                # Deploy + seed + readiness gate; mage demo:down to stop
```

### `/internal`

Go application code organized into packages:

- **`backup`** — BackupService, RestoreService, types, and mocks
- **`command`** — Runner interface, Manager implementation, SSH runner, generated mocks
- **`compose`** — ComposeManager for Docker Compose operations (Up, Down, Exec, etc.)
- **`config`** — Configuration manager for deployment settings
- **`env`** — Environment types, EnvLoader (parse env files, decrypt secrets)

### `/deploy/docker`

Docker Compose files. Base file defines all services; override files set environment-specific restart policies, ports, resource limits. The `dev.restore` variant is a minimal overlay that redirects data volumes to `_restored` copies; `domus restore verify` uses it to exercise a backup in dev without touching live volumes.

### `/deploy/env`

Environment variable files (non-secret config, `GENERATED` from `project.yaml` — a
`.env.*` never holds a credential, so they are safe to commit) and the encrypted SOPS
secret files (`secrets.<env>.enc.yaml` — commit only the encrypted form; plaintext
exists solely transiently during a deploy).

### `/deploy/configs`

Service configuration files mounted into containers. Each service has its own subdirectory with base configs and environment-specific overrides.

### `/deploy/provision`

Ansible playbooks for infrastructure provisioning:

- **`homelab/`** — Homelab server setup (SSH, NFS backup mounts, admin user)
- **`vps/`** — VPS hardening (Docker, Go, SOPS, fail2ban, UFW, SSH hardening, anti-malware, audit)

### `/secrets`

**LEGACY, unused** — a pre-SOPS plaintext working-copy folder that stays gitignored
for backwards compatibility. The CLI neither reads nor writes it; all secret handling
goes through `deploy/env/secrets.<env>.enc.yaml` (encrypted) and `.sops/` (keys).

### `/.sops`

**PROTECTED** — Contains age private keys. Never commit to git. One key per environment.

### `/.github/workflows`

CI/CD pipelines:

- **`build-and-test.yml`** — Builds the project and runs unit tests
- **`verify.yml`** — PR verification checks
- **`pr-lint.yml`** — PR title and label validation
- **`pr-pipeline.yml`** — Full PR CI pipeline
- **`main-cicd.yml`** — Main branch continuous integration and deployment;
  its `tag` job computes the next version with svu and pushes the release
  tag using the `RELEASE_TOKEN` repo secret (a fine-grained PAT with
  `contents: write` — `GITHUB_TOKEN` can't trigger workflows, which is what
  the tag push must do)
- **`release.yml`** — Release pipeline using GoReleaser; triggered by the
  release tag push from the `tag` job in `main-cicd.yml` (tag deletions are
  skipped), so each artifact's cosign identity is
  `release.yml@refs/tags/vX.Y.Z` — from v0.55.0 onward; earlier releases
  were signed with the `refs/heads/main` identity

## Usage Patterns

### Quick Setup

```bash
cd domus
domus deploy setup -e dev     # Setup dev environment (creates dirs + age keys)
domus secrets edit -e dev     # Edit dev secrets
domus deploy up -e dev        # Deploy development
domus deploy health -e dev    # Check service status
```

### Development Workflow

```bash
# Start dev environment
domus deploy up -e dev

# View logs
domus deploy logs -e dev

# Make a config change: edit the source of truth, regenerate, redeploy
nano project.yaml
domus env generate -e dev    # re-render deploy/configs/authelia/configuration.yml, etc.
domus deploy restart -e dev  # (deploy up also pulls + recreates changed services)

# Run health check
domus deploy health -e dev
```

### Backup and Restore

```bash
# Run backup
domus backup run -e dev

# List snapshots
domus backup list -e dev

# Verify backup integrity (restic check + snapshot listing)
domus backup verify -e dev

# Restore an environment's own snapshot into its PRIMARY volumes — overwrite.
# Each env restores only itself: -e names both source and destination.
# Validated: volume sizes are shown, typed confirmations required. The optional
# [snapshot] positional pins the snapshot (exact ID or unambiguous prefix from
# `domus backup list`); omitted, the latest snapshot is restored.
domus restore -e homelab
domus restore -e homelab 4f3a2b91

# Verify a backup functionally: restore it into dev's disposable _restored
# volumes (dev's primary volumes stay untouched), then tear the sandbox down.
domus restore verify --from homelab
domus restore verify --from homelab 4f3a2b91
domus restore verify destroy
```

### Production / Homelab Deployment

```bash
# Initial provisioning (root SSH on port 22 the first time)
domus provision vps --bootstrap      # or: domus provision homelab --bootstrap

# Deploy
domus deploy up -e prod              # or: domus deploy up -e homelab

# Monitor
domus deploy health -e prod
```

## Environment-Specific Behavior

### Development

- Services do **not** auto-restart (`restart: no` override — crashes stay visible)
- Debug logging enabled
- No backups (restic-scheduler sleeps; manual triggers only)
- Direct ports exposed (5232, 2283, 8000)
- Self-signed TLS via Caddy `tls internal`; mailpit catches mail
- Runs entirely on the local machine (no `remote_host`)

### Production (VPS)

- Services auto-restart (`restart: unless-stopped`)
- Warn-level logging
- Daily backups to B2 — schedule from `backup.daily_schedule` in `project.yaml`,
  cron fires in `app_timezone`, data timestamps in UTC; off-site only
- Strict resource limits (`compose.resources`)
- Let's Encrypt via HTTP-01 — ports 80/443 must be reachable
- Two-factor enforced; deploys run over SSH to `remote_host`

### Homelab

- Services auto-restart (`restart: unless-stopped`)
- Info-level logging
- Daily backups to B2 **plus a local copy** on a mounted disk (`backup.local_copy`
  → `compose.local_backup_mount`, NFS-mounted by the homelab playbook); same
  schedule/timezone semantics as prod, own repository
- deSEC **DNS-01** via `caddy-desec` (wildcard cert, no open ports); LAN DNS /
  WireGuard resolve the real hostnames to the private IP
- One-factor auth (the network is the second factor); deploys run over SSH to
  `remote_host` like prod

## Services

| Service               | Purpose                                      |
| --------------------- | -------------------------------------------- |
| caddy / caddy-desec   | Reverse proxy + TLS (desec build in homelab) |
| authelia              | Authentication, SSO/OIDC, 2FA                |
| lldap                 | Lightweight LDAP for user management         |
| immich-server / -ml   | Photo management + ML worker                 |
| seafile / seafile-db  | File storage and sharing (MariaDB)           |
| affine                | Wiki / knowledge base                        |
| firefly-app / cron    | Personal finance                             |
| kitchenowl-web / back | Shopping lists & meal planning               |
| radicale              | CalDAV/CardDAV server                        |
| postgres              | Shared database (VectorChord)                |
| valkey                | Redis-compatible cache                       |
| mailpit               | Email testing (dev only)                     |
| restic-scheduler      | Backup scheduling and execution              |

## Adding New Services

The bundled apps are fixed by the embedded compose template — to run **your own** app,
use an external stack, not a hand-edit of the generated `docker-compose.yml`
(that file is regenerated from `project.yaml` and drift fails CI):

1. Deploy the app from its **own repository**, attached to the shared
   `<project-slug>-edge` network (create once per host), publishing no host ports.
2. Declare the route in `project.yaml` under `external_services`:
   ```yaml
   external_services:
     my-app:
       subdomain: app # becomes app.<domain>
       upstream: my-app-nginx:8080 # container/port on the edge network
       description: My self-managed app
   ```
3. `domus env generate -e <env>` renders the Caddy site block; `domus deploy up`
   exposes it. The app owns its own auth, DB, secrets, and backups — Domus only routes
   the edge. See README "External services (edge-hosted, out-of-stack)".
4. Test in dev first, then the hosting environment.
