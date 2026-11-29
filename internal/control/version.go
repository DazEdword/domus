package control

import (
	"regexp"
	"strconv"
	"strings"
)

// versionPattern grabs the first dotted numeric run in a probe line — the
// shape every tool we floor-check prints ("git version 2.45.2", "rsync
// version 3.2.7 protocol 32", "2026.11.14 linux-x64", "ansible [core
// 2.19.3]"). Two-segment versions are read with an implicit .0 patch.
var versionPattern = regexp.MustCompile(`\d+(?:\.\d+)+`)

// extractVersion returns the first version-shaped token in s.
func extractVersion(s string) string {
	return versionPattern.FindString(s)
}

// compareVersions orders dotted numeric versions (mise's date-style
// releases included). Missing segments count as zero, so "3.2" equals
// "3.2.0"; anything non-numeric past the digits ("3.1-rc1" → "1" stops at
// the hyphen) is ignored — these floors and pins are plain numeric.
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		av, bv := segAt(as, i), segAt(bs, i)
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func segAt(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	n, err := strconv.Atoi(parts[i])
	if err != nil {
		return 0
	}
	return n
}

// atLeast reports whether found satisfies a minimum (>= floor).
func atLeast(found, min string) bool {
	return compareVersions(found, min) >= 0
}
