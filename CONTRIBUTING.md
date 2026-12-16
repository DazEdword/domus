# Contributing to Domus

Thank you for your interest in contributing to Domus! This document provides guidelines and information for contributors.

## Code of Conduct

Please be respectful and constructive in all interactions. We're building software to help families take control of their digital privacy.

## How to Contribute

### Reporting Bugs

1. Check existing issues to avoid duplicates
2. Use the bug report template
3. Include:
   - Clear description of the issue
   - Steps to reproduce
   - Expected vs actual behavior
   - Environment details (OS, Docker version, etc.)
   - Relevant logs (`docker compose logs <service>`)

### Suggesting Features

1. Check existing issues and discussions
2. Use the feature request template
3. Explain the use case and benefits
4. Consider implementation complexity

### Submitting Changes

1. Fork the repository
2. Create a feature branch: `git checkout -b feat/your-feature`
3. Make your changes
4. Write or update tests
5. Run tests and linters: `mage test:unit && mage lint:all`
6. Commit with clear messages following [Conventional Commits](https://www.conventionalcommits.org/)
7. Push and create a Pull Request

## Development Setup

### Prerequisites

- Go 1.27+
- Docker and Docker Compose
- Mage (`go install github.com/magefile/mage@v1.17.2`)
- Dev toolchain (choose the options that suits you):
  - **[Mise](https://mise.jdx.dev)**: `mise.dev.toml` with dev tools, and `internal/assets/static/mise.toml` for
    the control-node tools.
  - **DevContainer**: open the repo in VS Code / Codespaces and all tools will be preinstalled.
  - Native installation: use your preferred installation method to get any deps above (check the source files for the list of deps).

### Quick Start

```bash
# Clone your fork
git clone https://github.com/YOUR_USERNAME/domus.git
cd domus

# Seed the ephemeral dev instance — the exact command the CI e2e job runs.
# Builds ./domus, copies project.sample.yaml into demo/, renders the deploy
# tree, and mints a throwaway age keypair + sealed secrets under demo/ only
# (no long-lived dev secret exists anywhere; demo/ is gitignored).
mage demo:bootstrap

# Start development environment (first time on a host: create the
# domusclouddemo-edge network and map the dev.home domains — see the
# next-steps output; then)
mage demo:up

# Run tests
mage test:unit

# Run linters
mage lint:all
```

### Using DevContainer

This project includes a devcontainer configuration for VS Code/Codespaces:

1. Open the repository in VS Code
2. Click "Reopen in Container" when prompted
3. All tools will be installed automatically

## Code Style

### Go Code

- Follow standard Go conventions
- Run `golangci-lint run --fix` before committing
- Use `mage format:run` for consistent formatting
- Write tests for new functionality
- Keep functions focused and small

### YAML/Configuration

- Use consistent indentation (2 spaces)
- Run `yamllint -d relaxed` to validate
- Use `mage format:run` to format with Prettier

### Shell Scripts

- Follow shellcheck recommendations
- Quote variables: `"$VAR"` not `$VAR`
- Use `set -e` for error handling

### Commit Messages

Follow [Conventional Commits](https://www.conventionalcommits.org/):

```text
feat: add support for new backup provider
fix: resolve authentication timeout issue
docs: update deployment guide with new steps
test: add unit tests for environment loader
refactor: simplify compose manager initialization
```

Types: `feat`, `fix`, `docs`, `style`, `refactor`, `test`, `chore`, `perf`, `ci`, `build`, `revert`

## Testing

### Running Tests

```bash
# Unit tests
mage test:unit

# With coverage
mage test:coverage

# Fuzz targets (per-target budget via DOMUS_FUZZ_TIME)
mage test:fuzz

# Generate mocks
mage test:generate
```

### Writing Tests

- Use `testify` for assertions
- Use table-driven tests when appropriate
- Mock external dependencies (see `internal/command/mock_runner.go`)
- Test both success and error paths
- Name tests descriptively: `TestFunctionName_scenario`
- New untrusted-input parsers get a `fuzz_test.go` target: `go test`
  replays its seeds, `mage test:fuzz` runs the generative half. Crashers
  land in `testdata/fuzz/` and stay as seeds.

### Test Structure

```go
func TestFunctionName_scenario(t *testing.T) {
    // Arrange
    mock := &mockDependency{}

    // Act
    result, err := FunctionUnderTest(mock)

    // Assert
    require.NoError(t, err)
    assert.Equal(t, expected, result)
}
```

## Documentation

Domus docs follow a strict split:

- **User-facing documentation** (setup, deployment, operations, recovery,
  troubleshooting — anything answering "how do I run this?") lives in the
  [domus-website](https://github.com/DazEdword/domus-website) repo
  (published at [domuscloud.cc/docs](https://domuscloud.cc/docs), Diátaxis-organized).
  A PR here that changes user-visible behavior should be paired with a website PR;
  do **not** add or grow operator guides in this repo.
- **This repo documents the code only**: [README.md](README.md) is the contributor
  index (build, test, release, CLI shape), [docs/](docs/README.md) holds internal
  architecture (layout, layering laws), and tool-adjacent notes like
  [tests/e2e/README.md](tests/e2e/README.md). Command behavior is documented by
  the CLI itself (`domus --help`) — keep help text as the source of truth instead
  of duplicating it in markdown.
- Add comments for exported functions/types; keep code comments focused on "why",
  not "what".

## Pull Request Process

1. Ensure all tests pass: `mage test:unit`
2. Ensure all linters pass: `mage lint:all`
3. Update documentation if needed
4. Request review from maintainers
5. Address review feedback
6. Squash commits if requested
7. Merge after approval

## Architecture Overview

See [docs/STRUCTURE.md](docs/STRUCTURE.md) for detailed project structure.

Key components:

- `magefiles/` - Task runner commands (Mage)
- `internal/` - Go application code (CLI, workflows, domain packages)
- `internal/assets/` - the distribution payload embedded into release binaries
  (templates + static deploy files; instances' `deploy/` trees are generated from here)
- `docs/` - Developer-facing documentation

## Getting Help

- Check existing documentation in `docs/`
- Search existing issues and discussions
- Ask questions in issues (use question label)

## License

By contributing, you agree that your contributions will be licensed under the GPL-3.0 License.

Thank you for contributing!
