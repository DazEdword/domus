# Domus Documentation

Domus hosts your family cloud in exactly one place per project — **homelab** (a box
you own, on your LAN) or **production** (a public VPS) — always with a local `dev`
profile alongside. Guides are written for both hosting models unless stated otherwise.

## Guides

| Document                                | Description                                                                                       |
| --------------------------------------- | ------------------------------------------------------------------------------------------------- |
| [Deployment Guide](DEPLOYMENT.md)       | End-to-end setup for homelab & VPS: init, provisioning, secrets, backups, deploy, troubleshooting |
| [Environment Profiles](ENVIRONMENTS.md) | Dev/homelab/production profiles, HTTPS requirements, hosting-model choice, tuning                 |
| [Production Operations](PRODUCTION.md)  | Day-2 ops: user management (LLDAP), per-service admin, DNS, deploy checklist                      |
| [Quick Reference](QUICK_REF.md)         | `domus` CLI command cheat sheet, service URLs, troubleshooting                                    |
| [Project Structure](STRUCTURE.md)       | Tooling-repo layout, instance layout, secret management, usage patterns                           |

## Quick Links

- **Main README**: [../README.md](../README.md)
- **Environment choice**: see ENVIRONMENTS.md "Choosing a hosting model"
- The Ansible provisioning playbooks are shipped in the release binary's embedded
  payload (`internal/assets/static/deploy/provision/`) and materialized per instance
  under `deploy/provision/{vps,homelab}/` by `domus env generate`.
