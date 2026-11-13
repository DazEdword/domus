# Akalule Cloud Infra

Akalule Cloud's infrastructure, server configuration, and other ops utilities.

## Prerequisites

- Docker Engine `28.5.1`
- Ansible `2.19.3` (control machine)
- Ansible Lint ``25.9.2
- Sudo/root privileges on target server(s)

## VPS Configuration: Ubuntu 25 VPS Security Hardening

An Ansible playbook for automated security hardening of Ubuntu 25 VPS instances, implementing industry best practices for server protection.

## Overview

This playbook automates the security configuration of Ubuntu 25 VPS servers by implementing multiple layers of protection, from user management to network security and malware scanning.

**Reference Guide:** Based on [Krystal's VPS Security Guide](https://krystal.io/blog/post/securing-and-hardening-your-vps)

## Features

The playbook performs the following security hardening tasks:

- **System Updates** - Ensures all packages are up-to-date with latest security patches.
- **Admin User Creation** - Sets up a dedicated administrative user with proper permissions.
- **SSH Hardening** - Configures secure SSH access (disables root login, configures key-based auth).
- **Firewall Configuration (UFW)** - Sets up Uncomplicated Firewall with secure default rules.
- **Fail2Ban Installation** - Protects against brute-force attacks by banning suspicious IPs.
- **Docker Installation** - Installs Docker for containerized application deployment.
- **Anti-Malware (ClamAV)** - Installs antivirus scanning capabilities.
- **Additional Security Measures** - Applies miscellaneous security configurations.
- **Security Audit Script** - Installs tools for ongoing security monitoring.
- **Completion Logging** - Displays summary of applied configurations.

## Usage

1. Update your inventory file with target VPS server(s) in the `vps_servers` group
2. Run the playbook:

```bash
   make vps-playbook
```

## Security Considerations

- Review each task file before execution to ensure configurations match your requirements.
- After SSH hardening, ensure you can authenticate before closing your current session.
- Regularly update and re-run the playbook to maintain security posture.

## Post-Installation

After successful execution:

- Verify SSH access with the new admin user
- Review firewall rules with `sudo ufw status`
- Check Fail2Ban status with `sudo fail2ban-client status`
- Review completion logs for any warnings or errors
