// Package validate holds the shape rules shared by the wizard prompts,
// the generator, and the config-load boundary. A leaf package by design:
// internal/project imports internal/config, so load-time checks cannot
// live in project's own validators — one home, every caller.
package validate

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/distribution/reference"
)

// domainLabelPattern is one RFC-1123 hostname label.
var domainLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Domain wants a fully-qualified lowercase hostname.
func Domain(domain string) error {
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
	if err := hostLabels(domain); err != nil {
		return err
	}
	if allDigits(labels[len(labels)-1]) {
		return errors.New("the last label must not be numeric — this is a hostname, not an IP")
	}
	return nil
}

// Host is Domain's looser twin: single-label LAN names and IP literals pass.
func Host(host string) error {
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
	return hostLabels(host)
}

func hostLabels(host string) error {
	for _, label := range strings.Split(host, ".") {
		if !domainLabelPattern.MatchString(label) {
			return fmt.Errorf("label %q: letters, digits and interior hyphens only, 1-63 characters", label)
		}
	}
	return nil
}

// Port wants a plain decimal in the legal range.
func Port(raw string) error {
	p, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("a port number (587 or 465 at most relays)")
	}
	if p < 1 || p > 65535 {
		return errors.New("a port between 1 and 65535")
	}
	return nil
}

// Timezone wants a loadable IANA zone name; "Local" is a machine setting,
// not a zone.
func Timezone(zone string) error {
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

var emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)

// Email is the wizard's strict shape: dotted domain required.
func Email(email string) error {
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

// EmailShape is Email without the dotted-TLD requirement: dev@local is a
// legitimate ACME placeholder. Shape only — never breakout characters.
func EmailShape(email string) error {
	if len(email) > 254 || !emailShapePattern.MatchString(email) {
		return errors.New("must look like name@example.com — no spaces, quotes, or control characters")
	}
	return nil
}

var emailShapePattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

// ResticRepo wants b2:/s3:/sftp:/rest:/local: plus the target; it becomes
// RESTIC_REPOSITORY, so no dash-leading or whitespace shapes.
func ResticRepo(repo string) error {
	if !resticRepoPattern.MatchString(repo) {
		return errors.New("want b2:/s3:/sftp:/rest:/local: plus the target, e.g. b2:mybucket/domus (or none)")
	}
	return nil
}

var resticRepoPattern = regexp.MustCompile(`^(b2|s3|sftp|rest|local):[!#~A-Za-z0-9._/:@?&=+-]{1,255}$`)

// Slug is the compose project name, the /opt/<slug> directory, and the
// volume prefix: compose-go's NormalizeProjectName shape, capped so
// derived container names stay DNS-label sized.
func Slug(slug string) error {
	if !projectSlugPattern.MatchString(slug) {
		return fmt.Errorf("must start with a lowercase letter or digit, use only lowercase letters, digits, hyphens, and underscores, and be at most 63 characters (it becomes the docker compose project name and the /opt/<slug> folder)")
	}
	return nil
}

var projectSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// Token guards names used as path components (environment keys and
// names): no slashes, so a name can never become a traversal.
func Token(value string) error {
	if !tokenPattern.MatchString(value) {
		return fmt.Errorf("name %q: start with a letter or digit, use letters, digits, dots, underscores, hyphens only, at most 63 characters", value)
	}
	return nil
}

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// SSHUser is never dash-leading: as part of the ssh argv token
// user@host, a leading dash reads as an option (ProxyCommand = local exec).
func SSHUser(user string) error {
	if !sshUserPattern.MatchString(user) {
		return errors.New("a plain username (letters, digits, dots, dashes, underscores; never leading -)")
	}
	return nil
}

var sshUserPattern = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]{0,63}$`)

func Path(path string) error {
	if len(path) > 255 {
		return errors.New("at most 255 characters")
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." {
			return errors.New("no .. segments")
		}
	}
	if !pathPattern.MatchString(path) {
		return errors.New("letters, digits, and . / _ - only")
	}
	return nil
}

var pathPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// RemoteDir is Path plus the absolute form rsync's <host>:<path> needs.
func RemoteDir(path string) error {
	if !strings.HasPrefix(path, "/") {
		return errors.New("an absolute path (/opt/project)")
	}
	return Path(path)
}

func Image(ref string) error {
	if _, err := reference.ParseNormalizedNamed(ref); err != nil {
		return fmt.Errorf("a container image reference (nginx:1.27, ghcr.io/org/img:v1.2, registry.local:5000/img:tag or img@sha256:<digest>): %w", err)
	}
	return nil
}

func Tag(tag string) error {
	base, err := reference.ParseNormalizedNamed("domus/placeholder")
	if err != nil {
		return fmt.Errorf("image tag check unavailable: %w", err)
	}
	if _, err := reference.WithTag(base, tag); err != nil {
		return fmt.Errorf("an image tag (letters, digits, dots, dashes, underscores; at most 128 characters): %w", err)
	}
	return nil
}

// CronLine wants exactly five plain cron fields: it renders raw into the
// crontab supercronic executes.
func CronLine(line string) error {
	fields := strings.Fields(line)
	if len(fields) != 5 {
		return errors.New("exactly five fields (minute hour day month weekday)")
	}
	for _, f := range fields {
		if !cronFieldPattern.MatchString(f) {
			return fmt.Errorf("bad cron field %q: digits, names, ranges, steps and * only", f)
		}
	}
	return nil
}

var cronFieldPattern = regexp.MustCompile(`^(\*|[0-9A-Za-z]+)([,-/](\*|[0-9A-Za-z]+))*$`)

// Upstream is a Caddyfile reverse_proxy target: host[:port] or
// scheme://host[:port][/path].
func Upstream(addr string) error {
	if !upstreamPattern.MatchString(addr) {
		return errors.New("host[:port] or scheme://host[:port][/path] — no spaces, quotes, or newlines")
	}
	return nil
}

var upstreamPattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://)?[A-Za-z0-9._-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~%/-]*)?$`)

func Label(label string) error {
	if label == "" {
		return errors.New("a short display name is required")
	}
	if utf8.RuneCountInString(label) > 64 {
		return errors.New("at most 64 characters")
	}
	for _, r := range label {
		if r == '"' || r == '\\' || unicode.IsControl(r) {
			return errors.New("no quotes, backslashes, or control characters (it renders inside a quoted value)")
		}
	}
	return nil
}

// PlainText rejects the quote and control characters that break out of a
// quoted scalar (YAML, JSON, Caddy); everything else stays free-form.
func PlainText(v string) error {
	if strings.ContainsAny(v, "\"'\\\n\r\t") {
		return errors.New("no quotes, backslashes, or control characters (it renders inside a quoted config value)")
	}
	if len(v) > 255 {
		return errors.New("at most 255 characters")
	}
	return nil
}

// EnvRefOrPlainText accepts the canonical {{ env "VAR" }} credential ref
// (quotes by design — matched before the ban) or a PlainText literal.
func EnvRefOrPlainText(v string) error {
	if envRefPattern.MatchString(v) {
		return nil
	}
	if err := PlainText(v); err != nil {
		return fmt.Errorf("%w (or use the {{ env \"VAR\" }} ref)", err)
	}
	return nil
}

var envRefPattern = regexp.MustCompile(`^\{\{[ ]*env[ ]+"[A-Z][A-Z0-9_]*"[ ]*\}\}$`)

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
