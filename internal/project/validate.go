package project

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The validators in this file are shared between the wizard prompts and
// Spec.Validate: a prompt can never accept what a write would reject.
// Their error strings are the user-facing rulebook; no need to restate
// them below.

// domainLabelPattern is one RFC-1123 hostname label.
var domainLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidateDomain wants a fully-qualified lowercase hostname — a
// top-level domain or a subdomain, since every service hostname hangs
// one label beneath it.
func ValidateDomain(domain string) error {
	switch {
	case domain == "":
		return errors.New("a domain is required")
	case strings.ToLower(domain) != domain:
		return errors.New("lowercase (domains are case-insensitive)")
	case strings.ContainsAny(domain, " \t"):
		return errors.New("no spaces")
	case strings.ContainsAny(domain, "/:"):
		return errors.New("a bare hostname — no scheme, port, or path")
	case strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, "."):
		return errors.New("no leading or trailing dot")
	case len(domain) > 253:
		return errors.New("at most 253 characters")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return errors.New("a top-level domain (example.com) or a subdomain (cloud.example.com)")
	}
	if err := validateHostLabels(domain); err != nil {
		return err
	}
	if allDigits(labels[len(labels)-1]) {
		return errors.New("the last label must not be numeric — this is a hostname, not an IP")
	}
	return nil
}

// ValidateHost is the relay's looser twin: single-label LAN names and IP
// literals are fine; scheme, port, brackets and @ are not.
func ValidateHost(host string) error {
	switch {
	case host == "":
		return errors.New("a host is required")
	case strings.ToLower(host) != host:
		return errors.New("lowercase (hostnames are case-insensitive)")
	case strings.ContainsAny(host, " \t"):
		return errors.New("no spaces")
	case len(host) > 253:
		return errors.New("at most 253 characters")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	switch {
	case strings.ContainsAny(host, "/:@[]"):
		return errors.New("a bare hostname (smtp.gmail.com) or IP — no scheme, port, or brackets")
	case strings.HasPrefix(host, ".") || strings.HasSuffix(host, "."):
		return errors.New("no leading or trailing dot")
	}
	return validateHostLabels(host)
}

func validateHostLabels(host string) error {
	for _, label := range strings.Split(host, ".") {
		if !domainLabelPattern.MatchString(label) {
			return fmt.Errorf("label %q: letters, digits and interior hyphens only, 1-63 characters", label)
		}
	}
	return nil
}

// ValidatePort is the wizard guard for the raw port string: a plain
// decimal in the legal range, nothing else (the scheme, the host, and
// the brackets all belong to other prompts).
func ValidatePort(raw string) error {
	p, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("a port number (587 or 465 at most relays)")
	}
	if p < 1 || p > 65535 {
		return errors.New("a port between 1 and 65535")
	}
	return nil
}

// ValidateTimezone wants a loadable IANA zone name. "Local" is a
// machine's setting, not a zone project.yaml ships to servers.
func ValidateTimezone(zone string) error {
	switch {
	case zone == "":
		return errors.New("a timezone is required")
	case strings.ContainsAny(zone, " \t"):
		return errors.New("no spaces")
	case strings.HasPrefix(zone, "/") || strings.Contains(zone, ".."):
		return errors.New("a zone name (Europe/Madrid), not a path")
	case zone == "Local":
		return errors.New(`"Local" is a machine setting, not an IANA zone name`)
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return fmt.Errorf("unknown IANA timezone %q (e.g. Europe/Madrid, Etc/UTC — see /usr/share/zoneinfo)", zone)
	}
	return nil
}

// emailPattern is pragmatic shape, not RFC 5322 — deliverability is
// proven by the mail that arrives.
var emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)

func ValidateEmail(email string) error {
	switch {
	case email == "":
		return errors.New("an email address is required")
	case len(email) > 254:
		return errors.New("at most 254 characters")
	case !emailPattern.MatchString(email):
		return errors.New("must be name@example.com — no spaces, quotes, or missing @")
	}
	return nil
}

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

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
