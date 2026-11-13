package project

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAt(t *testing.T) {
	p := At("/home/me/akalule")

	assert.Equal(t, "/home/me/akalule", p.ProjectRoot)
	assert.Equal(t, filepath.Join("/home/me/akalule", "scripts"), p.ScriptsDir)
	assert.Equal(t, filepath.Join("/home/me/akalule", "deploy"), p.DeployDir)
	assert.Equal(t, filepath.Join("/home/me/akalule", "deploy", "docker"), p.DockerDir)
	assert.Equal(t, filepath.Join("/home/me/akalule", "deploy", "configs"), p.ConfigDir)
	assert.Equal(t, filepath.Join("/home/me/akalule", "project.yaml"), p.ProjectFile)
	assert.Equal(t, filepath.Join("/home/me/akalule", ".akalule"), p.MetaDir)
	assert.Equal(t, filepath.Join("/home/me/akalule", ".akalule", "state.json"), p.StateFile)
	assert.Equal(t, filepath.Join("/home/me/akalule", "deploy", "env"), p.EnvDir)
}

func TestLayoutRelativePaths(t *testing.T) {
	// The Rel builders are the layout contract; remote callers join them
	// onto cfg.RemoteDir, so pin every spelling.
	assert.Equal(t, "deploy", DeployDirRel())
	assert.Equal(t, filepath.Join("deploy", "docker"), DockerDirRel())
	assert.Equal(t, filepath.Join("deploy", "env"), EnvDirRel())
	assert.Equal(t, filepath.Join("deploy", "docker", "docker-compose.yml"), ComposeBaseRel())
	assert.Equal(t, filepath.Join("deploy", "docker", "docker-compose.dev.yml"), ComposeFileRel("dev"))
	assert.Equal(t, filepath.Join("deploy", "docker", "docker-compose.otel.yml"), ComposeOtelRel())
	assert.Equal(t, filepath.Join("deploy", "docker", "docker-compose.dev.restore.yml"), ComposeRestoreRel())
	assert.Equal(t, filepath.Join("deploy", "env", ".env.prod"), EnvFileRel("prod"))
	assert.Equal(t, filepath.Join("deploy", "env", "secrets.prod.enc.yaml"), SecretsFileRel("prod"))
	assert.Equal(t, ".sops.yaml", SopsConfigRel())
	assert.Equal(t, filepath.Join(".sops", "dev", "keys.txt"), SopsKeysFileRel("dev"))
}

func TestPathsAccessors(t *testing.T) {
	root := "/home/me/akalule"
	p := At(root)

	assert.Equal(t, []string{
		filepath.Join(root, "deploy", "docker", "docker-compose.yml"),
		filepath.Join(root, "deploy", "docker", "docker-compose.homelab.yml"),
	}, p.ComposeFiles("homelab"))
	assert.Equal(t, filepath.Join(root, "deploy", "docker", "docker-compose.yml"), p.ComposeBase())
	assert.Equal(t, filepath.Join(root, "deploy", "docker", "docker-compose.dev.yml"), p.ComposeFile("dev"))
	assert.Equal(t, filepath.Join(root, "deploy", "docker", "docker-compose.otel.yml"), p.ComposeOtel())
	assert.Equal(t, filepath.Join(root, "deploy", "docker", "docker-compose.dev.restore.yml"), p.ComposeRestore())
	assert.Equal(t, filepath.Join(root, "deploy", "env", ".env.dev"), p.EnvFile("dev"))
	assert.Equal(t, filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"), p.SecretsFile("dev"))
	assert.Equal(t, filepath.Join(root, ".sops.yaml"), p.SopsConfigFile())
	assert.Equal(t, filepath.Join(root, ".sops", "prod", "keys.txt"), p.SopsKeysFile("prod"))

	// The accessors must agree with the direct directory fields.
	assert.Equal(t, p.DockerDir, filepath.Dir(p.ComposeFile("dev")))
	assert.Equal(t, p.EnvDir, filepath.Dir(p.EnvFile("dev")))
}

func writeMarker(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"), []byte("environments: {}\n"), 0o600))
}

func TestDiscoverFindsMarkerInParent(t *testing.T) {
	root := t.TempDir()
	writeMarker(t, root)
	nested := filepath.Join(root, "deploy", "docker", "caddy")
	require.NoError(t, os.MkdirAll(nested, 0o755))

	p, err := Discover(nested)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(root), filepath.Clean(p.ProjectRoot))
}

func TestDiscoverFindsMarkerInSelf(t *testing.T) {
	root := t.TempDir()
	writeMarker(t, root)

	p, err := Discover(root)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(root), filepath.Clean(p.ProjectRoot))
}

func TestDiscoverNotFound(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "nowhere")
	require.NoError(t, os.MkdirAll(empty, 0o755))

	_, err := Discover(empty)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no akalule project found")
	assert.Contains(t, err.Error(), "--dir")
}
