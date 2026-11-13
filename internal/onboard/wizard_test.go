package onboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/project"
)

// TestWriteAndReloadRoundTrip covers the disk-touching half of the wizard
// without a terminal: what init writes must be what the loader reads back.
func TestWriteAndReloadRoundTrip(t *testing.T) {
	paths := project.At(t.TempDir())
	data, err := testSpec(HostingVPS).YAML()
	require.NoError(t, err)

	proj, err := writeAndReload(&config.Manager{}, paths, data)
	require.NoError(t, err)
	require.FileExists(t, paths.ProjectFile)
	assert.Equal(t, []string{"dev", "prod"}, proj.SortedEnvironmentNames())

	// The bytes on disk are exactly what the generator rendered.
	onDisk, err := os.ReadFile(paths.ProjectFile)
	require.NoError(t, err)
	assert.Equal(t, string(data), string(onDisk))
}

// TestWriteAndReloadSurfacesWriteError pins that a failed write never
// reaches the reload — the loader must not see a half-written project.
func TestWriteAndReloadSurfacesWriteError(t *testing.T) {
	paths := project.At(filepath.Join(t.TempDir(), "missing", "dir"))
	_, err := writeAndReload(&config.Manager{}, paths, []byte("{}\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to write")
}
