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

// specFor mirrors internal/project's test fixture intent (a fully filled
// spec) through the public API: this test owns the cross-package
// contract "what init writes, env generate renders".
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

// TestGeneratedProjectRendersEndToEnd is the contract: whatever init writes,
// env generate must render for every generated environment with the real
// templates/ tree.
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

			// Every environment must render cleanly.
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
				assert.Contains(t, caddy, "cert_issuer acme") // deSEC DNS-01
				assert.Contains(t, caddy, "admin caddy:2019")
			} else {
				assert.NotContains(t, caddy, "cert_issuer acme")
				assert.Contains(t, caddy, "admin off")
			}

			// Resource presets land in the override compose.
			compose := string(files["deploy/docker/docker-compose."+hostingEnv+".yml"])
			assert.Contains(t, compose, "memory: 1536M") // 2 users -> small tier
		})
	}
}
