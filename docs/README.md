# Domus Documentation (Developer)

This folder documents **the code**: how the tooling repo is laid out and how its
internal layers fit together. It is deliberately narrow.

Everything about _using_ Domus — setup, deployment, environments, operations,
recovery, troubleshooting — lives at **[domuscloud.cc/docs](https://domuscloud.cc/docs)**,
organized by the Diátaxis framework (tutorials · how-to · reference · explanation).
If a doc answers "how do I run/operate/adopt this?" it belongs in the website
repo, not here.

## Documents

| Document                                 | Description                                                                             |
| ---------------------------------------- | --------------------------------------------------------------------------------------- |
| [Project Structure](STRUCTURE.md)        | Tooling-repo layout, instance layout, internal layering, deployment transport internals |
| [Onboarding Architecture](ONBOARDING.md) | Derived state, the three surfaces, layering rules, adding a stage                       |

## Related

- **[../README.md](../README.md)** — repo overview, build & test, CLI shape, release verification
- **[../CONTRIBUTING.md](../CONTRIBUTING.md)** — dev workflow, code style, documentation policy
- **[../tests/e2e/README.md](../tests/e2e/README.md)** — Playwright e2e suite and CI memory budget

> The Ansible provisioning playbooks are shipped in the release binary's embedded
> payload (`internal/assets/static/deploy/provision/`) and materialized per instance
> under `deploy/provision/{vps,homelab}/` by `domus env generate`. How they are run
> is an operator concern — see the website's provisioning guide.
