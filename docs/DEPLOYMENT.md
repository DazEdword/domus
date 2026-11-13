# Domus Deployment Guide

## Prerequisites

- Ubuntu 25.04 VPS (2GB RAM, 2 CPU minimum)
- Domain name pointing to your VPS
- Backblaze B2 account for backups
- SMTP credentials (Gmail, Mailgun, etc.)
- Self-managed external apps you want to route (optional): the shared external Docker network, created
  once per host — `docker network create familycloud-edge` (manual by design; see "External stacks" below)

## Initial Setup

### 1. Configure SSH for Remote Hosts

The Docker remote host CLI requires SSH entries in your `~/.ssh/config` for each remote environment. Add the following entries:

```ssh
Host 192.168.1.10
  ControlMaster auto
  ControlPersist 10m
  ControlPath ~/.ssh/cm-%r@%h:%p
  Port 22
  User fc-admin

Host 2a01:4f8:1c19:f51d::1
  ControlMaster auto
  ControlPersist 10m
  ControlPath ~/.ssh/cm-%r@%h:%p
  Port 77
  User fc-admin
```

**Why this is required:**

- `ControlMaster`/`ControlPersist`/`ControlPath` enable SSH connection multiplexing, which speeds up repeated SSH commands (used extensively by the remote deploy CLI)
- The remote deploy CLI executes Docker commands over SSH, so persistent connections significantly improve performance
- Each environment's `remote_host` in `project.yaml` must have a matching SSH config entry

**Verify SSH access:**

```bash
ssh fc-admin@192.168.1.10        # Homelab
ssh fc-admin@2a01:4f8:1c19:f51d::1  # Production (VPS)
```

### 2. Provision the VPS (Ansible)

The Ansible playbook in `deploy/vps/ansible/` handles all server hardening:

- System updates
- Admin user creation (disables root login)
- SSH hardening (key-only, custom port)
- UFW firewall (ports 80, 443, SSH)
- Fail2Ban brute-force protection
- Docker + Docker Compose installation
- ClamAV antivirus
- Automatic security updates
- Sysctl kernel hardening
- Lynis security audit

**Bootstrap a fresh VPS (root SSH on port 22):**

```bash
domus provision vps --bootstrap
```

**Run playbook on an existing VPS:**

```bash
domus provision vps
```

After provisioning, reconnect on the new SSH port:

```bash
ssh fc-admin@<VPS_IP> -p 77
```

### 3. Put the Project on the Ops Machine and Edit Secrets

```bash
cd ~
git clone <your-project-repo> my-homecloud   # or scp -r the project directory
cd my-homecloud

# Edit the encrypted secrets in place (SOPS decrypts to $EDITOR, re-encrypts on
# save). This machine needs the age identity key: either .sops/prod/keys.txt or
# a path via SOPS_AGE_KEY_FILE. When deploying from the target server itself,
# provision the key out-of-band and use `domus deploy up -e prod --local`.
domus secrets edit -e prod
```

### 4. Configure Files

Operational values live in **`project.yaml`** — never hand-edit the generated
`deploy/` files (Caddyfile, Authelia config, `.env.*` carry a `GENERATED`
header and the payload sync treats edits as conflicts):

```bash
$EDITOR project.yaml            # domain, SMTP, admin emails, users, backups
domus env generate -e prod    # re-render the prod deploy/ files
git diff && git commit          # review, then record
```

Need an Authelia password hash? Generate it, then store the result via
`domus secrets edit` (or project.yaml where it belongs):

```bash
docker run authelia/authelia:4.39.20 authelia crypto hash generate argon2 --password 'your-password'
```

### 5. Configure Backblaze B2 & Restic

1. Create a Backblaze B2 account and a bucket (e.g., `gbg-family-cloud`).
2. Create an Application Key with **Read and Write** access to that bucket.
3. Store the credentials in Docker secrets (done by setup.sh or manually above).

4. Set the repository URL in `.env.prod`:

   ```env
   RESTIC_REPOSITORY=b2:gbg-family-cloud
   ```

5. **Initialize the Restic repository:**

   Run this command **once** on the production server:

   ```bash
   docker compose --env-file /opt/<project_slug>/deploy/env/.env.prod \
     -f /opt/<project_slug>/deploy/docker/docker-compose.yml \
     -f /opt/<project_slug>/deploy/docker/docker-compose.prod.yml \
     exec restic-scheduler restic init
   ```

   **Important:**
   - Secrets are injected via SOPS during deploy, no manual exports needed.
   - Once initialized, automated backups run daily at 3 AM Europe/Madrid (the scheduler container carries the app timezone; backup data and databases are timestamped in UTC).
   - Losing the `restic_password` means **permanent data loss** for all backups.

### 6. Homelab First Setup

After deploying to the homelab server, follow these steps to initialize LLDAP and create users.

#### 5.1 Access LLDAP Admin UI

LLDAP is **not** exposed publicly. Access it via SSH tunnel from your local machine:

```bash
ssh -L 17170:localhost:17170 fc-admin@<homelab-ip>
```

Then open `http://localhost:17170` in your browser.

#### 5.2 Login to LLDAP

- Username: `admin`
- Password: `domus secrets decrypt -e homelab -y | grep LLDAP_ADMIN_PASSWORD`

#### 5.3 Seed Initial Users

LLDAP uses the official `bootstrap.sh` script with declarative JSON configs. User/group definitions live in `deploy/configs/lldap/bootstrap/<env>/`.

**On first deploy**, seed users by running inside the container:

```bash
# Dev (creates parent1/parent2/child with simple passwords)
docker compose exec lldap /app/bootstrap.sh

# Homelab (creates admin/edu/bea, users set passwords via reset email)
docker exec lldap /app/bootstrap.sh
```

To add users later, either:

- **Web UI**: Go to Users → Create User (recommended for one-offs)
- **JSON configs**: Add a new `.json` file to `deploy/configs/lldap/bootstrap/<env>/user-configs/`, deploy, and re-run the bootstrap script

**Important:**

- LLDAP is only accessible via SSH tunnel — no public subdomain
- User passwords are stored in LLDAP's SQLite database, not in config files
- Adding/modifying users via LLDAP UI will **not** affect existing users' passwords
- Users can reset their own passwords via email if SMTP is configured
- The `users_database.yml` files are deprecated and excluded from rsync

#### 5.4 Apply Seafile OAuth settings

Seafile generates `seahub_settings.py` during first startup. The project-managed
OAuth fragment in `deploy/configs/seafile/seahub_oauth.py` must be appended after
that initialization, once per fresh Seafile volume:

```bash
docker restart seafile
```

The first restart is required because Seafile's initial bootstrap can overwrite
the settings file. Restart Seafile again after editing `seahub_oauth.py` or
deliberately deleting the Seafile volume.

### 7. OIDC Client Secrets (automatic)

No manual step is required. `domus deploy setup` already generated
`IMMICH_OIDC_SECRET`, `SEAFILE_OIDC_SECRET`, `AFFINE_OIDC_SECRET`, and
`KITCHENOWL_OIDC_SECRET` and stored them (encrypted) in
`deploy/env/secrets.prod.enc.yaml`. At deploy time the CLI decrypts them and
injects them as environment variables, and every consumer reads the **same**
value:

- Authelia: `client_secret: '{{ env "SEAFILE_OIDC_SECRET" }}'` in
  `configuration.prod.yml` (Authelia 4.39 accepts the plaintext secret and hashes
  it internally — there is nothing to pre-hash).
- Relying parties: Immich/Seafile/AFFiNE/KitchenOwl receive the identical
  secret via their compose env vars / rendered config.

So after `deploy up`, OIDC just works. To **rotate** a client secret: edit the
encrypted file (`domus secrets edit -e prod`), then `domus deploy up -e prod`
so the new value propagates to both Authelia and the relying service. Use
URL-safe base64 (`openssl rand -base64 32 | tr '+/' '-_' | tr -d '='`) for
POST-based clients to avoid `+`/`/` form-encoding issues.

> Only the AFFiNE **Client ID/Secret** is pasted into its UI once (App Settings →
> OIDC) because AFFiNE can't read it from env; the value is the same
> `AFFINE_OIDC_SECRET` from the encrypted file. Immich and Seafile are fully
> env-driven.

### 8. Deploy

```bash
# Start all services
domus deploy up -e prod

# Check status
docker compose ps

# View logs
docker compose logs -f

# Verify each service
curl -I https://auth.mydomain.com
curl -I https://calendar.mydomain.com
curl -I https://photos.mydomain.com
curl -I https://drive.mydomain.com
```

### 9. Initial Configuration

1. **Authelia + LLDAP First Run**
   - Visit https://auth.mydomain.com
   - Login with credentials created in LLDAP
   - Set up TOTP 2FA for each user
   - LLDAP admin UI: https://lldap.mydomain.com (or port 17170)

2. **Immich Setup**
   - Visit https://photos.mydomain.com
   - Initial admin setup (if not using OAuth)
   - Configure storage locations
   - Enable OAuth2 with Authelia

3. **Radicale Setup**
   - Calendar/Contacts already integrated with Authelia
   - Can be accessed from Caldav/Carddav clients using credentials

4. **Seafile Setup**
   - Visit https://drive.mydomain.com
   - Admin account already created
   - Change admin password immediately
   - Configure OAuth with Authelia

### Optional: External stacks (self-managed apps)

An external stack is a compose project you run and operate from **its own repository** — app,
nginx (no TLS; the edge terminates it), its own database, volumes, backup container, and secrets all
live there. Domus contributes only the Caddy site that routes a hostname to the stack's container.
There is nothing special to install here: any app you can put on the shared Docker network can be
exposed this way.

Before the first `domus deploy up` on a host that should serve the hostname, create the shared network:

```bash
docker network create familycloud-edge   # once per host: dev machine, VPS, homelab
```

- **Intentionally manual.** The network exists only for setups that host external stacks, so it is not part of
  Ansible provisioning, mage targets, or any CLI action. If it is missing, compose fails loudly on `up` —
  that is the guard. CI is not exempt: every GitHub Actions runner is a fresh host, so the e2e workflow runs
  the documented create step itself before `deploy up` (`.github/workflows/e2e.yml`).
- **Attach from the outside:** the external stack joins `familycloud-edge` as an external network from its own compose
  file and publishes no host ports; nothing about it is generated or deployed from this repo.
- **Routing comes from `project.yaml`** — each `external_services` entry's `upstream` is the container/port the edge
  proxies to (e.g. `my-app-nginx:8080` on homelab/prod, the bare app container on dev). While the stack is down, the
  edge answers `502` on that hostname only.
- **Ordering:** on prod, create the app's DNS record before deploying so HTTP-01 issuance succeeds (the
  homelab wildcard DNS-01 cert already covers new subnames — no record work needed there).

## Maintenance

### Daily Backup Verification

```bash
# Check backup container status
docker compose logs restic-scheduler

# List snapshots
docker compose exec restic-scheduler restic snapshots

# Manual backup trigger
docker compose exec restic-scheduler /usr/local/bin/run-backup.sh

# Restore a file
docker compose exec restic-scheduler restic restore <snapshot-id> --target /restore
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
# Check Docker resource usage
docker stats

# View Caddy logs
docker compose logs caddy

# View Authelia logs
docker compose logs authelia

# View service health
docker compose ps
```

### Observability (OTEL Stack)

The OTEL observability stack (Grafana, Prometheus, Loki, Tempo, OTEL Collector) is deployed automatically in homelab, and can be started manually in any environment.

_Note: At the time of writing, Seafile's metrics are quite underwhelming, and as such they aren't enabled nor monitored._

**Deploy OTEL stack:**

```bash
# Homelab (deployed automatically with domus deploy up -e homelab)
domus deploy up -e homelab

# Manual start in any environment
domus deploy otel up dev

# Stop OTEL stack
domus deploy otel down dev

# View OTEL logs
domus deploy otel logs dev grafana  # or prometheus, loki, alloy, tempo, otel-collector
```

**Access Grafana:**

Grafana is bound to localhost only. Access via SSH tunnel:

```bash
# Homelab
ssh -L 3000:localhost:3000 fc-admin@192.168.1.10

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
# Pull latest images
docker compose pull

# Restart services (they'll auto-update)
docker compose up -d

# Check if update was successful
docker compose logs -f
```

## Troubleshooting

### Services won't start

```bash
# Check logs
docker compose logs <service-name>

# Restart specific service
docker compose restart <service-name>

# Restart all
docker compose down
docker compose up -d
```

### SSL Certificate Issues

```bash
# Caddy handles certificates automatically
# If issues occur, check Caddy logs
docker compose logs caddy

# Clear Caddy cache and regenerate (last resort)
docker compose exec caddy rm -rf /data/caddy/certificates
docker compose restart caddy
```

### Authentication Issues

```bash
# Verify Authelia is running
docker compose exec authelia authelia -v

# Check user database
docker compose exec authelia cat /config/users_database.yml

# Reset user TOTP (for locked accounts)
docker compose exec authelia authelia crypto hash generate --algorithm argon2id
```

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
domus secrets edit -e prod        # e.g. SEAFILE_OIDC_SECRET: <output of:
                                    #   openssl rand -base64 32 | tr '+/' '-_' | tr -d '='>
domus deploy up -e prod
```

### Backup Issues

```bash
# Check Restic status
docker compose logs restic-scheduler

# Manual restore
docker compose exec restic-scheduler restic restore latest --target /restore

# Verify backup repository
docker compose exec restic-scheduler restic check --read-data
```

## Security

The Ansible playbook (`domus provision vps`) handles server hardening:

| Task                              | Ansible Role               |
| --------------------------------- | -------------------------- |
| Admin user + sudo                 | `create-admin-user.yml`    |
| System updates                    | `system-updates.yml`       |
| SSH hardening (key-only, port 77) | `ssh-hardening.yml`        |
| UFW firewall (80, 443, SSH)       | `ufw.yml`                  |
| Fail2Ban                          | `install-fail2ban.yml`     |
| Docker installation               | `install-docker.yml`       |
| ClamAV antivirus                  | `install-anti-malware.yml` |
| Sysctl hardening                  | `security-wrap.yml`        |
| Automatic security updates        | `security-wrap.yml`        |
| Lynis security audit              | `install-audit.yml`        |

For application-level security (2FA, OIDC, encrypted backups), see the main README.

## Resource Management

With 2GB RAM and 2 CPU:

- Immich: ~800MB
- Databases: ~600MB
- Radicale/Seafile: ~300MB
- Authelia/Caddy: ~200MB
- Buffer: ~100MB

Monitor usage and upgrade if needed:

```bash
docker stats --no-stream
```

## Restore Procedures

### Full System Restore

```bash
# Stop services
docker compose down

# Restore from backup
docker compose exec restic-scheduler restic restore latest --target /

# Restart services
docker compose up -d
```

### Selective Restore

```bash
# Mount backup locally
docker compose exec restic-scheduler restic mount /mnt/restore

# Copy specific files
cp -r /mnt/restore/data/photos/specific-album ./

# Unmount
docker compose exec restic-scheduler umount /mnt/restore
```

## Support & Resources

- Caddy: https://caddyserver.com/docs
- Authelia: https://www.authelia.com/
- Radicale: https://radicale.org/
- Immich: https://immich.app/
- Seafile: https://www.seafile.com/
- Restic: https://restic.readthedocs.io/
