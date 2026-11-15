package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The check command's CLI-level contract is guidance, not decryption: on
// an unbootstrapped project it must name the completing stage before any
// sops run is attempted, so these tests are deterministic on machines
// without the tooling installed.

func TestSecretsCheckGuidesToGenerate(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "secrets", "check", "--dir", root, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus env generate")
}

func TestSecretsCheckGuidesToSetup(t *testing.T) {
	root := fakeProject(t)
	_, err := run(t, "", "env", "generate", "--all", "--dir", root)
	require.NoError(t, err)

	_, err = run(t, "", "secrets", "check", "--dir", root, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus deploy setup -e dev")
}

func TestSecretsCheckRejectsUnknownEnv(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "secrets", "check", "--dir", root, "-e", "staging")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}
