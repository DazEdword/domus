# VPS Provisioning (Ansible)

Host-hardening playbooks for the **prod (VPS)** model: admin user, SSH
hardening, UFW, Fail2Ban, Docker, ClamAV, unattended-upgrades, sysctl, Lynis.

This tree is **generated and tool-managed** — do not edit; re-render with
`domus env generate`, and run the playbooks through the CLI, not by hand:

```bash
domus provision vps               # the usual command: domus detects which
                                  # SSH identity answers — a fresh VPS is
                                  # bootstrapped over root SSH port 22
                                  # (the plan panel says so before it runs)
domus provision vps --bootstrap   # force bootstrap mode explicitly
```

The inventory (`ansible/inventory.ini`) is already wired to your
`remote_host`/`remote_user`/`remote_port` from `project.yaml`.

Guide: https://domuscloud.cc/docs/how-to/provision-a-host/
