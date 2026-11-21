# Environment Profiles Guide

Domus supports three deployment profiles: **development**, **homelab**, and **production**. Each profile is optimized for its specific use case.

## Choosing a hosting model — pick one

A project hosts its family cloud in exactly one place: **at home** or **on a
public VPS**. `domus init` asks this on its second screen — right after
**Your project** (project slug and name) — and generates `dev` plus that
single hosting environment; two hosting envs in one project means two boxes
pretending to be the same family cloud.

|                 | **homelab**                                                            | **prod (VPS)**                                    |
| --------------- | ---------------------------------------------------------------------- | ------------------------------------------------- |
| Hardware        | A box you own, on your LAN                                             | A rented public server                            |
| TLS             | deSEC **DNS-01** — no open ports needed, works behind CGNAT            | Let's Encrypt **HTTP-01** — requires ports 80/443 |
| Auth posture    | One-factor (the network is yours; HTTPS anyway)                        | Strict two-factor + 12-char passwords             |
| Backups         | Off-site (restic) **+ local copy** on a mounted disk                   | Off-site only                                     |
| Resource limits | Sized from your expected user count (`small`/`medium`/`large` presets) | Same tiers                                        |

`dev` exists in both worlds: always localhost, self-signed TLS, mailpit, no
backup schedules. Moving home → VPS (or back) later is just a re-run of
`domus init` choosing the other profile — the wizard pre-fills each prompt
from the matching environment when project.yaml has one, else from another
existing environment, and every kept or typed value is validated on the
spot. One project, one home at a time.

## Quick Start

```bash
# Development (local testing)
domus deploy up -e dev

# Homelab (a box you own, on your LAN — no public ingress)
domus deploy up -e homelab

# Production (live deployment)
domus deploy up -e prod
```

## Why HTTPS Everywhere (Even in Development)

This stack uses **Authelia** as a centralized SSO/OIDC provider. All services (Immich, Seafile, Radicale) delegate authentication to Authelia — they don't manage their own users.

Authelia v4.38 **hard-rejects HTTP connections**. It requires `https://` for:

- **Session cookies** — Authelia refuses to set cookies over insecure connections
- **OIDC redirects** — redirect URIs must use `https://` scheme
- **Forward-auth** — Authelia returns `400 Bad Request` for any `http://` target URL

There is no configuration flag to disable this requirement. Attempting to run in HTTP-only mode causes Authelia to fail startup with:

```
Target URL 'http://photos.dev.home/' has an insecure scheme 'http', only the 'https' and 'wss' schemes are supported
```

### What this means for development

- Caddy uses `tls internal` to generate self-signed certificates automatically
- You must trust Caddy's internal CA on each client machine
- The Seafile desktop client workaround (`--ignore-certificate-errors`) exists because its embedded Chromium rejects self-signed certs during SSO

### Staging on a NAS (local network)

A NAS or home server is exactly the **homelab** profile's case: with the domain on
deSEC, DNS-01 issuance needs no open ports at all — even behind CGNAT — and LAN
clients resolve the real hostnames to the private IP via your router's DNS (off-LAN
devices join over WireGuard). Pick `homelab` in `domus init` and deploy as usual.

If you only want a throwaway test before committing to a domain, use `dev`: same
stack, `tls internal` self-signed certs, hosts-file resolution, and mailpit.

HTTP-only is not viable in any profile because Authelia would refuse to start.

## Profile Comparison

| Feature                  | Development   | Homelab                | Production           |
| ------------------------ | ------------- | ---------------------- | -------------------- |
| **Purpose**              | Local testing | Home server on the LAN | Live deployment      |
| **Restart Policy**       | Manual        | Automatic              | Automatic            |
| **Logging Level**        | Debug         | Info                   | Warn                 |
| **Resource Limits**      | None          | Tiered by user count   | Tiered by user count |
| **Backups**              | Disabled      | Daily + local copy     | Daily (off-site)     |
| **2FA Required**         | No            | No (one-factor LAN)    | Yes                  |
| **Domain**               | dev.home      | homelab.example.net    | domain.com           |
| **SSL**                  | Self-signed   | deSEC DNS-01           | Let's Encrypt        |
| **Database Performance** | Minimal       | Default                | Optimized            |
| **Memory Usage**         | Low           | Default                | Optimized            |

## Development Environment

### Purpose

- Local testing and development
- Rapid iteration
- Debugging and troubleshooting
- Reduced resource requirements

### Features

- ✅ Debug logging enabled
- ✅ Caddy admin API exposed (port 2019)
- ✅ Services don't auto-restart on failure
- ✅ Manual backup triggers only
- ✅ Minimal database configuration
- ✅ Reduced worker counts

### Setup

#### 1. Configure DNS Resolution (hosts file)

To access services via `.dev.home` domains, the resolution must be set up within the local network:

If the `.dev.home` loopback to localhost is set up at the router level there aren't any further steps, otherwise you can set up the domains in your system's hosts file`.

```bash
# Linux/macOS
echo "127.0.0.1   auth.dev.home calendar.dev.home contacts.dev.home photos.dev.home drive.dev.home wiki.dev.home accounting.dev.home shopping.dev.home" | sudo tee -a /etc/hosts
```

#### 2. Generate Secrets and Deploy

```bash
# Encrypted secrets are committed; edit them in place (SOPS decrypts to $EDITOR
# and re-encrypts on save). Back up .sops/dev/keys.txt — losing it is unrecoverable.
domus secrets edit -e dev
domus deploy up -e dev
```

#### 3. Access Services

**Via Reverse Proxy (with Authelia):**

- Auth: https://auth.dev.home/
- Photos: https://photos.dev.home/
- Calendar: https://calendar.dev.home/
- Drive: https://drive.dev.home/

**Via Reverse Proxy (no Authelia — self-managed external apps):**

- Any `external_services` hostname (e.g. https://app.dev.home/) — needs
  `docker network create <project-slug>-edge` on this machine and the app's own dev stack
  attached to it; otherwise the edge returns `502` on that host only

**Direct Access (no auth, for quick testing):**

- Radicale: http://localhost:5232
- Immich: http://localhost:2283
- Seafile: http://localhost:8000

### Common Development Tasks

```bash
# View all logs
domus deploy logs -e dev

# View specific service logs
domus deploy logs authelia -e dev
domus deploy logs immich-server -e dev

# Open shell in service
domus deploy shell authelia -e dev

# Manually run backup
docker compose -f docker-compose.yml -f docker-compose.dev.yml \
  exec restic-scheduler restic backup /data/immich

# Stop services (preserves data)
domus deploy down -e dev

# Destroy everything and start fresh
domus deploy destroy -e dev
domus deploy up -e dev
```

### Resource Usage

Expected resources on 2GB system:

- Caddy: ~50MB
- Authelia: ~100MB
- Radicale: ~30MB
- Immich (server): ~300MB
- Immich (DB): ~200MB
- Immich (Redis): ~100MB
- Seafile: ~150MB
- Seafile (DB): ~100MB
- **Total**: ~1.0GB (plenty of headroom for testing)

Every service also carries a hard cap from `environments.dev.compose.resources`
(see *Performance Tuning → Development* below): the dev stack is the exact
stack the CI e2e job boots alongside Chromium on a 7 GB GitHub runner, and the
caps exist so nothing can balloon into the browser's memory.

## Homelab Environment

### Purpose

- A box you own, serving the family cloud on your LAN
- deSEC dynamic DNS with DNS-01 TLS challenges — **no ports opened to the internet**
  (works behind CGNAT), wildcard certs cover every subdomain
- Real hostnames resolve to the private IP via router DNS; off-LAN devices join over
  a WireGuard tunnel
- Suitable for any home server or NAS-class hardware

### Features

- ✅ deSEC DNS-01 TLS (wildcard certificates, no public ingress)
- ✅ Automatic restart on failure
- ✅ Daily automated backups to B2 **plus a local copy** on a mounted disk
- ✅ Info-level logging
- ✅ Resource limits sized from your expected user count (hardware you own still sets the ceiling)
- ✅ One-factor auth — the network is yours; HTTPS everywhere anyway

### Setup

```bash
# 1. Configure deSEC DNS (see DEPLOYMENT.md)

# 2. Generate secrets
domus secrets edit -e homelab

# 3. Deploy
domus deploy up -e homelab

# 4. Monitor deployment
domus deploy health -e homelab
```

### Access Services

- Auth: https://auth.homelab.example.net/
- Photos: https://photos.homelab.example.net/
- Calendar: https://calendar.homelab.example.net/
- Drive: https://drive.homelab.example.net/
- Wiki: https://wiki.homelab.example.net/
- Accounting: https://accounting.homelab.example.net/
- Shopping: https://shopping.homelab.example.net/
- Any `external_services` hostname (e.g. https://app.homelab.example.net/) — your own stack, joined
  via the `<project-slug>-edge` network, no Authelia SSO by design; create it once on this host before deploy

## Production Environment

### Purpose

- Live family cloud deployment
- Maximum security and reliability
- Optimized performance
- Daily automated backups
- Monitoring and alerts

### Features

- ✅ Strict resource limits (sized by user-count tier; fits a 2GB VPS)
- ✅ Warn-level logging only
- ✅ Daily backups (schedule from `backup.daily_schedule` in `project.yaml`; the cron
  runs in the scheduler's `app_timezone`, data stays UTC)
- ✅ Off-site backups only (B2 — the local-copy tier is a homelab feature)
- ✅ Aggressive backup retention
- ✅ Memory optimizations
- ✅ Database performance tuning
- ✅ Caddy admin API disabled
- ✅ 2FA enforcement

### Pre-Deployment Checklist

- [ ] Domain DNS points to server IP
- [ ] Backblaze B2 account created
- [ ] B2 bucket and credentials generated
- [ ] SMTP credentials obtained
- [ ] SSH keys configured (no password access)
- [ ] Firewall rules configured
- [ ] Backup restore procedure tested
- [ ] 2GB RAM minimum verified
- [ ] 2 CPU cores minimum verified
- [ ] 50GB storage minimum verified

### Setup

```bash
# 1. Prepare VPS (see DEPLOYMENT.md)

# 2. Generate secrets
domus secrets edit -e prod

# 3. Deploy to production
domus deploy up -e prod

# 4. Monitor deployment
domus deploy health -e prod
domus deploy logs -e prod
```

### Production Monitoring

```bash
# Check all services
domus deploy health -e prod

# Monitor resource usage
docker stats --no-stream

# View recent errors
domus deploy logs -e prod | grep -i error

# Check backup status
domus deploy logs restic-scheduler -e prod | tail -50

# Verify database connectivity (run on the server)
docker compose exec postgres pg_isready
docker compose exec seafile-db healthcheck.sh --connect
```

### Production Maintenance

**Daily:**

- [ ] Monitor backup completion (check logs)
- [ ] Monitor disk space

**Weekly:**

- [ ] Review error logs
- [ ] Check backup integrity
- [ ] Verify SSL certificate status

**Monthly:**

- [ ] Test restore procedure
- [ ] Review access logs
- [ ] Update backup passwords

**Quarterly:**

- [ ] Full security audit
- [ ] Performance review
- [ ] Update Docker images

### Disaster Recovery

Use the CLI — it wires the compose files, gates confirmations, and keeps each
environment's restores inside that environment:

```bash
# Browse snapshots
domus backup list -e prod

# Restore the latest (or a pinned) snapshot into prod's primary volumes (overwrite)
domus restore -e prod
domus restore -e prod 4f3a2b91

# Rehearse first, without touching live data: restores into dev's disposable
# _restored volumes, brings the stack up for inspection
domus restore verify --from prod
domus restore verify destroy
```

Full teardown/restore cycle: `domus deploy down -e prod` → `domus restore -e prod` →
`domus deploy up -e prod`. Raw `restic restore` inside the `restic-scheduler`
container (`domus deploy shell restic-scheduler -e prod`) is available for selective
surgery — see DEPLOYMENT.md "Restore Procedures".

## Environment Switching

### Move from Dev to a Hosting Environment

```bash
# DO NOT directly move data. Instead:

# 1. Deploy a fresh hosting environment (prod or homelab)
domus deploy up -e prod

# 2. Seed production users — users live in LLDAP, not Authelia config.
#    Declare them under lldap.users in project.yaml, regenerate, deploy,
#    and run the seed (or create them in the LLDAP web UI).
domus env generate -e prod
domus deploy up -e prod
domus deploy bootstrap -e prod   # offers lldap-admin, seafile-restart, photos-admin, backup-init

# 3. Test all services in production
curl -I https://auth.yourdomain.com
curl -I https://photos.yourdomain.com
# If you route any external_services hostnames, probe them too (502 until their own stack is up):
curl -I https://app.yourdomain.com
```

### Move between Homelab and VPS

That is a hosting-model change, not a config tweak: re-run `domus init` and pick the
other profile (the wizard pre-fills from the matching environment) and deploy there.
Note that `domus restore` deliberately confines each environment to its own backup
repository — there is no cross-env primary restore — so family data itself moves via
the apps' own import/export tools (or starts fresh). Rehearse the old environment's
backups anytime with `domus restore verify --from <env>` before pulling the plug.
One project, one home at a time.

## Configuration Management

### Environment Files

Each profile has its own generated env file:

```bash
deploy/env/.env.dev       # Development environment
deploy/env/.env.homelab   # Homelab environment
deploy/env/.env.prod      # Production environment
```

These files carry **no secrets** (the header says so — every credential comes from
SOPS-encrypted `deploy/env/secrets.<env>.enc.yaml` at deploy time) and are
**generated from `project.yaml`** — safe to commit, never hand-edit (a `GENERATED`
header marks them, and drift fails CI).

### Changing Configuration

There is no hand-edited override path: every value a generated file carries comes
from `project.yaml` (shared block + per-environment overrides), including per-service
`compose.resources`, image tags, schedules, and `external_services` routing.

```bash
$EDITOR project.yaml
domus env generate -e <env>   # or --all
git diff && git commit
domus deploy up -e <env>
```

## Troubleshooting by Environment

### Development Issues

**Services keep crashing:**

```bash
# Dev services don't auto-restart
domus deploy logs -e dev <service>
# Fix issue, then manually restart:
docker compose restart <service>
```

**Out of memory:**

```bash
# Dev services are capped (environments.dev.compose.resources in project.yaml)
docker stats --no-stream
# A container hitting its cap during startup (immich jobs, KitchenOwl's first
# migration, …): raise that service in project.yaml, never hand-edit the
# generated compose file. Then:
domus env generate -e dev && domus deploy up -e dev
```

### Production Issues

**Resource exhaustion:**

```bash
# Prod has strict 2GB limits
docker stats --no-stream
# Identify resource hog:
docker inspect $(docker ps -q) | grep -A 2 Memory
# If persistent, scale down image storage or upgrade VPS
```

**Backup failing:**

```bash
# Check B2 credentials (decrypted from the SOPS file)
domus secrets decrypt -e prod -y | grep B2_ACCOUNT_ID
# Verify bucket exists
# Test connectivity:
docker compose exec restic-scheduler restic snapshots
```

## Performance Tuning

All knobs live in `project.yaml` (then `domus env generate -e <env>` + redeploy) —
never in the generated compose files.

### Development

Two deliberate knobs ship in the sample, sized for the CI e2e job (whole
stack + Playwright on a 7 GB runner — see `tests/e2e/README.md`, "CI
Reliability"):

```yaml
# project.yaml — environments.dev
immich_machine_learning: false # renders machineLearning.enabled into immich.json;
                               # with IMMICH_CONFIG_FILE mounted this file is the
                               # only settings authority (the admin API refuses updates)
compose:
  resources: # per-service caps; services absent here stay uncapped
    immich-server: { memory: 1G, cpus: '1.0' }
```

For a local demo of smart search or face recognition, set
`immich_machine_learning: true`, raise `immich-machine-learning` to 1G, and
`domus env generate -e dev && domus deploy up -e dev`.

### Homelab & Production

Tiers are sized by expected user count during `domus init`; the resulting keys are
visible per environment under `compose:`:

```yaml
# project.yaml — environments.<env>.compose / environments.<env>
compose:
  shared_buffers: 128MB # PostgreSQL tuning for large photo libraries
  valkey_memory: 512mb # cache ceiling (prod: 256mb on tight VPS)
  immich_node_options: --max-old-space-size=1024
  resources: # per-service memory/cpus limits
    immich-server: { memory: 2G, cpus: '2.0' }
immich_workers: 2 # preview/thumbnail worker counts
immich_machine_learning: false # omit = ML on; only dev ships it off for the CI e2e memory budget
```

For a memory-starved VPS, drop the limits a tier and raise it when `docker stats`
shows headroom; for high photo churn, raise `immich_workers` first.

## Cost Analysis

| Environment | Cost                              | Purpose                               |
| ----------- | --------------------------------- | ------------------------------------- |
| Dev         | Free                              | Local testing                         |
| Homelab     | Hardware (one-time) + domain & B2 | Family cloud on a box you already own |
| Production  | $10-20/month VPS                  | Live family cloud                     |

**Running cost: ~$11-20/month** (domain + Backblaze B2, plus the VPS rental in the
prod model); homelab amortizes the box you own instead.

## References

- [Docker Compose Documentation](https://docs.docker.com/compose/)
- [Environment Variables in Compose](https://docs.docker.com/compose/environment-variables/)
- [Compose Override Files](https://docs.docker.com/compose/extends/)

## Architecture

### Docker Compose: SDK locally, CLI over SSH remotely

Local operations (the `dev` environment, and anything run with `--local`) go through
the [Docker Compose SDK](https://docs.docker.com/compose/compose-sdk/)
(`github.com/docker/compose/v5`) instead of shelling out to the `docker compose` CLI.
The SDK provides a Go-native API for loading, validating, and managing Compose
projects, and `internal/compose` wraps it, accepting environment variables as a
`map[string]string` passed to compose-go during project loading for variable
interpolation.

Remote operations (`prod` and `homelab`, which have a `remote_host`) run the plain
`docker compose` CLI **over SSH** on the target machine — the CLI decrypts secrets
locally on the ops machine and injects them into the remote compose invocation as
environment variables, so the target never holds the age key.

### Environment Variable Resolution

Environment variables are resolved from two sources:

1. **`.env` files** (`deploy/env/.env.<name>`) — generated, plain-text non-secret configuration
2. **SOPS-encrypted secrets** (`deploy/env/secrets.<name>.enc.yaml`) — sensitive values decrypted at runtime

The `internal/env.Loader` reads both sources and merges them into a single `EnvConfig`. Call `cfg.ToEnvVars()` to get a flat map suitable for Docker Compose interpolation.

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
