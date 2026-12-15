package control

import (
	"regexp"
	"testing"

	"github.com/dazedword/domus/internal/assets"
	"github.com/stretchr/testify/require"
)

func TestAnsibleSecretsToolsTrackCanonicalPins(t *testing.T) {
	data, err := assets.FS.ReadFile("static/deploy/provision/vps/ansible/roles/vps/tasks/install-sops-age.yml")
	require.NoError(t, err, "provisioning role must remain embedded")
	role := string(data)

	canonical := MustCanonical()
	cases := []struct {
		key      string
		taskVar  string
		fileVar  string
		fileRe   string
		fileWant string
	}{
		{"github:getsops/sops", "SOPS_VERSION", "sops",
			`SOPS_SHA256="[0-9a-f]{64}"`, "sops digest"},
		{"github:FiloSottile/age", "AGE_VERSION", "age",
			`AGE_SHA256="[0-9a-f]{64}"`, "age digest"},
	}
	for _, tc := range cases {
		req, ok := canonical.Tool(tc.key)
		require.True(t, ok, "canonical manifest lost %s", tc.key)

		m := regexp.MustCompile(tc.taskVar + `="(v[0-9][^"]*)"`).FindStringSubmatch(role)
		require.NotNil(t, m, "%s version not declared in the role", tc.fileWant)
		require.Equal(t, "v"+req.Pin, m[1],
			"%s: role installs %s, this build pins %s — bump them together",
			tc.fileWant, m[1], req.Pin)

		// Each architecture branch must carry a pinned digest, not a
		// bare download.
		sums := regexp.MustCompile(tc.fileRe).FindAllString(role, -1)
		require.GreaterOrEqual(t, len(sums), 2, "%s: pin a SHA-256 per supported arch", tc.fileWant)
	}
}
