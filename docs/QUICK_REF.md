# Quick Reference

## Environments

```bash
domus env list            # List environments (dev, prod, homelab)
domus env get prod        # Show full details for one environment
domus env activate dev    # Set this project's default (per checkout)
domus env generate --all  # Render deploy/ from project.yaml
domus upgrade             # Re-sync managed deploy/ files to this binary (--check for drift)
```

## CLI User Configuration

```bash
domus config init    # Create $XDG_CONFIG_HOME/domus/config.yaml (documented defaults, never overwrites)
domus config set     # Edit every key through a wizard (shaped like domus init; blanks keep pre-filled values)
domus config set theme dark   # ...or one key at a time; the whole file is rewritten
domus config edit    # Edit it live ($VISUAL/$EDITOR; validated on save)
domus config remove  # Delete it (asks first) - flags/env/defaults drive everything again
domus config --help  # Every key, its type, default and meaning (generated from the CLI itself)
```

`prod` and `homelab` are protected: destructive or disruptive commands
(`deploy up|down|restart|destroy`, `secrets decrypt`) show operation
details and require confirmation. Use `--force` (`-y`) to skip in automation.

## First Time Setup

```bash
# Install the CLI (release binary or: go install github.com/dazedword/domus/cmd/domus@latest)
mkdir ~/my-homecloud && cd ~/my-homecloud
domus init                   # wizard writes project.yaml (the source of truth)
domus env generate --all     # materializes deploy/ from the embedded payload
domus deploy setup -e dev    # age keys + encrypted secrets for dev
```

## Deployment

```bash
# Quick deploy
domus deploy up -e dev       # Deploy development
domus deploy up -e prod      # Deploy production

# Check status
domus deploy health -e dev

# View logs
domus deploy logs -e dev
domus deploy logs immich-server -e dev
```

### External stacks (manual by design)

```bash
# Optional external_services edge (<subdomain>.<domain>): shared external Docker
# network, created once per host. Intentionally NOT in Ansible/mage/CLI — setup-specific.
docker network create familycloud-edge
```

The external stack itself (app, nginx, DB, secrets, backups) is deployed from its own
repo and joins this network; `domus` only routes the Caddy edge — see
README "External services (edge-hosted, out-of-stack)".

## Common Tasks

### Start/Stop Services

```bash
domus deploy up -e dev       # Start environment
domus deploy down -e dev     # Stop (preserve data)
domus deploy destroy -e dev  # Destroy (WARNING: deletes all data)
domus deploy restart -e dev  # Stop and redeploy
```

### Manage Users

```bash
# Users managed via LLDAP
# Access LLDAP via SSH tunnel: ssh -L 17170:localhost:17170 fc-admin@<server>
```

### Backup & Restore

```bash
# Check backup status
domus deploy logs restic-scheduler -e prod

# List backups
domus backup list -e prod

# Verify backup
domus backup verify -e prod

# Verify a prod backup in dev (restores into _restored volumes)
domus restore verify --from prod
```

### Access Services

| Service  | Dev                       | Production                         |
| -------- | ------------------------- | ---------------------------------- |
| Auth     | https://auth.dev.home     | https://auth.cloud.example.net     |
| Calendar | https://calendar.dev.home | https://calendar.cloud.example.net |
| Photos   | https://photos.dev.home   | https://photos.cloud.example.net   |
| Drive    | https://drive.dev.home    | https://drive.cloud.example.net    |

### Configuration

```bash
nano deploy/configs/caddy/Caddyfile              # Reverse proxy
nano deploy/configs/authelia/configuration.yml   # Auth config
nano deploy/env/.env.dev                         # Environment vars
```

### Monitoring

```bash
domus deploy health -e dev       # Health check
domus deploy ps -e dev           # Service status
docker stats --no-stream        # Resource usage
```

### Debugging

```bash
domus deploy shell authelia -e dev   # Open shell in service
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
domus deploy up -e dev       # Deploy to environment
domus deploy down -e dev     # Stop services
domus deploy restart -e dev  # Restart services
domus deploy destroy -e dev  # Destroy (data loss!)
domus deploy health -e dev   # Check health
domus deploy logs -e dev     # View logs
domus deploy logs caddy -e dev  # Service-specific logs
domus deploy shell -e dev    # Open shell in service
domus deploy ps -e dev       # Show service status
domus deploy validate -e dev # Validate compose files

# Secrets (SOPS)
domus secrets edit -e dev    # Edit encrypted secrets in place ($EDITOR)
domus secrets encrypt -e dev # Bootstrap encrypted secrets (create-only)
domus secrets decrypt -e dev # Decrypt SOPS -> stdout

# Backup & Restore
domus backup run -e dev      # Trigger backup
domus backup list -e dev     # List snapshots
domus backup verify -e dev   # Verify backup
domus restore -e homelab                        # Restore homelab's latest snapshot into homelab's PRIMARY volumes (overwrite; each env restores only itself)
domus restore -e homelab 4f3a2b91               # Pin a snapshot (ID/prefix from backup list)
domus restore verify --from homelab             # Restore homelab's backup into dev's _restored volumes (the one cross-env path; verify a backup)
domus restore verify destroy                    # Tear down the _restored volumes

# Provisioning
domus provision vps --bootstrap  # Bootstrap fresh VPS
domus provision vps           # Run VPS playbook
domus provision homelab --bootstrap  # Bootstrap homelab
domus provision homelab       # Run homelab playbook

# Utilities
mage format:run             # Format YAML files
mage lint:all               # Lint everything
mage test:unit              # Run unit tests
```

## Troubleshooting

### Services Won't Start

```bash
domus deploy logs -e dev
domus deploy logs caddy -e dev
docker stats --no-stream
```

### Can't Login

```bash
domus deploy logs authelia -e dev | grep -i error
domus deploy shell authelia -e dev
docker compose restart authelia
```

### Backup Issues

```bash
domus secrets decrypt -e prod -y | grep B2_ACCOUNT
domus backup list -e prod
domus deploy logs restic-scheduler -e prod | tail -50
```

### Memory Issues

```bash
docker stats --no-stream
domus deploy down -e dev
domus deploy up -e dev
```

## Secrets Management

```bash
# Secrets live encrypted in deploy/env/secrets.<env>.enc.yaml
# Age keys live in .sops/<env>/keys.txt (gitignored) — BACK THESE UP

# Rotate a secret: edit in place, then restart the consuming service
domus secrets edit -e dev          # change AUTHELIA_JWT_SECRET to `openssl rand -hex 32` output
domus deploy restart -e dev
```

## Helpful Links

- [Caddy Documentation](https://caddyserver.com/docs/)
- [Authelia Documentation](https://www.authelia.com/integration/prologue/introduction/)
- [Immich Documentation](https://immich.app/docs/)
- [Docker Compose Reference](https://docs.docker.com/compose/compose-file/)

## Getting Help

1. Check logs: `domus deploy logs -e dev`
2. Check health: `domus deploy health -e dev`
3. Review documentation: `README.md`, `docs/DEPLOYMENT.md`, `docs/ENVIRONMENTS.md`
4. Test in dev environment first
