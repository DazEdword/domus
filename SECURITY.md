# Security Policy

Domus manages the keys to a family's self-hosted cloud — sops/age vaults, SSH
hardening, edge TLS, backups — so security reports get priority treatment.

## Supported Versions

Domus is pre-1.0 and moves fast; only the **latest release** is supported.
Fixes ship forward in the next release (the pipeline auto-tags from `main`),
and older 0.x releases are not backported. If you are pinned to an older
version, upgrade before reporting — many issues are already gone.

## Reporting a Vulnerability

Use **private vulnerability reporting** on GitHub: open a report from the
[security tab](https://github.com/DazEdword/domus/security/advisories/new).
The report is visible only to you and the maintainer, and you can collaborate
on a fix privately. If GitHub is unavailable to you, email
eduardo@gottabegarabi.com — no PGP key yet, so don't include live secrets in
the first message; describe the issue and we'll arrange a channel.

Please **don't** open a public issue, PR, or discussion with the details
before triage.

| Commitment               | Target                                                                                           |
| ------------------------ | ------------------------------------------------------------------------------------------------ |
| Triage / acknowledgement | Within 7 days                                                                                    |
| Fix targeted             | ~30 days for high/critical; timeline agreed with the reporter                                    |
| Disclosure               | Coordinated: private advisory until the fix ships, or 90 days from report, whichever comes first |
| Credit                   | Reporter named in the advisory, if they want to be                                               |

## Scope

**In scope** — findings you can report through the channel above:

- The `domus` CLI itself: command/path traversal, secret material leaking
  into logs, shell history, world-readable files, or process listings;
  insecure defaults in the compose/Ansible/Caddy/Caddyfile templates it
  renders.
- Authentication or network-exposure regressions in the generated stack
  (the Authelia/LLDAP/Caddy wiring as domus ships it).
- Release integrity: anything that could poison built artifacts or the CI
  pipeline — including the GitHub settings of this repository.

**Out of scope**:

- Your deployment after you change it: custom compose overrides, app vulns
  in upstream services (Immich, Seafile, AFFiNE, Firefly III, …) — report
  those to their projects.
- Attacks that require already-possessing your age private keys, your ops
  machine's shell, or your Backup Key.
- Vulnerabilities in pinned dependencies that the Go module graph carries
  but the binary never calls (see the dependency posture below — these are
  tracked and triaged, not treated as novel reports).

## The Threat Model (how domus is designed to protect you)

- **Client-side encryption, always.** Environment secrets live as sops+age
  vaults (`deploy/env/secrets.<env>.enc.yaml`). The age private keys stay on
  the ops machine under `.sops/` (gitignored, and `.gitignore` + CI secret
  scanning both enforce they never get committed). Plaintext is materialized
  only in-process, never in the repo or on the target host.
- **The target host never holds the keys.** For remote (`prod`/`homelab`)
  deploys, domus decrypts locally and injects values into the remote
  `docker compose` invocation over the SSH control channel; the repo sync
  deliberately excludes `.sops/`.
- **Backups are encrypted end-to-end** (restic) before anything reaches
  Backblaze B2 or the local backup disk.
- **SSH hardening at provision time** and TLS at the edge only (Caddy +
  Authelia in front of every app unless explicitly self-managed).

## Supply Chain

- Releases build only from `main` commits, on GitHub-hosted runners, via
  GoReleaser. The pipeline stores **no long-lived tokens**: the release tag
  is pushed with the job's `GITHUB_TOKEN` and the signing run is started
  with `workflow_dispatch`, so nothing can be exfiltrated from repo secrets
  that isn't needed, and no PAT can outlive the workflow.
- Every release's checksum file is signed **keyless with Sigstore/cosign**,
  binding each artifact set to this repo's `release.yml` workflow run at the
  release tag (identity `release.yml@refs/tags/vX.Y.Z` from v0.55.0 onward).
  The [README](README.md#verifying-a-release) has a copy-paste verify.
- Known accepted finding: GO-2026-7067 (Moby Swarm overlay frame injection,
  reachable only through `github.com/docker/docker` packages that the
  Docker Compose SDK pulls into the import graph). No upstream fix exists;
  domus uses the Compose SDK for local `docker compose up`, never Swarm.
  Re-triaged whenever Moby ships a patched release. `govulncheck ./...`
  runs in CI-adjacent review before each public release.

## CI Scanning

TruffleHog secret scanning and Trivy run on every PR (`verify.yml`);
Dependabot opens update PRs for Go modules, Actions, and Docker bases.
A finding here is a normal bug — open a regular issue, not a private report.
