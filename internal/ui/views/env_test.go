package views

import (
	"bytes"
	"testing"

	"github.com/dazedword/domus/internal/secrets"
	"github.com/dazedword/domus/internal/ui"
	"github.com/stretchr/testify/assert"
)

func TestRenderSecretsBackupFileMode(t *testing.T) {
	var out bytes.Buffer
	RenderSecretsBackup(ui.NewPlain(&out, nil), &secrets.BackupResult{
		Path: "/home/u/.local/share/domus/backups/domus-secrets-backup-demo-20261204-093000.tar.gz",
		Envs: []secrets.BackupEnv{
			{Name: "dev", Files: []string{".sops/dev/keys.txt", "credentials/dev.txt"}},
			{Name: "prod"},
		},
		Warnings: []secrets.BackupWarning{{Env: "prod", Note: "no age identity at .sops/prod/keys.txt"}},
	})

	got := out.String()
	assert.Contains(t, got, "Secrets bundle: /home/u/.local/share/domus/backups/")
	assert.Contains(t, got, "dev")
	assert.Contains(t, got, "nothing found to include", "an env with zero files reads as missing")
	assert.Contains(t, got, "prod: no age identity")
	assert.Contains(t, got, "Next steps (this backup is plaintext!)")

	// The routine is path-specific: the printed commands name the real bundle.
	assert.Contains(t, got, "age -r <your-personal-age-pubkey> -o "+
		"/home/u/.local/share/domus/backups/domus-secrets-backup-demo-20261204-093000.tar.gz.age")
	assert.Contains(t, got, "shred -u /home/u/.local/share/domus/backups/")
	// The blocks shared with streamed mode still render, numbered.
	assert.Contains(t, got, "  3. Verify it before trusting it:")
	assert.Contains(t, got, "must be listed")
	assert.Contains(t, got, "Two or more copies in different locations", "the shared store advice renders")
	assert.NotContains(t, got, "password manager", "no lifestyle prescriptions from the CLI")
}

func TestRenderSecretsBackupStreamMode(t *testing.T) {
	var out bytes.Buffer
	RenderSecretsBackup(ui.NewPlain(&out, nil), &secrets.BackupResult{
		Streamed: true,
		Path:     "stdout",
		Envs:     []secrets.BackupEnv{{Name: "dev", Files: []string{".sops/dev/keys.txt"}}},
	})

	got := out.String()
	assert.Contains(t, got, "streamed to stdout")
	assert.Contains(t, got, "Keep your backup")
	assert.Contains(t, got, "tar tzf -")
	assert.Contains(t, got, "must be listed", "the shared verify listing block renders here too")
	assert.NotContains(t, got, "shred", "nothing on disk to destroy")
	assert.NotContains(t, got, "age -r", "the pipe already encrypted")
}
