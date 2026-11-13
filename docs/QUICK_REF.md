# Quick Reference

## Environments

```bash
akalule env list            # List environments (dev, prod, homelab)
akalule env get prod        # Show full details for one environment
akalule env activate dev    # Set this project's default (per checkout)
akalule env generate --all  # Render deploy/ from project.yaml
akalule upgrade             # Re-sync managed deploy/ files to this binary (--check for drift)
```

## CLI User Configuration

```bash
akalule config init    # Create $XDG_CONFIG_HOME/akalule/config.yaml (documented defaults, never overwrites)
akalule config set     # Edit every key through a wizard (shaped like akalule init; blanks keep pre-filled values)
akalule config set theme dark   # ...or one key at a time; the whole file is rewritten
akalule config edit    # Edit it live ($VISUAL/$EDITOR; validated on save)
akalule config remove  # Delete it (asks first) - flags/env/defaults drive everything again
akalule config --help  # Every key, its type, default and meaning (generated from the CLI itself)
```

`prod` and `homelab` are protected: destructive or disruptive commands
(`deploy up|down|restart|destroy`, `secrets decrypt`) show operation
details and require confirmation. Use `--force` (`-y`) to skip in automation.

## First Time Setup

```bash
# Install the CLI (release binary or: go install github.com/dazedword/akalule-cloud/cmd/akalule@latest)
mkdir ~/my-homecloud && cd ~/my-homecloud
akalule init                   # wizard writes project.yaml (the source of truth)
akalule env generate --all     # materializes deploy/ from the embedded payload
akalule deploy setup -e dev    # age keys + encrypted secrets for dev
```

## Deployment

```bash
# Quick deploy
akalule deploy up -e dev       # Deploy development
akalule deploy up -e prod      # Deploy production

# Check status
akalule deploy health -e dev

# View logs
akalule deploy logs -e dev
akalule deploy logs immich-server -e dev
```

### External stacks (manual by design)

```bash
# Optional Kibi recipes edge (recipes.<domain>): shared external Docker network,
# created once per host. Intentionally NOT in Ansible/mage/CLI — setup-specific.
docker network create familycloud-edge
```

The kibi stack itself (app, nginx, DB, secrets, backups) is deployed from its own
repo and joins this network; `akalule-cloud` only routes the Caddy edge — see
README "External services (edge-hosted, out-of-stack)".

## Common Tasks

### Start/Stop Services

```bash
akalule deploy up -e dev       # Start environment
akalule deploy down -e dev     # Stop (preserve data)
akalule deploy destroy -e dev  # Destroy (WARNING: deletes all data)
akalule deploy restart -e dev  # Stop and redeploy
```

### Manage Users

```bash
# Users managed via LLDAP
# Access LLDAP via SSH tunnel: ssh -L 17170:localhost:17170 fc-admin@<server>
```

### Backup & Restore

```bash
# Check backup status
akalule deploy logs restic-scheduler -e prod

# List backups
akalule backup list -e prod

# Verify backup
akalule backup verify -e prod

# Verify a prod backup in dev (restores into _restored volumes)
akalule restore verify --from prod
```

### Access Services

| Service  | Dev                       | Production                         |
| -------- | ------------------------- | ---------------------------------- |
| Auth     | https://auth.dev.home     | https://auth.gottabegarabi.com     |
| Calendar | https://calendar.dev.home | https://calendar.gottabegarabi.com |
| Photos   | https://photos.dev.home   | https://photos.gottabegarabi.com   |
| Drive    | https://drive.dev.home    | https://drive.gottabegarabi.com    |

### Configuration

```bash
nano deploy/configs/caddy/Caddyfile              # Reverse proxy
nano deploy/configs/authelia/configuration.yml   # Auth config
nano deploy/env/.env.dev                         # Environment vars
```

### Monitoring

```bash
akalule deploy health -e dev       # Health check
akalule deploy ps -e dev           # Service status
docker stats --no-stream        # Resource usage
```

### Debugging

```bash
akalule deploy shell authelia -e dev   # Open shell in service
docker logs <container-name>        # Container logs
docker inspect <service-name>       # Inspect service
```

## File Locations

```
deploy/                     # Deployment files
├── docker/                # Docker Compose files
├── env/                   # Environment variables (.env.*)
│   └── secrets.*.enc.yaml # SOPS-encrypted secrets
└── configs/               # Service configurations

secrets/                    # Plaintext secrets (never commit)
├── dev/
└── prod/
```

## Mage Commands

```bash
mage -l                     # See all commands

# Deployment
akalule deploy up -e dev       # Deploy to environment
akalule deploy down -e dev     # Stop services
akalule deploy restart -e dev  # Restart services
akalule deploy destroy -e dev  # Destroy (data loss!)
akalule deploy health -e dev   # Check health
akalule deploy logs -e dev     # View logs
akalule deploy logs caddy -e dev  # Service-specific logs
akalule deploy shell -e dev    # Open shell in service
akalule deploy ps -e dev       # Show service status
akalule deploy validate -e dev # Validate compose files

# Secrets (SOPS)
akalule secrets edit -e dev    # Edit encrypted secrets in place ($EDITOR)
akalule secrets encrypt -e dev # Bootstrap encrypted secrets (create-only)
akalule secrets decrypt -e dev # Decrypt SOPS -> stdout

# Backup & Restore
akalule backup run -e dev      # Trigger backup
akalule backup list -e dev     # List snapshots
akalule backup verify -e dev   # Verify backup
akalule restore -e homelab                        # Restore homelab's latest snapshot into homelab's PRIMARY volumes (overwrite; each env restores only itself)
akalule restore -e homelab 4f3a2b91               # Pin a snapshot (ID/prefix from backup list)
akalule restore verify --from homelab             # Restore homelab's backup into dev's _restored volumes (the one cross-env path; verify a backup)
akalule restore verify destroy                    # Tear down the _restored volumes

# Provisioning
akalule provision vps --bootstrap  # Bootstrap fresh VPS
akalule provision vps           # Run VPS playbook
akalule provision homelab --bootstrap  # Bootstrap homelab
akalule provision homelab       # Run homelab playbook

# Utilities
mage format:run             # Format YAML files
mage lint:all               # Lint everything
mage test:unit              # Run unit tests
```

## Troubleshooting

### Services Won't Start

```bash
akalule deploy logs -e dev
akalule deploy logs caddy -e dev
docker stats --no-stream
```

### Can't Login

```bash
akalule deploy logs authelia -e dev | grep -i error
akalule deploy shell authelia -e dev
docker compose restart authelia
```

### Backup Issues

```bash
akalule secrets decrypt -e prod -y | grep B2_ACCOUNT
akalule backup list -e prod
akalule deploy logs restic-scheduler -e prod | tail -50
```

### Memory Issues

```bash
docker stats --no-stream
akalule deploy down -e dev
akalule deploy up -e dev
```

## Secrets Management

```bash
# Secrets live encrypted in deploy/env/secrets.<env>.enc.yaml
# Age keys live in .sops/<env>/keys.txt (gitignored) — BACK THESE UP

# Rotate a secret: edit in place, then restart the consuming service
akalule secrets edit -e dev          # change AUTHELIA_JWT_SECRET to `openssl rand -hex 32` output
akalule deploy restart -e dev
```

## Helpful Links

- [Caddy Documentation](https://caddyserver.com/docs/)
- [Authelia Documentation](https://www.authelia.com/integration/prologue/introduction/)
- [Immich Documentation](https://immich.app/docs/)
- [Docker Compose Reference](https://docs.docker.com/compose/compose-file/)

## Getting Help

1. Check logs: `akalule deploy logs -e dev`
2. Check health: `akalule deploy health -e dev`
3. Review documentation: `README.md`, `docs/DEPLOYMENT.md`, `docs/ENVIRONMENTS.md`
4. Test in dev environment first
