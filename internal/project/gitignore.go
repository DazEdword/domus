package project

import (
	"fmt"
	"os"
	"path/filepath"
)

// GitIgnoreName is the safety ignore file seeded at the project root.
const GitIgnoreName = ".gitignore"

// GitIgnoreContents keeps a naive "track everything" from leaking age
// identities or plaintext secrets. Encrypted secrets and .domus/state.json
// are deliberately NOT ignored — they belong in git.
const GitIgnoreContents = `# Domus — age identities and plaintext secrets must never be
# committed. Encrypted deploy/env/secrets.*.enc.yaml and
# .domus/state.json ARE meant to be tracked; they are not ignored here.
.sops/
/secrets/
*.key
id_rsa*

# Local editor / OS noise
.env.local
*.swp
.DS_Store
__pycache__/
*.pyc

# Local overrides for generated env files (generated ones are committed)
.env.*.local
`

// SeedGitIgnore writes the safety .gitignore only when the project has
// none; an existing file is the user's and never touched. created reports
// whether the file was written. Seeding must run BEFORE a project is
// advised into git, so following that advice can never commit what this
// file protects.
func SeedGitIgnore(projectRoot string) (created bool, err error) {
	path := filepath.Join(projectRoot, GitIgnoreName)
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.WriteFile(path, []byte(GitIgnoreContents), 0o644); err != nil {
		return false, fmt.Errorf("failed to write %s: %w", path, err)
	}
	return true, nil
}
