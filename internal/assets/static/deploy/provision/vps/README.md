# VPS Provisioning (Ansible)

Host-hardening playbooks for the **prod (VPS)** model: admin user, SSH
hardening, UFW, Fail2Ban, Docker, ClamAV, unattended-upgrades, sysctl, Lynis.

This tree is **generated and tool-managed** — do not edit; re-render with
`domus env generate`, and run the playbooks through the CLI, not by hand:

```bash
domus provision vps --bootstrap   # fresh VPS: root SSH on port 22 the first time
domus provision vps               # subsequent runs, on the configured port
```

The inventory (`ansible/inventory.ini`) is already wired to your
`remote_host`/`remote_user`/`remote_port` from `project.yaml`.

Guide: https://domuscloud.cc/docs/how-to/provision-a-host/
