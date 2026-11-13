package env

// MockKeyGenerator is a mock implementation of KeyGenerator
type MockKeyGenerator struct {
	AgeKeyPub  string
	AgeKeyPriv string
	AgeKeyErr  error
	RSAKey     string
	RSAKeyErr  error
}

// GenerateAgeKey returns mock age key data
func (m *MockKeyGenerator) GenerateAgeKey() (string, string, error) {
	return m.AgeKeyPub, m.AgeKeyPriv, m.AgeKeyErr
}

// GenerateRSAKey returns mock RSA key data
func (m *MockKeyGenerator) GenerateRSAKey() (string, error) {
	return m.RSAKey, m.RSAKeyErr
}

// MockSecretGenerator is a mock implementation of SecretGenerator
type MockSecretGenerator struct {
	Secrets []string
	index   int
}

// GenerateSecret returns the next mock secret
func (m *MockSecretGenerator) GenerateSecret(length int) string {
	if m.index >= len(m.Secrets) {
		return "mock-secret"
	}
	secret := m.Secrets[m.index]
	m.index++
	return secret
}

// NewMockKeyGenerator creates a new MockKeyGenerator with default test values
func NewMockKeyGenerator() *MockKeyGenerator {
	return &MockKeyGenerator{
		AgeKeyPub:  "age1test",
		AgeKeyPriv: "AGE-SECRET-KEY-TEST",
		RSAKey: `-----BEGIN RSA PRIVATE KEY-----
MIIEpAIBAAKCAQEA0Z3VS5JJcds3xfn/ygWyF8PbnGy0AHB7MhgHcTz6sE2I2yPB
aNlOQnEbSbz3FJvqOqQj5t6hZ8wZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZ
QZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZQZ
-----END RSA PRIVATE KEY-----`,
	}
}

// NewMockSecretGenerator creates a new MockSecretGenerator with test values
func NewMockSecretGenerator() *MockSecretGenerator {
	return &MockSecretGenerator{
		Secrets: []string{"secret1", "secret2", "secret3"},
	}
}
