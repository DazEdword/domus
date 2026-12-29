package render

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/project"
)

// specFor builds a filled Spec through the public API.
func specFor(hosting project.Hosting) project.Spec {
	return project.Spec{
		ProjectSlug:      "mycloud",
		ProjectName:      "My Cloud",
		Hosting:          hosting,
		Domain:           "cloud.example.org",
		AdminEmail:       "admin@cloud.example.org",
		AcmeEmail:        "acme@cloud.example.org",
		RemoteHost:       "203.0.113.10",
		RemoteUser:       "deploy",
		Timezone:         "Europe/Berlin",
		SMTPHost:         "smtp.example.org",
		SMTPPort:         587,
		SMTPUser:         "hello@cloud.example.org",
		ResticRepository: "b2:my-bucket",
		Users: []config.LLDAPUser{
			{ID: "admin", Email: "admin@cloud.example.org", DisplayName: "Admin", Groups: []string{"admin"}},
			{ID: "fam", Email: "fam@cloud.example.org", DisplayName: "Family", Groups: []string{"family"}},
		},
		Base: project.DefaultBase(),
	}
}

// TestGeneratedProjectRendersEndToEnd guards what init writes and env generate renders.
func TestGeneratedProjectRendersEndToEnd(t *testing.T) {
	for _, hosting := range []project.Hosting{project.HostingHomelab, project.HostingVPS} {
		t.Run(string(hosting), func(t *testing.T) {
			data, err := specFor(hosting).YAML()
			require.NoError(t, err)

			root := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), data, 0o600))

			svc := NewService(project.At(root), nil)
			hostingEnv := "homelab"
			if hosting == project.HostingVPS {
				hostingEnv = "prod"
			}

			for _, name := range []string{"dev", hostingEnv} {
				files, err := svc.RenderEnv(name)
				require.NoError(t, err, name)
				require.NotEmpty(t, files)
			}

			files, err := svc.RenderEnv(hostingEnv)
			require.NoError(t, err)
			caddy := string(files["deploy/configs/caddy/Caddyfile."+hostingEnv])
			require.NotEmpty(t, caddy)
			assert.Contains(t, caddy, "https://auth.cloud.example.org {")
			if hosting == project.HostingHomelab {
				assert.Contains(t, caddy, "cert_issuer acme")
				assert.Contains(t, caddy, "admin caddy:2019")
			} else {
				assert.NotContains(t, caddy, "cert_issuer acme")
				assert.Contains(t, caddy, "admin off")
			}

			compose := string(files["deploy/docker/docker-compose."+hostingEnv+".yml"])
			assert.Contains(t, compose, "memory: 1536M") // small tier
		})
	}
}

func TestGeneratedProjectWithDisabledServicesRendersWithoutThem(t *testing.T) {
	spec := specFor(project.HostingHomelab)
	spec.Services = map[string]bool{
		config.ServicePhotos: false,
		config.ServiceDrive:  false,
	}
	data, err := spec.YAML()
	require.NoError(t, err)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), data, 0o600))

	svc := NewService(project.At(root), nil)
	files, err := svc.RenderEnv("homelab")
	require.NoError(t, err)

	compose := string(files["deploy/docker/docker-compose.homelab.yml"])
	assert.NotContains(t, compose, "image: "+spec.Base.Images.Immich, "photos container must not render")
	assert.NotContains(t, compose, "image: "+spec.Base.Images.Seafile, "drive container must not render")
	assert.NotContains(t, compose, "\n  immich-server:\n")
	assert.NotContains(t, compose, "\n  immich-machine-learning:\n")
	assert.NotContains(t, compose, "\n  seafile:\n")
	assert.NotContains(t, compose, "\n  seafile-db:\n")
	assert.NotContains(t, compose, "photos.cloud.example.org")
	assert.NotContains(t, compose, "drive.cloud.example.org")
	assert.NotContains(t, compose, "MariaDB on 127.0.0.1:3306")
	assert.Contains(t, string(files["deploy/docker/docker-compose.yml"]), "image: "+spec.Base.Images.Authelia)

	caddy := string(files["deploy/configs/caddy/Caddyfile.homelab"])
	assert.NotContains(t, caddy, "photos.cloud.example.org")
	assert.NotContains(t, caddy, "drive.cloud.example.org")
	assert.Contains(t, caddy, "https://auth.cloud.example.org {")

	initScript := string(files["deploy/configs/postgresql/init-databases.sh"])
	assert.NotContains(t, initScript, "IMMICH_DB_PASSWORD")
	assert.Contains(t, initScript, "AFFINE_DB_PASSWORD")
	assert.Contains(t, initScript, "EXPECTED_DBS=\"authelia affine vaultwarden\"", "the vault ships enabled")
}
