# Environment Profiles Guide

Akalule Cloud supports three deployment profiles: **development**, **homelab**, and **production**. Each profile is optimized for its specific use case.

## Choosing a hosting model — pick one

A project hosts its family cloud in exactly one place: **at home** or **on a
public VPS**. `akalule init` asks this on its second screen — right after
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
`akalule init` choosing the other profile — the wizard pre-fills each prompt
from the matching environment when project.yaml has one, else from another
existing environment, and every kept or typed value is validated on the
spot. One project, one home at a time.

## Quick Start

```bash
# Development (local testing)
akalule deploy up -e dev

# Homelab (publicly accessible homelab)
akalule deploy up -e homelab

# Production (live deployment)
akalule deploy up -e prod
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

For a NAS without a public domain, you have two options:

1. **Keep HTTPS with self-signed certs** — same as dev, clients must trust the CA.
2. **Use a proper domain with Let's Encrypt** — if the NAS is reachable from the internet on port 80/443.

HTTP-only is not viable because Authelia would refuse to start.

## Profile Comparison

| Feature                  | Development   | Homelab              | Production           |
| ------------------------ | ------------- | -------------------- | -------------------- |
| **Purpose**              | Local testing | Public homelab       | Live deployment      |
| **Restart Policy**       | Manual        | Automatic            | Automatic            |
| **Logging Level**        | Debug         | Info                 | Warn                 |
| **Resource Limits**      | None          | Tiered by user count | Tiered by user count |
| **Backups**              | Disabled      | Daily + local copy   | Daily (off-site)     |
| **2FA Required**         | No            | No (one-factor LAN)  | Yes                  |
| **Domain**               | dev.home      | cloud.akalule.com    | domain.com           |
| **SSL**                  | Self-signed   | deSEC DNS-01         | Let's Encrypt        |
| **Database Performance** | Minimal       | Default              | Optimized            |
| **Memory Usage**         | Low           | Default              | Optimized            |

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
echo "127.0.0.1   auth.dev.home calendar.dev.home contacts.dev.home photos.dev.home drive.dev.home wiki.dev.home accounting.dev.home shopping.dev.home recipes.dev.home" | sudo tee -a /etc/hosts
```

#### 2. Generate Secrets and Deploy

```bash
# Encrypted secrets are committed; edit them in place (SOPS decrypts to $EDITOR
# and re-encrypts on save). Back up .sops/dev/keys.txt — losing it is unrecoverable.
akalule secrets edit -e dev
akalule deploy up -e dev
```

#### 3. Access Services

**Via Reverse Proxy (with Authelia):**

- Auth: https://auth.dev.home/
- Photos: https://photos.dev.home/
- Calendar: https://calendar.dev.home/
- Drive: https://drive.dev.home/

**Via Reverse Proxy (no Authelia — external Kibi stack):**

- Recipes: https://recipes.dev.home/ — needs `docker network create familycloud-edge` on this machine and the kibi
  dev stack (app container, no nginx) attached to it; otherwise the edge returns `502` on this host only

**Direct Access (no auth, for quick testing):**

- Radicale: http://localhost:5232
- Immich: http://localhost:2283
- Seafile: http://localhost:8000

### Common Development Tasks

```bash
# View all logs
akalule deploy logs -e dev

# View specific service logs
akalule deploy logs authelia -e dev
akalule deploy logs immich-server -e dev

# Open shell in service
akalule deploy shell authelia -e dev

# Manually run backup
docker compose -f docker-compose.yml -f docker-compose.dev.yml \
  exec restic-scheduler restic backup /data/immich

# Stop services (preserves data)
akalule deploy down -e dev

# Destroy everything and start fresh
akalule deploy destroy -e dev
akalule deploy up -e dev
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

## Homelab Environment

### Purpose

- Publicly accessible homelab deployment
- Real-world testing with actual domain
- deSEC dynamic DNS with DNS-01 TLS challenges
- Suitable for NAS or home server exposure

### Features

- ✅ deSEC DNS-01 TLS (wildcard certificates)
- ✅ Automatic restart on failure
- ✅ Daily automated backups
- ✅ Info-level logging
- ✅ No resource limits (uses available hardware)
- ✅ 2FA enforcement

### Setup

```bash
# 1. Configure deSEC DNS (see DEPLOYMENT.md)

# 2. Generate secrets
akalule secrets edit -e homelab

# 3. Deploy
akalule deploy up -e homelab

# 4. Monitor deployment
akalule deploy health -e homelab
```

### Access Services

- Auth: https://auth.cloud.akalule.com/
- Photos: https://photos.cloud.akalule.com/
- Calendar: https://calendar.cloud.akalule.com/
- Drive: https://drive.cloud.akalule.com/
- Wiki: https://wiki.cloud.akalule.com/
- Accounting: https://accounting.cloud.akalule.com/
- Shopping: https://shopping.cloud.akalule.com/
- Recipes: https://recipes.cloud.akalule.com/ — external Kibi stack (own repo/compose, joined via the
  `familycloud-edge` network), no Authelia SSO by design; create `familycloud-edge` once on this host before deploy

## Production Environment

### Purpose

- Live family cloud deployment
- Maximum security and reliability
- Optimized performance
- Daily automated backups
- Monitoring and alerts

### Features

- ✅ Strict resource limits (2GB total)
- ✅ Error-level logging only
- ✅ Daily backups (3 AM Europe/Madrid; cron runs with the app timezone)
- ✅ Aggressive backup retention
- ✅ Memory optimizations
- ✅ Database performance tuning
- ✅ Immutable admin API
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
akalule secrets edit -e prod

# 3. Deploy to production
akalule deploy up -e prod

# 4. Monitor deployment
akalule deploy health -e prod
akalule deploy logs -e prod
```

### Production Monitoring

```bash
# Check all services
akalule deploy health -e prod

# Monitor resource usage
docker stats --no-stream

# View recent errors
akalule deploy logs -e prod | grep -i error

# Check backup status
akalule deploy logs restic-scheduler -e prod | tail -50

# Verify database connectivity
docker compose exec immich-db pg_isready -U immich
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

```bash
# List all available backups
akalule deploy shell restic-scheduler -e prod
restic snapshots

# Restore specific directory to specific date
restic restore 2024-01-15T14:30 --target /restore --path=/data/immich

# Restore entire system (nuclear option)
# Stop services
akalule deploy down -e prod

# Restore from backup
docker compose -f docker-compose.yml -f docker-compose.prod.yml \
  exec restic-scheduler restic restore latest --target /

# Restart services
akalule deploy up -e prod
```

## Environment Switching

### Move from Dev to Production

```bash
# DO NOT directly move data. Instead:

# 1. Deploy fresh production environment
akalule deploy up -e prod

# 2. Manually configure production users
# (Start fresh with new passwords in production)
akalule deploy shell authelia -e prod

# 3. Test all services in production
curl -I https://auth.yourdomain.com
curl -I https://photos.yourdomain.com
curl -I https://recipes.yourdomain.com   # optional Kibi edge — 502 until its own stack is up (see DEPLOYMENT.md)
```

## Configuration Management

### Environment Variables

Each profile has its own .env file:

```bash
.env.dev       # Development environment
.env.homelab   # Homelab environment
.env.prod      # Production environment (PROTECT THIS!)
```

**DO NOT commit .env files to git**, especially production files with secrets.

### Adding Custom Configuration

Create environment-specific Caddyfile:

```bash
# caddy/Caddyfile.dev
# caddy/Caddyfile.prod
```

Reference in docker compose override:

```yaml
# docker-compose.prod.yml
caddy:
  volumes:
    - ./caddy/Caddyfile.prod:/etc/caddy/Caddyfile:ro
```

## Troubleshooting by Environment

### Development Issues

**Services keep crashing:**

```bash
# Dev services don't auto-restart
akalule deploy logs -e dev <service>
# Fix issue, then manually restart:
docker compose restart <service>
```

**Out of memory:**

```bash
# Dev has minimal resource limits
docker stats --no-stream
# Reduce worker counts in docker-compose.dev.yml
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
akalule secrets decrypt -e prod -y | grep B2_ACCOUNT_ID
# Verify bucket exists
# Test connectivity:
docker compose exec restic-scheduler restic snapshots
```

## Performance Tuning

### Development

- No tuning needed - focus on testing

### Production

```yaml
# Optimization settings already in docker-compose.prod.yml

# For high-load scenarios:
immich-server:
  environment:
    IMMICH_WORKERS_PREVIEW: 3
    IMMICH_WORKERS_THUMBNAIL: 3

# For low-memory scenarios (under 2GB):
immich-redis:
  command: redis-server --maxmemory 256mb

# PostgreSQL tuning for large photo libraries
immich-db:
  environment:
    - shared_buffers=1GB
    - effective_cache_size=2GB
```

## Cost Analysis

| Environment | Cost         | Purpose                  |
| ----------- | ------------ | ------------------------ |
| Dev         | Free         | Local testing            |
| Homelab     | $5-15/month  | Public homelab (VPS/NAS) |
| Production  | $10-20/month | Live family cloud        |

**Total cost: ~$5-20/month** depending on environment, plus B2 backup storage.

## References

- [Docker Compose Documentation](https://docs.docker.com/compose/)
- [Environment Variables in Compose](https://docs.docker.com/compose/environment-variables/)
- [Compose Override Files](https://docs.docker.com/compose/extends/)

## Architecture

### Docker Compose SDK

This project uses the [Docker Compose SDK](https://docs.docker.com/compose/compose-sdk/) (`github.com/docker/compose/v5`) instead of shelling out to the `docker compose` CLI. The SDK provides a Go-native API for loading, validating, and managing Compose projects.

The `internal/compose` package wraps the SDK and accepts environment variables as a `map[string]string`, which are passed to compose-go during project loading for variable interpolation.

### Environment Variable Resolution

Environment variables are resolved from two sources:

1. **`.env` files** (`deploy/env/.env.<name>`) — plain-text configuration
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
