package env

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func FuzzParseEnvFile(f *testing.F) {
	seeds := []string{
		"",
		"# comment only\n",
		"DOMAIN=dev.local\nENVIRONMENT=development\nRESTIC_ENABLE=false\n",
		"line without equals\n",
		"=\n=no key\nKEY=\n",
		"POSTGRES_PASSWORD=\"unclosed\n",
		"export PATH=$PATH\n",
		"KEY=a=b=c\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	loader := NewLoader(nil, "")
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(t.TempDir(), ".env.fuzz")
		require.NoError(t, os.WriteFile(path, data, 0o600))

		raw, err := loader.parseEnvFile(path)
		require.NoError(t, err)

		_ = loader.parseDomain(raw)
		_ = loader.parseSMTP(raw, Secrets{})
		_ = loader.parseRedis(raw, Secrets{})
		_ = loader.parsePostgres(raw, Secrets{})
		_ = loader.parseMariaDB(raw, Secrets{})
		_ = loader.parseRestic(raw, Secrets{})
	})
}

func FuzzParseSecretsJSON(f *testing.F) {
	seeds := []string{
		"",
		`{"POSTGRES_PASSWORD":"secret123","SMTP_PASSWORD":2026}`,
		`{"B2_ACCOUNT_ID":{"nested":"object"}}`,
		`{"unclosed`,
		`[1,2,3]`,
		`null`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	const safeWording = "failed to parse secrets JSON: a value has the wrong " +
		"type or the payload is corrupt (re-check it with 'domus secrets edit', " +
		"e.g. an unquoted numeric-looking secret)"

	loader := NewLoader(nil, "")
	f.Fuzz(func(t *testing.T, jsonStr string) {
		secrets, err := loader.parseSecretsJSON(jsonStr)
		if err != nil {
			assert.Equal(t, safeWording, err.Error())
			assert.Equal(t, Secrets{}, secrets)
		}
	})
}
