# Domus Deployment Guide

Domus deploys the same stack to two hosting models, picked once per project with
`domus init` (see [ENVIRONMENTS.md](ENVIRONMENTS.md) for the full comparison):

- **Homelab** — a box you own on your LAN. deSEC **DNS-01** TLS (no open ports needed,
  works behind CGNAT), one-factor auth, off-site backups **plus** a local copy.
- **Production (VPS)** — a rented public server. Let's Encrypt **HTTP-01**, strict
  two-factor, off-site backups only, tight resource limits.

A `dev` environment is always generated alongside whichever hosting model you pick;
this guide covers the hosting environments. Throughout, commands use `-e <env>` —
`homelab` or `prod`. One project, one home at a time.

## Prerequisites

### Common to both environments

- A domain name (ideally on deSEC; any provider works for the VPS model)
- An ops machine (your laptop / control node / bastion) with the
  [`domus` CLI](../README.md#installing-the-cli), [mise](https://mise.jdx.dev),
  `git`, and `rsync`. One `domus control install` per project realizes the
  pinned `sops`, `age`, and `ansible-core` from the generated `mise.toml`
  (see [Preparing the Control Node](../README.md#preparing-the-control-node))
- SMTP credentials (Gmail, Mailgun, etc.)
- A Backblaze B2 account for off-site backups
- Optional self-managed external apps you want to route: a shared external Docker
  network, created once per host — `docker network create <project-slug>-edge`
  (manual by design; see "External stacks" below)

### Production (VPS)

- Ubuntu 24.04 LTS+ VPS (2GB RAM, 2 CPU, 50GB storage minimum)
- Root SSH access on port 22 (for the provisioning bootstrap)
- Ports 80/443 reachable — HTTP-01 issuance requires public ingress
- DNS: `A`/`AAAA` records for `yourdomain.com` and every service subdomain pointing at
  the VPS **before the first deploy**

### Homelab

- An Ubuntu 24.04 LTS+ machine on your LAN (2GB/2CPU is the floor; homelab is typically
  sized by the hardware you already own)
- Root SSH access on port 22 (for the provisioning bootstrap)
- A deSEC account + API token — `caddy-desec` completes DNS-01 challenges through the
  deSEC API, so **no ports need opening**
- LAN DNS: your router's DNS/DHCP (or a hosts file) must resolve every
  `*.<homelab-domain>` to the box's private IP. Off-LAN devices reach it over a
  WireGuard tunnel — same names, same private IPs (see README "DNS-01 & LAN / remote access")
- Optional, for the local backup copy: an NFS share (e.g. a NAS folder) the playbook
  can mount; configure via `backup.local_copy` + `compose.local_backup_mount` in `project.yaml`

## 1. Create the Project

There is no template repository to clone: the release binary embeds the payload
(templates + static deploy files), and your project is only what the CLI generates.

```bash
mkdir -p ~/my-homecloud && cd ~/my-homecloud
domus init                       # interactive wizard writes project.yaml (the source of truth)
domus env generate --all         # render deploy/ (compose files, Caddyfile, Authelia config,
                                 # .env files, Ansible trees, LLDAP bootstrap JSON, inventories)
                                 # — including mise.toml, the pinned control-node toolchain
domus control install            # realize it: sops/age/ansible-core via mise, git/rsync via
                                 # your package manager (see README "Preparing the Control Node")
domus deploy setup -e <env>      # age key (.sops/<env>/keys.txt) + SOPS-encrypted secrets file
domus secrets edit -e <env>      # fill in DB/OIDC/SMTP secrets, B2 credentials,
                                 # DESEC_TOKEN (homelab), etc.
```

Keep the result in a git repo on your ops machine. Commit `project.yaml`, the generated
`deploy/` files, and `deploy/env/secrets.<env>.enc.yaml` (it is SOPS-encrypted).
**Never commit `.sops/`** — the age identity keys are gitignored and must be backed up
out-of-band (losing one makes an environment's secrets permanently unreadable).

When deploying from the target server itself instead of a bastion, provision the age key
out-of-band there and use `domus deploy up -e <env> --local`.

## 2. Configure SSH for Remote Hosts

Remote deploys (`prod` and `homelab` both have a `remote_host`) run `rsync` + `docker compose`
over SSH, so both environments need entries in your `~/.ssh/config` matching `remote_host`,
`remote_user`, and `remote_port` in `project.yaml`:

```ssh
# Homelab — LAN address, standard port
Host 192.168.1.10
  ControlMaster auto
  ControlPersist 10m
  ControlPath ~/.ssh/cm-%r@%h:%p
  Port 22
  User cloud-admin

# Production (VPS) — public address, hardened port after provisioning
Host vps.example.net
  ControlMaster auto
  ControlPersist 10m
  ControlPath ~/.ssh/cm-%r@%h:%p
  Port 77
  User cloud-admin
```

**Why this is required:**

- `ControlMaster`/`ControlPersist`/`ControlPath` enable SSH connection multiplexing; the
  deploy CLI executes many short commands over SSH, and persistent connections make
  repeated deploys dramatically faster
- The homelab host usually keeps the default port 22 (it sits behind your router); the
  VPS playbook moves SSH to a custom port — use whatever `remote_port` you set

**Verify SSH access:**

```bash
ssh cloud-admin@192.168.1.10          # Homelab
ssh cloud-admin@vps.example.net -p 77 # Production (VPS)
```

## 3. Provision the Server (Ansible)

`domus env generate` renders an Ansible tree per hosting environment —
`deploy/provision/vps/ansible/` and `deploy/provision/homelab/ansible/` — with the
inventory (`inventory.ini`) already wired to your `remote_host`/`remote_user`/`remote_port`.
Run provisioning **before the first deploy**; both playbooks assume root SSH on port 22
the first time:

```bash
domus provision vps --bootstrap      # or: domus provision homelab --bootstrap
domus provision vps                  # subsequent runs, on the configured port
domus provision homelab
```

### What the VPS playbook does

Full public-internet hardening:

- System updates
- Admin user creation (disables root login)
- SSH hardening (key-only, custom port)
- UFW firewall (ports 80, 443, old + new SSH)
- Fail2Ban brute-force protection
- Docker + Docker Compose installation
- SOPS + age, Go, deployment tooling
- ClamAV antivirus
- Automatic security updates
- Sysctl kernel hardening
- Lynis security audit

After provisioning, reconnect on the new SSH port and reflect it in `~/.ssh/config`
(and keep `remote_port` in `project.yaml` matching):

```bash
ssh cloud-admin@<VPS_IP> -p 77
```

### What the homelab playbook does

The box is on your LAN, behind NAT — there is nothing to brute-force from the outside —
so the homelab playbook deliberately omits UFW, Fail2Ban, ClamAV, and the SSH port move:

- System updates
- Admin user creation with sudo
- SSH setup (authorized key from the ops machine, `MaxAuthTries 3`)
- Docker, SOPS + age, Go, deployment tooling
- Lynis security audit
- NFS backup mount for the local backup copy (`/etc/fstab` entry, mount point)

## 4. Configure Files

Operational values live in **`project.yaml`** — never hand-edit the generated
`deploy/` files (Caddyfile, Authelia config, `.env.*` carry a `GENERATED`
header and the payload sync treats edits as conflicts):

```bash
$EDITOR project.yaml              # domain, TLS mode, SMTP, admin emails, users, backups,
                                  # remote_host/user/port, resource limits, schedules
domus env generate -e <env>       # re-render this env's deploy/ files (--all for every env)
git diff && git commit            # review, then record
```

User/group definitions are declarative too: `lldap.users` / `lldap.groups` render into
`deploy/configs/lldap/bootstrap/<env>/` on every `env generate`.

## 5. Deploy

```bash
domus deploy up -e <env>          # homelab or prod
```

What happens under the hood (both environments): the CLI rsyncs the project to
`remote_dir`, decrypts secrets **locally on the ops machine**, and injects them into the
remote `docker compose up -d` as environment variables over SSH. The target server never
holds the age key — the repo sync deliberately excludes `.sops/`. `dev` (no
`remote_host`) simply pulls and starts the stack on the machine you run the CLI on.

Before the first deploy:

- **prod** — DNS records must already point at the VPS so HTTP-01 issuance succeeds
- **homelab** — `DESEC_TOKEN` must be set in the secrets file; LAN DNS must resolve the
  wildcard; certs issue via DNS-01 without any inbound ports

**Verify:**

```bash
domus deploy health -e <env>
domus deploy logs -e <env>

curl -I https://auth.<domain>          # <domain> from project.yaml
curl -I https://calendar.<domain>
curl -I https://photos.<domain>
curl -I https://drive.<domain>
```

In homelab these resolve to the box's private IP (router DNS or WireGuard); in prod they
resolve to the VPS.

## 6. Configure Backups (B2 & Restic)

1. Create a Backblaze B2 account and a bucket (e.g., `family-cloud-<env>` — separate
   repositories per environment are strongly recommended).
2. Create an Application Key with **Read and Write** access to that bucket.
3. Store the credentials (`B2_ACCOUNT_ID`, `B2_ACCOUNT_KEY`, `RESTIC_PASSWORD`) via
   `domus secrets edit -e <env>` — these are the values `domus deploy setup` left for you.
4. Set the repository URL in **`project.yaml`** under `restic.repository` (never in the
   generated `.env.<env>`), then re-render:

   ```yaml
   restic:
     enabled: true
     repository: b2:family-cloud-homelab
   ```

   ```bash
   domus env generate -e <env> && domus deploy up -e <env>
   ```

5. **Initialize the Restic repository — once per environment** (part of the
   onboarding runner; `domus backup run` will point you here if the repo
   doesn't answer yet):

   ```bash
   domus deploy bootstrap --step backup-init -e <env>
   ```

   By hand, the equivalent is:

   ```bash
   domus deploy shell restic-scheduler -e <env>
   restic init
   ```

   (The running container already carries the SOPS-injected `RESTIC_*` variables from
   the deploy, so no manual exports are needed. On the server itself, an equivalent
   plain `docker compose ... exec restic-scheduler restic init` with the env file and
   overlay works too. `restic init` refuses to clobber an existing repository, so the
   step is safe to re-run.)

**Important:**

- Automated backups run on the schedules in `project.yaml` (`backup.daily_schedule`,
  `backup.weekly_schedule`). The scheduler container carries `app_timezone`, so crons fire
  in your wall-clock time; backup data and databases are timestamped in UTC.
- **Homelab additionally keeps a local copy** when `backup.local_copy: true`: each run
  mirrors snapshots to the mount declared by `compose.local_backup_mount` (e.g. an NFS
  share wired by the homelab playbook). Prod is off-site only.
- Losing the `restic_password` means **permanent data loss** for all backups.

## 7. Post-Deploy Initialization (any environment)

The mechanical half of this section is automated by the onboarding runner:

```bash
domus deploy bootstrap -e <env>      # shows the step table, offers the open steps
domus onboard                        # or walk it as the final onboarding stage
```

`domus deploy bootstrap` seeds LLDAP from the rendered configs, restarts
Seafile after its first-run init, creates the Immich admin (the manifest's
admin-group user; the local password is asked once, never stored), and
initializes the restic repository when the environment enables backups.
Every step is create-if-not-exists — re-running converges and never
rewrites existing state. The runner belongs to onboarding: `deploy up`
never invokes it, and on a settled stack the probes read done and nothing
runs. The sections below are what the runner automates plus the human
first-runs it cannot own (passkeys, workspaces, proofs).

### LLDAP (user directory)

LLDAP is **not** exposed publicly in either environment — no subdomain exists for it.
Access the admin UI via SSH tunnel from your local machine:

```bash
ssh -L 17170:localhost:17170 cloud-admin@<host>   # <host> = remote_host of the env
```

Then open `http://localhost:17170` in your browser and log in as `admin`. The password:

```bash
domus secrets decrypt -e <env> -y | grep LLDAP_ADMIN_PASSWORD
```

**Seed initial users** from the declarative JSON configs rendered from `project.yaml`
(`deploy/configs/lldap/bootstrap/<env>/`) — `domus deploy bootstrap` runs the seed for
you; by hand:

```bash
domus deploy shell lldap -e <env>
/app/bootstrap.sh
```

To add users later, either:

- **Web UI**: Users → Create User (recommended for one-offs; `domus init` seeds the
  hosting env's `lldap.users` from your "expected users" answers, so the JSON route is
  the fully declarative one)
- **JSON configs**: add a user under `lldap.users` in `project.yaml`, run
  `domus env generate -e <env>`, deploy, and re-run the seed (`domus deploy bootstrap
  --step lldap-admin -e <env>`)

**Important:**

- The `admin` and `family` groups are a contract: they are rendered into
  `group-configs/` even when `lldap.groups` omits them, and the seed creates them.
- User passwords are stored in LLDAP's SQLite database, not in config files
- Adding/modifying users via the LLDAP UI will **not** affect existing users' passwords
- Users can reset their own passwords via email once SMTP is configured

### Authelia

Visit `https://auth.<domain>`, log in with the credentials created in LLDAP, and set up
TOTP 2FA for each user. Note the posture difference: **prod enforces two-factor** (plus a
12-char password policy); **homelab is one-factor** — the network itself is the second
factor, and HTTPS still fronts everything.

### Seafile

Seafile generates `seahub_settings.py` during first startup, overwriting the
project-managed OAuth fragment the entrypoint planted. `domus deploy bootstrap`
detects exactly that state and performs the one owed restart (`seafile-restart`
step); by hand it is:

```bash
docker restart seafile
```

Restart Seafile again after editing `seahub_oauth.py` or deliberately deleting
the Seafile volume. The admin account was created from `admin_email` in
`project.yaml` — change its password immediately.

### Per-app first runs

- **Immich** — `domus deploy bootstrap` signs up the manifest's admin-group user
  as the first admin through the setup-gated API (password asked once, never
  stored); by hand, the first user to sign in through Authelia becomes the admin
- **AFFiNE** — create the first admin via the web UI, then paste the OIDC Client ID/Secret
  once (App Settings → OIDC) because AFFiNE can't read it from env; the secret is
  `AFFINE_OIDC_SECRET` from the encrypted file
- **KitchenOwl** — first OIDC sign-in silently creates the account; follow the prompts to
  create the household
- **Radicale** — nothing to do; Caldav/Carddav clients connect with the LLDAP credentials

## OIDC Client Secrets (automatic)

No manual step is required. `domus deploy setup` already generated
`IMMICH_OIDC_SECRET`, `SEAFILE_OIDC_SECRET`, `AFFINE_OIDC_SECRET`, and
`KITCHENOWL_OIDC_SECRET` and stored them (encrypted) in
`deploy/env/secrets.<env>.enc.yaml`. At deploy time the CLI decrypts them and
injects them as environment variables, and every consumer reads the **same**
value:

- Authelia: `client_secret: '{{ env "SEAFILE_OIDC_SECRET" }}'` in
  `configuration.<env>.yml` (Authelia accepts the plaintext secret and hashes it
  internally — there is nothing to pre-hash).
- Relying parties: Immich/Seafile/AFFiNE/KitchenOwl receive the identical
  secret via their compose env vars / rendered config.

So after `deploy up`, OIDC just works — in every environment. To **rotate** a client
secret: edit the encrypted file (`domus secrets edit -e <env>`), then
`domus deploy up -e <env>` so the new value propagates to both Authelia and the
relying service. Use URL-safe base64 (`openssl rand -base64 32 | tr '+/' '-_' | tr -d '='`)
for POST-based clients to avoid `+`/`/` form-encoding issues.

> Only the AFFiNE **Client ID/Secret** is pasted into its UI once (App Settings →
> OIDC) because AFFiNE can't read it from env; the value is the same
> `AFFINE_OIDC_SECRET` from the encrypted file. Immich and Seafile are fully
> env-driven.

## Optional: External stacks (self-managed apps)

An external stack is a compose project you run and operate from **its own repository** — app,
nginx (no TLS; the edge terminates it), its own database, volumes, backup container, and secrets all
live there. Domus contributes only the Caddy site that routes a hostname to the stack's container.
There is nothing special to install here: any app you can put on the shared Docker network can be
exposed this way.

Before the first `domus deploy up` on a host that should serve the hostname, create the shared
network — its name derives from the project slug (`<project-slug>-edge`):

```bash
docker network create <project-slug>-edge   # once per host: dev machine, VPS, homelab
```

- **Intentionally manual.** The network exists only for setups that host external stacks, so it is not part of
  Ansible provisioning, mage targets, or any CLI action. If it is missing, compose fails loudly on `up` —
  that is the guard. CI is not exempt: every GitHub Actions runner is a fresh host, so the e2e workflow runs
  the documented create step itself before `deploy up` (`.github/workflows/e2e.yml`).
- **Attach from the outside:** the external stack joins `<project-slug>-edge` as an external network from its own compose
  file and publishes no host ports; nothing about it is generated or deployed from this repo.
- **Routing comes from `project.yaml`** — each `external_services` entry's `upstream` is the container/port the edge
  proxies to (e.g. `my-app-nginx:8080` on homelab/prod, the bare app container on dev). While the stack is down, the
  edge answers `502` on that hostname only.
- **Ordering:** on prod, create the app's DNS record before deploying so HTTP-01 issuance succeeds (the
  homelab wildcard DNS-01 cert already covers new subnames — no record work needed there).
- **Reach:** external services are never behind Authelia (they own their auth); in homelab they are
  LAN/WireGuard-only like everything else, in prod internet-exposed.

## Maintenance

### Daily Backup Verification

From the ops machine:

```bash
# Check backup container status
domus deploy logs restic-scheduler -e <env>

# List snapshots
domus backup list -e <env>

# Manual backup trigger
domus backup run -e <env>

# Verify repository integrity
domus backup verify -e <env>
```

For a full-stack restore through the CLI (gated confirmations, volume safety), use
`domus restore -e <env> [snapshot-id]` — restore is restricted to each environment:
the resolved env is both the backup source and the destination, and the snapshot ID is
optional, defaulting to the latest snapshot; list IDs with `domus backup list -e <env>`.
This overwrites the env's primary volumes.

To verify a backup end-to-end without touching live data, use
`domus restore verify --from <env> [snapshot-id]`: it goes one step past
`domus backup verify` (integrity only) and restores the snapshot into dev's disposable
`_restored` volumes, bringing the stack up for inspection. Tear the sandbox down with
`domus restore verify destroy`.

### Monitoring

```bash
domus deploy health -e <env>       # service health
domus deploy ps -e <env>           # container status
domus deploy logs caddy -e <env>   # edge logs
domus deploy logs authelia -e <env>

# On the host itself
docker stats --no-stream
```

### Observability (OTEL Stack)

The OTEL observability stack (Grafana, Prometheus, Loki, Tempo, OTEL Collector) runs
outside the app stack in **every** environment and is started on demand:

```bash
domus deploy otel up -e <env>

# Stop OTEL stack
domus deploy otel down -e <env>

# View OTEL logs
domus deploy otel logs -e <env> grafana   # or prometheus, loki, alloy, tempo, otel-collector
```

The app stack exports OTLP to `otel-collector:4317` whether or not the stack is running,
so you can enable monitoring later without redeploying anything.

_Note: At the time of writing, Seafile's metrics are quite underwhelming, and as such they aren't enabled nor monitored._

**Access Grafana:**

Grafana is bound to localhost only. On the dev machine open `http://localhost:3000`
directly; for homelab/prod use an SSH tunnel:

```bash
ssh -L 3000:localhost:3000 cloud-admin@<remote_host>
# Then open http://localhost:3000
# Login with credentials from the encrypted secrets file:
#   domus secrets decrypt -e <env> -y | grep -E 'GRAFANA_ADMIN_USER|GRAFANA_ADMIN_PASSWORD'
```

**Data Retention:**

| Backend    | Retention      |
| ---------- | -------------- |
| Prometheus | 30 days / 15GB |
| Tempo      | 72 hours       |
| Loki       | 7 days         |

**Note:** OTEL data is stored in Docker volumes and is NOT included in backups.

### Updates

```bash
# Image updates: deploy up pulls and recreates — locally or on the remote host
domus deploy up -e <env>

# Scaffold updates: after installing a newer domus binary,
# re-sync the tool-managed deploy/ files
domus upgrade
```

Image tags are pinned in `project.yaml` (`shared.images`); bump them there,
`domus env generate`, then deploy. `domus upgrade` keeps managed files in step with
the binary and surfaces hand edits as conflicts instead of silent overwrites.

## Troubleshooting

### Services won't start

```bash
domus deploy logs <service> -e <env>   # find the failing container
domus deploy restart -e <env>          # restart the whole stack
domus deploy shell <service> -e <env>  # investigate from inside
```

### Certificate Issues

**Prod (HTTP-01):** issuance/renewal needs port 80 reachable and DNS pointing at the VPS.

**Homelab (DNS-01):** no ports involved — failures are a bad/expired `DESEC_TOKEN`, the
domain not delegated to deSEC, or a stale `_acme-challenge` TXT record.

```bash
# Check Caddy logs in either case
domus deploy logs caddy -e <env>

# Clear Caddy cache and regenerate (last resort)
docker compose exec caddy rm -rf /data/caddy/certificates
docker compose restart caddy
```

### Authentication Issues

- Verify the user exists and its password/group: LLDAP UI over the SSH tunnel
  (`ssh -L 17170:localhost:17170 cloud-admin@<remote_host>`), port 17170
- Check logs: `domus deploy logs authelia -e <env>` and `domus deploy logs lldap -e <env>`
- Re-seed users: `domus deploy bootstrap --step lldap-admin -e <env>` (or the
  manual route: `domus deploy shell lldap -e <env>` → `/app/bootstrap.sh`)
- Locked out of TOTP? Reset the user's second factor from the Authelia portal's
  "reset password" flow (SMTP required) or repair the directory in LLDAP

**Authelia crash-loops with "illegal base64 data" error:** This happens when a
secret value is malformed — most often a **pre-hashed** (argon2) string with a
trailing newline/space, or stray whitespace introduced while editing. This
project stores OIDC client secrets as **plaintext** injected via
`{{ env "SEAFILE_OIDC_SECRET" }}` and lets Authelia hash them internally, so you
should never paste a hash into the config.

```bash
# Re-enter the affected secret as a clean, URL-safe plaintext value (no trailing
# whitespace, no $argon2 hash) in the encrypted file, then redeploy so both
# Authelia and the relying party pick it up:
domus secrets edit -e <env>      # e.g. SEAFILE_OIDC_SECRET: <output of:
                                 #   openssl rand -base64 32 | tr '+/' '-_' | tr -d '='>
domus deploy up -e <env>
```

### Backup Issues

```bash
# Check Restic status
domus deploy logs restic-scheduler -e <env>

# Verify B2 credentials (decrypted from the SOPS file)
domus secrets decrypt -e <env> -y | grep B2_ACCOUNT

# Verify the repository reads correctly
domus backup verify -e <env>
```

## Security

Provisioning handles host hardening; the playbooks differ by exposure — see
"Provision the Server" above:

| Task                             | VPS role                    | Homelab playbook          |
| -------------------------------- | --------------------------- | ------------------------- |
| Admin user + sudo                | `create-admin-user.yml`     | ✔                         |
| System updates                   | `system-updates.yml`        | ✔                         |
| SSH hardening (key-only, port)   | `ssh-hardening.yml`         | lighter (`ssh-setup.yml`) |
| UFW firewall (80, 443, SSH)      | `ufw.yml`                   | — (behind NAT)            |
| Fail2Ban                         | `install-fail2ban.yml`      | — (behind NAT)            |
| Docker installation              | `install-docker.yml`        | ✔                         |
| SOPS + age / Go / deploy tooling | `install-sops-age.yml` etc. | ✔                         |
| ClamAV antivirus                 | `install-anti-malware.yml`  | —                         |
| Sysctl hardening + auto updates  | `security-wrap.yml`         | —                         |
| Lynis security audit             | `install-audit.yml`         | ✔                         |
| NFS local backup mount           | —                           | `nfs-backup-mount.yml`    |

Auth posture differs too: prod enforces two-factor + long passwords
(`authelia.app_policy`, `password_policy` in `project.yaml`); homelab runs one-factor
because the network is yours — HTTPS everywhere either way.

For application-level security (2FA, OIDC, encrypted backups), see the main README.

## Resource Management

Per-service `memory`/`cpus` limits come from `compose.resources` in `project.yaml`
(rendered by `domus env generate`). The shapes differ by model:

- **Prod** starts tight by default — on a 2GB VPS the tiered preset keeps ~800MB Immich,
  ~600MB databases, ~300MB Radicale/Seafile, ~200MB Authelia/Caddy and leaves a small
  buffer; upgrade the tier (or the VPS) before you start seeing OOM kills.
- **Homelab** presets are sized from your expected user count and the hardware you own;
  limits exist to protect the box, not to fit it into a rental quota.

Monitor usage and adjust:

```bash
docker stats --no-stream
```

## Restore Procedures

Prefer the CLI — it handles the compose wiring, confirmations, and volume safety per
environment:

```bash
domus backup list -e <env>            # find the snapshot ID
domus restore -e <env> [snapshot-id]  # restore into the env's primary volumes (overwrites!)
```

Raw Restic surgery, when you need it (run on the host, inside the restic container —
`domus deploy shell restic-scheduler -e <env>`):

```bash
# Restore the whole tree over a stopped stack
restic restore latest --target /

# Selective: mount the repository read-only and copy what you need
restic mount /mnt/restore
cp -r /mnt/restore/<snapshot>/data/photos/specific-album ./
umount /mnt/restore
```

Full teardown/restore cycle: `domus deploy down -e <env>` → restore →
`domus deploy up -e <env>`. To rehearse any of this without risk, use
`domus restore verify --from <env>` against dev's disposable volumes first.

## Support & Resources

- [Environment Profiles](ENVIRONMENTS.md) — dev/homelab/prod comparison
- [Production Operations](PRODUCTION.md) — user admin, per-app admin panels
- [Quick Reference](QUICK_REF.md) — command cheat sheet
- Caddy: https://caddyserver.com/docs
- Authelia: https://www.authelia.com/
- deSEC: https://desec.io/
- Radicale: https://radicale.org/
- Immich: https://immich.app/
- Seafile: https://www.seafile.com/
- LLDAP: https://github.com/lldap/lldap
- Restic: https://restic.readthedocs.io/
