package project

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/dazedword/domus/internal/validate"
)

// The validators live in internal/validate (a leaf package, so
// internal/config can reach them at the load boundary too). These are the
// wizard/generator-facing aliases; error strings are the user-facing
// rulebook, so no need to restate them below.

// ValidateDomain wants a fully-qualified lowercase hostname.
func ValidateDomain(domain string) error { return validate.Domain(domain) }

// ValidateHost is the relay's looser twin: single-label LAN names and IP
// literals are fine; scheme, port, brackets and @ are not.
func ValidateHost(host string) error { return validate.Host(host) }

// ValidatePort is the wizard guard for the raw port string: a plain
// decimal in the legal range, nothing else.
func ValidatePort(raw string) error { return validate.Port(raw) }

// ValidateTimezone wants a loadable IANA zone name.
func ValidateTimezone(zone string) error { return validate.Timezone(zone) }

// ValidateEmail is pragmatic shape, not RFC 5322.
func ValidateEmail(email string) error { return validate.Email(email) }

func zoneIsReadable(name string) bool {
	if name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// DetectTimezone reads the machine's zone where it is actually stored:
// the runtime's name ($TZ verbatim, else "Local") first, then the
// /etc/localtime symlink into the zoneinfo tree. Zone() is deliberately
// not asked — it answers with the current ABBREVIATION ("CET"), whose
// legacy tzdata links carry stale DST rules. No trustworthy name: no
// guess.
func DetectTimezone() (string, bool) {
	if name := time.Local.String(); zoneIsReadable(name) {
		return name, true
	}
	return zoneNameFromLocaltime("/etc/localtime", "/usr/share/zoneinfo")
}

func zoneNameFromLocaltime(localtime, zoneinfo string) (string, bool) {
	target, err := filepath.EvalSymlinks(localtime)
	if err != nil {
		return "", false
	}
	name, err := filepath.Rel(zoneinfo, filepath.Clean(target))
	if err != nil {
		return "", false
	}
	name = filepath.ToSlash(name)
	if strings.HasPrefix(name, "..") {
		return "", false
	}
	return name, zoneIsReadable(name)
}
