package env

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"gopkg.in/yaml.v3"
)

// KeyGenerator provides cryptographic key generation capabilities
type KeyGenerator interface {
	GenerateAgeKey() (publicKey, privateKey string, err error)
	GenerateRSAKey() (string, error)
}

// SecretGenerator provides random secret generation
type SecretGenerator interface {
	GenerateSecret(length int) string
}

// RealKeyGenerator implements KeyGenerator using external tools
type RealKeyGenerator struct{}

// NewKeyGenerator creates a new RealKeyGenerator
func NewKeyGenerator() KeyGenerator {
	return &RealKeyGenerator{}
}

// GenerateAgeKey generates an age keypair with age-keygen, reading the
// identity from its stdout: the private key never touches a temp file, so
// there is no window in which a shared /tmp — or a PID-derived name an
// attacker can guess and pre-create — holds it. Without -o, age-keygen
// writes the "# public key:" header and the secret to stdout and only the
// human echo to stderr.
func (r *RealKeyGenerator) GenerateAgeKey() (string, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("age-keygen")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", "", toolError("age-keygen", err, stderr.String())
	}

	var pubKey, privKey string
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(line, "# public key: ") {
			pubKey = strings.TrimPrefix(line, "# public key: ")
		} else if strings.HasPrefix(line, "AGE-SECRET-KEY-") {
			privKey = strings.TrimSpace(line)
		}
	}

	if pubKey == "" || privKey == "" {
		return "", "", fmt.Errorf("failed to parse age key output")
	}

	return pubKey, privKey, nil
}

// GenerateRSAKey generates a 2048-bit RSA private key with openssl,
// capturing the PEM from stdout for the same reason as GenerateAgeKey —
// openssl's stderr is progress dots, never key material.
func (r *RealKeyGenerator) GenerateRSAKey() (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("openssl", "genrsa", "2048")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", toolError("openssl genrsa", err, stderr.String())
	}
	return stdout.String(), nil
}

// toolError reports a failed tool run, appending the captured stderr only
// when it said something: an empty stream used to leave a dangling colon
// on every message built from it.
func toolError(what string, err error, stderr string) error {
	if msg := strings.TrimSpace(stderr); msg != "" {
		return fmt.Errorf("%s failed: %w: %s", what, err, msg)
	}
	return fmt.Errorf("%s failed: %w", what, err)
}

// RealSecretGenerator implements SecretGenerator using crypto/rand
type RealSecretGenerator struct{}

// NewSecretGenerator creates a new RealSecretGenerator
func NewSecretGenerator() SecretGenerator {
	return &RealSecretGenerator{}
}

// GenerateSecret generates a random hex-encoded secret of the specified length
func (r *RealSecretGenerator) GenerateSecret(length int) string {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return hex.EncodeToString(bytes)
}

// IndentString indents each line of a string with the specified prefix
func IndentString(s, indent string) string {
	lines := strings.Split(s, "\n")
	var result []string
	for _, line := range lines {
		if line != "" {
			result = append(result, indent+line)
		}
	}
	return strings.Join(result, "\n")
}

type sopsConfig struct {
	CreationRules []struct {
		PathRegex string `yaml:"path_regex"`
		Age       string `yaml:"age"`
	} `yaml:"creation_rules"`
}

type fileReaderWriter interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm os.FileMode) error
}

// AgeRecipientForEnv returns the age public key configured as the SOPS
// recipient for an environment's encrypted secrets file, by reading the
// creation rule whose path_regex matches secrets.<env>.enc.(yaml|json).
func AgeRecipientForEnv(fs fileReaderWriter, sopsFilePath, envName string) (string, error) {
	data, err := fs.ReadFile(sopsFilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read .sops.yaml: %w", err)
	}

	var cfg sopsConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("failed to parse .sops.yaml: %w", err)
	}

	encPattern := fmt.Sprintf(`secrets\.%s\.enc\.(yaml|json)$`, envName)
	for _, rule := range cfg.CreationRules {
		if rule.PathRegex == encPattern && rule.Age != "" {
			return rule.Age, nil
		}
	}

	return "", fmt.Errorf("no SOPS age recipient configured for environment %q in .sops.yaml", envName)
}

// AgeVaultRecipients returns the age recipients a SOPS-encrypted file is
// sealed to, read from its plaintext sops metadata block. Nothing is
// decrypted and no value is touched — the metadata is structural, not
// secret. A file that is not a parseable SOPS document yields an error so
// callers can distinguish "no metadata" from "not a vault"; a vault sealed
// to non-age backends yields an empty list.
func AgeVaultRecipients(fs fileReaderWriter, encPath string) ([]string, error) {
	data, err := fs.ReadFile(encPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read encrypted secrets file %s: %w", encPath, err)
	}

	var meta struct {
		Sops struct {
			Age []struct {
				Recipient string `yaml:"recipient"`
			} `yaml:"age"`
		} `yaml:"sops"`
	}
	if err := yaml.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("not a parseable SOPS document: %s: %w", encPath, err)
	}

	var recipients []string
	for _, r := range meta.Sops.Age {
		if r.Recipient != "" {
			recipients = append(recipients, r.Recipient)
		}
	}
	return recipients, nil
}

// HasAgeRecipient reports whether pubKey is among a vault's sealed
// recipients. A vault is readable by the identity behind pubKey only when
// this holds.
func HasAgeRecipient(recipients []string, pubKey string) bool {
	for _, r := range recipients {
		if r == pubKey {
			return true
		}
	}
	return false
}

// ReadAgePublicKey reads the public key from an existing age identity file.
// Age key files contain the public key in a comment line like:
// # public key: age1...
// # Public key: age1...
func ReadAgePublicKey(fs fileReaderWriter, keyFile string) (string, error) {
	data, err := fs.ReadFile(keyFile)
	if err != nil {
		return "", fmt.Errorf("failed to read age key file: %w", err)
	}

	content := string(data)
	for _, line := range strings.Split(content, "\n") {
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "# public key: ") {
			return strings.TrimSpace(line[len("# public key: "):]), nil
		}
	}

	return "", fmt.Errorf("no public key found in age key file %s", keyFile)
}

// UpdateSopsConfig adds SOPS creation rules for a new environment. If the
// .sops.yaml file doesn't exist, it creates one with the new rules.
func UpdateSopsConfig(fs fileReaderWriter, sopsFilePath, envName, pubKey string) error {
	var cfg sopsConfig

	data, err := fs.ReadFile(sopsFilePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("failed to read .sops.yaml: %w", err)
		}
		// File doesn't exist yet; start with empty config
		cfg.CreationRules = []struct {
			PathRegex string `yaml:"path_regex"`
			Age       string `yaml:"age"`
		}{}
	} else {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("failed to parse .sops.yaml: %w", err)
		}
	}

	encPattern := fmt.Sprintf(`secrets\.%s\.enc\.(yaml|json)$`, envName)
	plainPattern := fmt.Sprintf(`secrets/%s/secrets\.yaml$`, envName)

	hasEnc := false
	hasPlain := false
	for _, rule := range cfg.CreationRules {
		if rule.PathRegex == encPattern {
			hasEnc = true
		}
		if rule.PathRegex == plainPattern {
			hasPlain = true
		}
	}

	if !hasEnc {
		cfg.CreationRules = append(cfg.CreationRules, struct {
			PathRegex string `yaml:"path_regex"`
			Age       string `yaml:"age"`
		}{PathRegex: encPattern, Age: pubKey})
	}

	if !hasPlain {
		cfg.CreationRules = append(cfg.CreationRules, struct {
			PathRegex string `yaml:"path_regex"`
			Age       string `yaml:"age"`
		}{PathRegex: plainPattern, Age: pubKey})
	}

	out, err := yaml.Marshal(&cfg)
	if err != nil {
		return fmt.Errorf("failed to marshal .sops.yaml: %w", err)
	}

	if err := fs.WriteFile(sopsFilePath, out, 0644); err != nil {
		return fmt.Errorf("failed to write .sops.yaml: %w", err)
	}

	return nil
}
