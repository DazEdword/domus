# Security Policy

Domus is a project built with privacy, transparency, and security in mind.
Any security reports will get priority treatment.

## Supported Versions

Domus is pre-1.0 and moves fast; only the **latest release** is supported.
Fixes ship forward in the next release (the pipeline auto-tags from `main`),
and older 0.x releases are not backported. If you are pinned to an older
version, please upgrade before reporting.

## Reporting a Vulnerability

Use **private vulnerability reporting** on GitHub: open a report from the
[security tab](https://github.com/DazEdword/domus/security/advisories/new).
The report is visible only to you and the maintainer, and you can collaborate
on a fix privately. If GitHub is unavailable to you, email
support@domuscloud.cc. Please don't include live secrets in
the first message; describe the issue and we'll arrange a channel.

Please **don't** open a public issue, PR, or discussion with the details
before triage.

| Commitment | Target |
|------------|--------|
| Credit | Reporter named in the advisory, if they want to be. |
| Acknowledgement | We aim to acknowledge security reports as soon as reasonably possible. |
| Initial Assessment | Reports will be reviewed based on severity, impact, and available maintainer capacity. |
| Communication | We will make reasonable efforts to keep the reporter informed of significant developments. |
| Remediation | Confirmed vulnerabilities will be addressed as appropriate, prioritising severity and impact. |
| Disclosure | We will coordinate public disclosure with the reporter where practical, taking affected users' safety into account. |
| Security Advisories | Relevant security fixes and advisories will be published through the repository's established channels. |
| Supported Versions | Security fixes will be considered for actively maintained versions, subject to maintainer availability. |

## Scope

**In scope** — findings you can report through the channel above:

- The `domus` CLI itself: commands, secret material leaking
  into logs, shell history, world-readable files, or process listings;
  insecure defaults in the compose/Ansible/Caddy/Caddyfile templates it
  renders.
- Authentication or network-exposure regressions in the generated stack
  (the Authelia/LLDAP/Caddy wiring as domus ships it).
- Release integrity: anything that could poison built artifacts or the CI
  pipeline — including the GitHub settings of this repository.

**Out of scope**:

- Your deployment after you change it: custom compose overrides, app vulns
  in upstream services (Immich, Seafile, AFFiNE, Firefly III…). Please report
  those to their projects.
- Attacks that require already-possessing your age private keys, your ops
  machine's shell, or your Backup Key.
- Vulnerabilities in pinned dependencies that the Go module graph carries
  but the binary never calls (see the dependency posture below — these are
  tracked and triaged, not treated as novel reports).

## The Threat Model (how domus is designed to protect you)

- **Client-side encryption.** Environment secrets live as sops+age
  vaults (`deploy/env/secrets.<env>.enc.yaml`). The age private keys stay on
  the ops machine under `.sops/` (gitignored, and `.gitignore` + CI secret
  scanning both enforce they never get committed). Plaintext is materialized
  only in-process, never in the repo or on the target host.
- **The target host never holds the keys.** For remote (`prod`/`homelab`)
  deploys, domus decrypts locally and streams the values into the remote
  `docker compose` invocation through the SSH channel's stdin — never as
  process arguments, so nothing secret appears in `ps` on either side of the
  hop. Interactive sessions stage the environment into a RAM-only tmpfs file
  on the target for the session's duration (removed on exit; plaintext never
  touches disk). The repo sync deliberately excludes `.sops/`.
- **Remote backups are encrypted before transport** (restic): nothing reaches
  Backblaze B2 (or any `rest:`/`s3:` target) except restic's own encrypted
  repository. The **optional homelab local mirror is a plaintext, directly
  restorable copy**. It exists for extra redudancy and fast machine recovery and leans on
  the physical/trust boundary of the local backup drive. That drive is yours
  to encrypt (LUKS, an encrypted mount, etc.); domus treats it as trusted
  storage and does not double-encrypt it. If you cannot trust the local
  disk, disable the local mirror and keep only the encrypted remote target.
- **SSH hardening at provision time** and TLS at the edge only (Caddy +
  Authelia in front of every app unless explicitly self-managed).
- **The password vault (`passwords`) keeps its encryption on your side.** Vaultwarden runs SSO-only: Authelia
  answers *who*, and the master password is still what decrypts the data. SSO therefore cannot replace or recover it. A family member who loses their master password loses that
  vault; back up the vault, not the password. A family that does not want the
  vault disables it explicitly (`services.passwords: false`);
  
  The server-admin panel runs without an admin token on purpose, so the whole
  `/admin` prefix is gated at the edge (Caddy forward-auth → Authelia rule
  requiring the `admin` group. The container port is never published. That makes
  the gateway the single control: adding an admin
  route outside `/admin`, publishing the port, or routing the host directly to
  the container bypasses it.
  Organizations are invite-only: signups stay closed, only the manifest's admin
  users may create an organization (`ORG_CREATION_USERS`, `none` when an
  environment has no admin), and membership always the user to join. Auto joining an org waits on
  [vaultwarden#7422](https://github.com/dani-garcia/vaultwarden/pull/7422).
- **The `dev` persona is a local, ephemeral environment by contract.** It
  ships public fallback credentials (throwaway demo passwords, self-signed
  TLS) so the loopback stack works out of the box, and it is load-enforced
  as local-only: a `project.yaml` that points `dev` at a `remote_host` is
  rejected at parse, never deployed. Deploy real workloads to `prod` or
  `homelab`, which fail closed on missing secrets and bind management
  ports to loopback.

## Supply Chain

- Releases build only from `main` commits, on GitHub-hosted runners, via
  GoReleaser.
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

CodeQL (`codeql.yml`) analyzes the Go sources on every PR, push to `main`
and weekly, publishing to GitHub code scanning.

Hadolint lints the shipped
Dockerfiles (`build-and-test.yml`).

TruffleHog secret scanning and Trivy
run on every PR (`verify.yml`).

Dependabot opens update PRs for Go
modules, Actions, and Docker bases.

A finding here is a normal bug, please open a regular
issue, not a private report.
