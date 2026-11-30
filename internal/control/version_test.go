package control

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCompareVersions(t *testing.T) {
	assert.Equal(t, -1, compareVersions("3.11.0", "3.13.3"))
	assert.Equal(t, 0, compareVersions("3.2", "3.2.0"))
	assert.Equal(t, 1, compareVersions("2026.11.14", "2025.1.0"))
	assert.Equal(t, -1, compareVersions("2025.10.9", "2025.11.0"))
	assert.True(t, atLeast("2.45.2", "2.30.0"))
	assert.False(t, atLeast("2.20.1", "2.30.0"))
	assert.True(t, atLeast("3.13.3", "3.13.3"))
}

func TestExtractVersion(t *testing.T) {
	assert.Equal(t, "2.45.2", extractVersion("git version 2.45.2"))
	assert.Equal(t, "3.2.7", extractVersion("rsync  version 3.2.7  protocol version 32"))
	assert.Equal(t, "2026.11.14", extractVersion("2026.11.14 linux-x64 (2026-11-24)"))
	assert.Equal(t, "2.19.3", extractVersion("ansible [core 2.19.3]"))
	assert.Equal(t, "1.3.2", extractVersion("v1.3.2"))
	assert.Equal(t, "", extractVersion("no digits here"))
}
