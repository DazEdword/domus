# Contributing to Akalule Cloud

Thank you for your interest in contributing to Akalule Cloud! This document provides guidelines and information for contributors.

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

- Go 1.26+
- Docker and Docker Compose
- Mage (`go install github.com/magefile/mage@v1.15.0`)
- age and SOPS (for secret management)
- shellcheck, yamllint, golangci-lint

### Quick Start

```bash
# Clone your fork
git clone https://github.com/YOUR_USERNAME/akalule-cloud.git
cd akalule-cloud

# Setup development environment
# (bootstraps .sops/dev/keys.txt + deploy/env/secrets.dev.enc.yaml;
# edit secrets later with `akalule secrets edit -e dev`. Never commit .sops/ or plaintext.)
akalule deploy setup -e dev

# Start development environment
akalule deploy up -e dev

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

# Generate mocks
mage test:generate
```

### Writing Tests

- Use `testify` for assertions
- Use table-driven tests when appropriate
- Mock external dependencies (see `internal/command/mock_runner.go`)
- Test both success and error paths
- Name tests descriptively: `TestFunctionName_scenario`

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

- Update README.md for user-facing changes
- Update docs/ for detailed guides
- Add comments for exported functions/types
- Keep code comments focused on "why", not "what"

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
- `internal/` - Go application code
- `deploy/` - Docker Compose and configuration files
- `docs/` - Documentation

## Getting Help

- Check existing documentation in `docs/`
- Search existing issues and discussions
- Ask questions in issues (use question label)

## License

By contributing, you agree that your contributions will be licensed under the GPL-3.0 License.

Thank you for contributing!
