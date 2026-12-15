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
├── docs/                              # Developer-facing documentation
│   ├── README.md                      # Documentation index (+ the user/docs split policy)
│   ├── STRUCTURE.md                   # This file
│   └── ONBOARDING.md                  # Onboarding architecture: surfaces, layering laws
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
│   │   ├── secrets.go                 # secrets edit|encrypt|decrypt|check|backup
│   │   ├── provision.go               # provision vps|homelab [--bootstrap]
│   │   └── version.go                 # version command
│   ├── app/                           # the workflow layer (headless: no ui/forms/huh/cobra/viper)
│   │   ├── app.go                     # Session (resolved run) + the UI port every front end implements
│   │   ├── risk.go                    # risk policy: Risk, gate builders, Approve
│   │   ├── deploy.go                  # DeployUp/Down/Destroy/Restart/Ps/Health/EnvSetup/Bootstrap performers
│   │   ├── secrets.go                 # SecretsEdit/Decrypt/Check/Backup performers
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
│   │   ├── bootstrap.go               # first-startup step registry (automated steps only; human checks live in the sign-off guide)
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
│   │   ├── bootstrap.go               # first-startup automated steps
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
│   │   ├── backup.go                  # Service.Backup/PlanBackup: the out-of-band tar bundle (keys, vault copies, backup creds)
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
│           ├── env.go                 # env list/get tables, status header, secrets audit rows, backup routine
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
│   ├── e2e/                           # Playwright integration suite (README inside)
│   └── integration/                   # Reserved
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
or `prod`); there is no third, custom, or renamed environment (`internal/env/types.go`,
`internal/project/presets.go`).

| Environment | Purpose                             | Protected |
| ----------- | ----------------------------------- | --------- |
| `dev`       | Local development                   | No        |
| `prod`      | VPS hosting (public ingress)        | Yes       |
| `homelab`   | Family cloud on a box you own (LAN) | Yes       |

Two engine invariants contributors must not break:

- **Restore is env-confined**: `restore -e <env>` restores that env's own backup
  into its primary volumes; cross-env primary restores are refused at the service
  layer. The only cross-env path is `restore verify --from <env>`, which pours any
  env's backup into dev's disposable `_restored` volumes (that verb pair disables
  the global `--env/-e` in favor of `--from`).
- **A `-e <env>` not defined in `project.yaml` fails at config load** — profiles
  are not mintable at runtime.

Hosting-model semantics and the user flow for switching models are operator
documentation: [domuscloud.cc/docs/reference/environments](https://domuscloud.cc/docs/reference/environments/).

## Secrets Plumbing

The tooling uses **[SOPS](https://github.com/getsops/sops) + [age](https://age-encryption.org/)**:
secrets are encrypted at rest in Git and decrypted at deploy time. The design facts
a contributor needs:

1. **Encrypted secrets** live in `deploy/env/secrets.<env>.enc.yaml` — committed,
   read/written **directly** by the CLI (`internal/secrets`, `internal/env/secrets.go`).
   This is the only secrets file the tooling touches.
2. **Age keys** live in `.sops/<env>/keys.txt` — gitignored, one per environment;
   `.sops.yaml` holds the recipient rules (`internal/env/secrets.go`). The vault
   schema — requiredness, purpose, and seed function per key — is
   `internal/env/requirements.go`; `domus secrets check` audits through
   `internal/env/audit.go`.
3. **`.env.<env>` files** carry only non-secret configuration and never a credential.
4. `secrets/<env>/secrets.yaml` is **legacy** — the CLI no longer writes plaintext
   working copies; the folder stays gitignored for backwards compatibility.
5. `deploy setup -e <env>` **activates** an env already in `project.yaml` (it cannot
   mint names): generates the age key, registers the recipient, bootstraps the
   encrypted file with fresh random values (e.g. `AUTHELIA_OIDC_KEY` is generated
   as an RSA key, not left blank).

### Deploy Flow

```
domus deploy up -e dev
  1. Load .env.dev (non-secret config)
  2. Decrypt secrets.dev.enc.yaml → export as env vars
  3. Run docker compose up (containers receive secrets via env vars)
  4. Plaintext secrets exist only in memory during deploy
```

For remote environments the principles apply to the remote: the export lines are
streamed into the remote shell's stdin (`sh -s`), never ssh argv, so `ps`
is empty of values on both machines; an interactive `deploy shell` stages
them on the target's tmpfs (RAM, 0600, deleted on exit) instead. The
primitive lives in `internal/command/ssh.go` (`SecretScript`,
`SSH.RunPipeline`, `SSH.Put`).

The operator-facing flows (editing, key backups, lost-key recovery) are at
[domuscloud.cc/docs/how-to/manage-secrets](https://domuscloud.cc/docs/how-to/manage-secrets/).

## Directory Purposes

### `/cmd/domus` + `/internal/cli` + `/internal/app` + `/internal/ui`

The `domus` operations CLI (Cobra + Viper + Lipgloss). All product-operations
commands run through it, in styled (default) or plain (`--plain`) mode.
The split inside the binary: `internal/cli` is cobra wiring and the
terminal front end, `internal/app` holds the workflows (headless), and
`internal/ui` + `internal/ui/views` hold all terminal presentation — see
`docs/ONBOARDING.md` for the layering laws. The verb inventory lives in
the README's command map and, authoritatively, in `domus --help`.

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
  its `tag` job computes the next version with svu, pushes the release tag
  with `GITHUB_TOKEN`, and dispatches `release.yml` on that tag
  (`workflow_dispatch` is one of the documented trigger exceptions for
  `GITHUB_TOKEN` events; no PAT secret lives in this repo)
- **`release.yml`** — Release pipeline using GoReleaser; triggered by the
  dispatch from the `tag` job in `main-cicd.yml` (or a human tag push; tag
  deletions are skipped). Dispatched runs carry the tag as `github.ref`, so
  each artifact's cosign identity stays
  `release.yml@refs/tags/vX.Y.Z` — from v0.55.0 onward; earlier releases
  were signed with the `refs/heads/main` identity

## Deployment Transport Internals

Local operations (the `dev` environment, and anything run with `--local`) go through
the [Docker Compose SDK](https://docs.docker.com/compose/compose-sdk/)
(`github.com/docker/compose/v5`) instead of shelling out to the `docker compose` CLI.
The SDK provides a Go-native API for loading, validating, and managing Compose
projects, and `internal/compose` wraps it, accepting environment variables as a
`map[string]string` passed to compose-go during project loading for variable
interpolation.

Remote operations (`prod` and `homelab`, which have a `remote_host`) run the plain
`docker compose` CLI **over SSH** on the target machine — the CLI decrypts secrets
locally on the ops machine and streams them into the remote compose invocation
through the SSH channel's stdin (never process arguments, never target disk; see
`Deploy Flow` above), so the target never holds the age key (the repo sync
deliberately excludes `.sops/`).

### Environment Variable Resolution

Values are resolved from two sources and merged by `internal/env.Loader` into a
single `EnvConfig`:

1. **`.env` files** (`deploy/env/.env.<name>`) — generated, plain-text non-secret configuration
2. **SOPS-encrypted secrets** (`deploy/env/secrets.<name>.enc.yaml`) — sensitive values decrypted at runtime

`cfg.ToEnvVars()` yields the flat map Docker Compose interpolates against:

```go
loader := env.NewLoader(runner, root)
cfg, err := loader.Load(ctx, env.EnvDev)
if err != nil {
    return err
}

cm, err := compose.NewManager(root)
if err != nil {
    return err
}

err = cm.Up(ctx, "dev", cfg.ToEnvVars())
```

### Edge Identity (Caddy → Authelia)

Nothing talks to Authelia except Caddy: the portal and every forward-auth
subrequest arrive over the compose network, so Authelia's raw TCP view shows
ONE peer — Caddy's container IP — for the entire internet. Left unhandled,
`regulation` (3 retries, 15-minute bans) would key on that single address:
three mistyped passwords anywhere would lock every human out of the whole
stack, and audit logs could never name the actual source.

`authelia/configuration.yml.tmpl` therefore declares `server.client_ip.trusted_proxies`
over the RFC1918 ranges. Semantics:

- **Only connections arriving from those CIDRs may assert a client IP via
  `X-Forwarded-For`** (which Caddy's `reverse_proxy` sets); everything else
  falls back to the socket address. This is the "never trust client headers"
  rule, with trust placed on the one hop you own.
- **Why all of RFC1918:** domus does not pin compose subnets, and Docker
  allocates user networks from the daemon's pools — `172.16.0.0/12` by
  default, `192.168.x`/`10.x` on hosts with custom `default-address-pools`.
  Enumerating the union keeps the config honest across operator setups.
- **Why that is safe to trust:** Authelia publishes no host port; the only
  peers that can reach `authelia:9091` from those ranges are this stack's
  own containers. Inside the network, Caddy is the only ingress.
- **Accepted residual:** Caddy appends to a client-supplied
  `X-Forwarded-For`, so a sophisticated attacker can rotate the
  left-most claimed IP to dodge regulation bans (or aim a ban at a random
  address). Regulation is a speed bump — password policy and TOTP are the
  wall — and the pre-fix state (guaranteed family-wide lockout per bot
  sweep) was strictly worse. A future hardening can have Caddy overwrite
  the header (`header_up X-Forwarded-For {remote_host}`) to make the chain
  unforgeable at its root.

The shape is locked by `TestAutheliaTrustsTheEdge` (internal/render), which
renders all three environments and asserts the keys and ranges survive.

### The Project Manifest

`project.yaml` is the operator's file: `domus init` creates it and `domus upgrade`
re-syncs the generated tree without touching it. `internal/config/validate.go` manages validation.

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

There are two distinct answers, and contributors need the first one:

- **A new bundled service** is a change to this repo: the embedded compose
  templates (`internal/assets/templates/docker/`), its config templates, the
  `manifest.yaml` mapping, presets in `internal/project`, and a `project.sample.yaml`
  addition — plus `domus env generate --check --all` staying green in CI.
- **A user's own app** needs no code here at all: it is routed via
  `external_services` in `project.yaml` onto the shared `<project-slug>-edge`
  network, owning its auth, DB, secrets, and backups. The semantics (presence =
  exposed, never behind Authelia, `502` until the stack is up) are tested against
  `internal/config` validation; operator steps live at
  [domuscloud.cc/docs/how-to/deploy-an-environment](https://domuscloud.cc/docs/how-to/deploy-an-environment/).
