package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeployDestroyDeclinesAtTypedWord(t *testing.T) {
	root := fakeProject(t)

	out, err := run(t, "nope\n", "deploy", "destroy", "--dir", root, "-e", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "This will delete all dev data!")
	assert.Contains(t, out, "Type 'destroy' to confirm:")
	assert.Contains(t, out, "WARN: Cancelled")
}

func TestDeployUpDevSkipsConfirmation(t *testing.T) {
	root := fakeProject(t)

	_, err := run(t, "", "deploy", "up", "--dir", root, "-e", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load env file")
}
