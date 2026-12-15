package env

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// The failed-tool wording: stderr joins when it spoke, and silence
// never leaves a dangling colon on the sentence.
func TestToolErrorTail(t *testing.T) {
	base := errors.New("exit status 1")

	assert.Equal(t, "age-keygen failed: exit status 1",
		toolError("age-keygen", base, "\n \n").Error(),
		"an empty stream adds no tail")
	assert.Equal(t, "age-keygen failed: exit status 1: keygen: cannot create",
		toolError("age-keygen", base, "\nkeygen: cannot create\n").Error(),
		"what the tool said rides on the sentence, trimmed")
	assert.ErrorIs(t, toolError("age-keygen", base, ""), base, "the cause stays wrapped")
}

func TestKeyGenerator_GenerateAgeKey(t *testing.T) { // Skip if age-keygen is not available — asked of PATH itself, the
	// same way the audit's LookPath seam asks, rather than two hardcoded
	// install directories that silently skip on every other layout.
	if _, err := exec.LookPath("age-keygen"); err != nil {
		t.Skip("age-keygen not available")
	}

	gen := NewKeyGenerator()
	pubKey, privKey, err := gen.GenerateAgeKey()

	require.NoError(t, err)
	assert.NotEmpty(t, pubKey)
	assert.NotEmpty(t, privKey)
	assert.True(t, strings.HasPrefix(pubKey, "age1"))
	assert.True(t, strings.HasPrefix(privKey, "AGE-SECRET-KEY-"))
}

func TestKeyGenerator_GenerateRSAKey(t *testing.T) {
	// Same PATH-asked availability guard as the age keygen test: this
	// exercises the real openssl, which the generator shells out to.
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl not available")
	}

	gen := NewKeyGenerator()
	pem, err := gen.GenerateRSAKey()

	require.NoError(t, err)
	// Version-agnostic: openssl 1.x emits "BEGIN RSA PRIVATE KEY", 3.x
	// emits "BEGIN PRIVATE KEY" — both end in the same trailer.
	assert.Contains(t, pem, "PRIVATE KEY-----")
}

func TestSecretGenerator_GenerateSecret(t *testing.T) {
	gen := NewSecretGenerator()

	// Test different lengths
	tests := []struct {
		length int
	}{
		{16},
		{32},
		{64},
	}

	for _, tt := range tests {
		t.Run(string(rune(tt.length)), func(t *testing.T) {
			secret := gen.GenerateSecret(tt.length)
			assert.NotEmpty(t, secret)
			// hex encoding doubles the length
			assert.Equal(t, tt.length*2, len(secret))
			// Verify it's valid hex
			assert.Regexp(t, "^[0-9a-f]+$", secret)
		})
	}
}

func TestSecretGenerator_GenerateSecretUniqueness(t *testing.T) {
	gen := NewSecretGenerator()

	// Generate multiple secrets and ensure they're unique
	secrets := make(map[string]bool)
	for range 100 {
		secret := gen.GenerateSecret(16)
		assert.False(t, secrets[secret], "Generated duplicate secret")
		secrets[secret] = true
	}
}

func TestIndentString(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		indent   string
		expected string
	}{
		{
			name:     "single line",
			input:    "hello",
			indent:   "  ",
			expected: "  hello",
		},
		{
			name:     "multiple lines",
			input:    "line1\nline2\nline3",
			indent:   "  ",
			expected: "  line1\n  line2\n  line3",
		},
		{
			name:     "empty lines preserved",
			input:    "line1\n\nline3",
			indent:   "  ",
			expected: "  line1\n  line3",
		},
		{
			name:     "tab indent",
			input:    "line1\nline2",
			indent:   "\t",
			expected: "\tline1\n\tline2",
		},
		{
			name:     "empty input",
			input:    "",
			indent:   "  ",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IndentString(tt.input, tt.indent)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestMockKeyGenerator tests the mock implementation
func TestMockKeyGenerator(t *testing.T) {
	mock := NewMockKeyGenerator()

	pubKey, privKey, err := mock.GenerateAgeKey()
	require.NoError(t, err)
	assert.Equal(t, "age1test", pubKey)
	assert.Equal(t, "AGE-SECRET-KEY-TEST", privKey)

	rsaKey, err := mock.GenerateRSAKey()
	require.NoError(t, err)
	assert.Contains(t, rsaKey, "BEGIN RSA PRIVATE KEY")
}

// TestMockSecretGenerator tests the mock implementation
func TestMockSecretGenerator(t *testing.T) {
	mock := NewMockSecretGenerator()

	secret1 := mock.GenerateSecret(16)
	assert.Equal(t, "secret1", secret1)

	secret2 := mock.GenerateSecret(16)
	assert.Equal(t, "secret2", secret2)

	secret3 := mock.GenerateSecret(16)
	assert.Equal(t, "secret3", secret3)

	// Should return default after exhausting list
	secret4 := mock.GenerateSecret(16)
	assert.Equal(t, "mock-secret", secret4)
}

// TestMockKeyGeneratorWithErrors tests error handling
func TestMockKeyGeneratorWithErrors(t *testing.T) {
	mock := &MockKeyGenerator{
		AgeKeyErr: os.ErrNotExist,
		RSAKeyErr: os.ErrPermission,
	}

	_, _, err := mock.GenerateAgeKey()
	assert.ErrorIs(t, err, os.ErrNotExist)

	_, err = mock.GenerateRSAKey()
	assert.ErrorIs(t, err, os.ErrPermission)
}

type mockFileReaderWriter struct {
	readData  []byte
	readErr   error
	writeData []byte
	writeErr  error
}

func (m *mockFileReaderWriter) ReadFile(path string) ([]byte, error) {
	if m.readErr != nil {
		return nil, m.readErr
	}
	return m.readData, nil
}

func (m *mockFileReaderWriter) WriteFile(path string, data []byte, perm os.FileMode) error {
	m.writeData = data
	return m.writeErr
}

func TestUpdateSopsConfigAddsRules(t *testing.T) {
	initialConfig := `creation_rules:
  - path_regex: secrets\.dev\.enc\.(yaml|json)$
    age: age1devpub
`
	mockFS := &mockFileReaderWriter{
		readData: []byte(initialConfig),
	}

	err := UpdateSopsConfig(mockFS, "/path/.sops.yaml", "test", "age1testpub")
	require.NoError(t, err)

	content := string(mockFS.writeData)
	assert.Contains(t, content, `secrets\.test\.enc\.(yaml|json)$`)
	assert.Contains(t, content, `secrets/test/secrets\.yaml$`)
	assert.Contains(t, content, "age1testpub")
	assert.Contains(t, content, "age1devpub")
}

func TestUpdateSopsConfigIdempotent(t *testing.T) {
	initialConfig := `creation_rules:
  - path_regex: secrets\.test\.enc\.(yaml|json)$
    age: age1testpub
  - path_regex: secrets/test/secrets\.yaml$
    age: age1testpub
`
	mockFS := &mockFileReaderWriter{
		readData: []byte(initialConfig),
	}

	err := UpdateSopsConfig(mockFS, "/path/.sops.yaml", "test", "age1testpub")
	require.NoError(t, err)

	var cfg sopsConfig
	require.NoError(t, yaml.Unmarshal(mockFS.writeData, &cfg))

	encCount := 0
	plainCount := 0
	for _, rule := range cfg.CreationRules {
		if strings.Contains(rule.PathRegex, `secrets\.test\.enc`) {
			encCount++
		}
		if strings.Contains(rule.PathRegex, `secrets/test/secrets`) {
			plainCount++
		}
	}

	assert.Equal(t, 1, encCount, "Should have exactly one encrypted rule")
	assert.Equal(t, 1, plainCount, "Should have exactly one plaintext rule")
}

func TestUpdateSopsConfigCreatesFileWhenMissing(t *testing.T) {
	tmpDir := t.TempDir()
	sopsPath := filepath.Join(tmpDir, ".sops.yaml")
	// Use the real file manager so the file is actually created
	fs := &realFileReaderWriter{}

	err := UpdateSopsConfig(fs, sopsPath, "test", "age1testpub")
	require.NoError(t, err)

	// Verify the file was created with the correct rules
	data, err := os.ReadFile(sopsPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "secrets\\.test\\.enc")
	assert.Contains(t, string(data), "age1testpub")
}

// realFileReaderWriter implements fileReaderWriter using the real filesystem
type realFileReaderWriter struct{}

func (r *realFileReaderWriter) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (r *realFileReaderWriter) WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func TestAgeVaultRecipients(t *testing.T) {
	fs := &mockFileReaderWriter{readData: []byte(`data: ENC[AES256_GCM,data:x]
sops:
    age:
        - enc: |
            -----BEGIN AGE ENCRYPTED FILE-----
            ----
          recipient: age1recipientone
        - enc: |
            ----
          recipient: age1recipienttwo
    version: "3.13.0"
`)}

	recipients, err := AgeVaultRecipients(fs, "/any")
	require.NoError(t, err)
	assert.Equal(t, []string{"age1recipientone", "age1recipienttwo"}, recipients)
	assert.True(t, HasAgeRecipient(recipients, "age1recipienttwo"))
	assert.False(t, HasAgeRecipient(recipients, "age1unknown"))
}

func TestAgeVaultRecipientsUnparseableFile(t *testing.T) {
	fs := &mockFileReaderWriter{readData: []byte("enc\n")}

	_, err := AgeVaultRecipients(fs, "/any")
	require.Error(t, err, "a non-SOPS document must not read as an empty recipient list")
}

func TestAgeVaultRecipientsNonAgeBackend(t *testing.T) {
	fs := &mockFileReaderWriter{readData: []byte("sops:\n    pgp:\n        - fp: ABCD\n")}

	recipients, err := AgeVaultRecipients(fs, "/any")
	require.NoError(t, err)
	assert.Empty(t, recipients, "a pgp-sealed vault has no age recipients, and that is not an error")
}
