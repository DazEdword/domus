package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dazedword/domus/internal/validate"
)

// Load-boundary validation: every value a project.yaml contributes to
// ssh/rsync argv or a rendered template (Caddyfile, crontab, inventories,
// JSON/YAML config) passes these rules before any consumer sees it.
// A cloned project.yaml is untrusted input; empty fields are skipped,
// absent values inject nothing.

// validateShared checks the repo-wide fields templates render.
func validateShared(s *Shared) error {
	if s.Branding.ProjectSlug != "" {
		if err := validate.Slug(s.Branding.ProjectSlug); err != nil {
			return fmt.Errorf("branding.project_slug: %w", err)
		}
	}
	if s.Branding.ProjectName != "" {
		if err := validate.Realm(s.Branding.ProjectName); err != nil {
			return fmt.Errorf("branding.project_name: %w", err)
		}
	}
	for service, label := range s.Subdomains {
		if err := validate.Host(label); err != nil {
			return fmt.Errorf("subdomains.%s: %w", service, err)
		}
	}
	if s.Timezone != "" {
		if err := validate.Timezone(s.Timezone); err != nil {
			return fmt.Errorf("timezone: %w", err)
		}
	}
	if s.AppTimezone != "" {
		if err := validate.Timezone(s.AppTimezone); err != nil {
			return fmt.Errorf("app_timezone: %w", err)
		}
	}
	return nil
}

// validateDeployment checks one environment's endpoint and template-facing
// fields.
func validateDeployment(name string, d *Deployment) error {
	if err := validate.Token(name); err != nil {
		return err
	}
	if d.Name != "" {
		if err := validate.Token(d.Name); err != nil {
			return fmt.Errorf("name: %w", err)
		}
	}

	// dev is local-only by product contract (its credentials are public);
	// "dev" is inlined because internal/env sits above config and its
	// EnvName vocabulary cannot be imported here.
	if strings.EqualFold(name, "dev") {
		if d.RemoteHost != "" || d.RemoteUser != "" || d.RemotePort != "" || d.RemoteDir != "" {
			return errors.New("dev is a local-only environment (its credentials are public by design); point prod/homelab at your server instead")
		}
	}

	if d.RemoteHost != "" {
		if err := validate.Host(d.RemoteHost); err != nil {
			return fmt.Errorf("remote_host: %w", err)
		}
	}
	if d.RemoteUser != "" {
		if err := validate.SSHUser(d.RemoteUser); err != nil {
			return fmt.Errorf("remote_user: %w", err)
		}
	}
	if d.RemotePort != "" {
		if err := validate.Port(d.RemotePort); err != nil {
			return fmt.Errorf("remote_port: %w", err)
		}
	}
	if d.RemoteDir != "" {
		if err := validate.RemoteDir(d.RemoteDir); err != nil {
			return fmt.Errorf("remote_dir: %w", err)
		}
	}

	if d.Domain != "" {
		if err := validate.Domain(d.Domain); err != nil {
			return fmt.Errorf("domain: %w", err)
		}
	}
	if d.ACMEEmail != "" {
		if err := validate.EmailShape(d.ACMEEmail); err != nil {
			return fmt.Errorf("acme_email: %w", err)
		}
	}
	if d.AdminEmail != "" {
		if err := validate.EmailShape(d.AdminEmail); err != nil {
			return fmt.Errorf("admin_email: %w", err)
		}
	}
	if d.Realm != "" {
		if err := validate.Realm(d.Realm); err != nil {
			return fmt.Errorf("realm: %w", err)
		}
	}

	if err := validateCron("backup.daily_schedule", d.Backup.DailySchedule); err != nil {
		return err
	}
	if err := validateCron("backup.weekly_schedule", d.Backup.WeeklySchedule); err != nil {
		return err
	}

	if d.Provision.HostAlias != "" {
		if err := validate.Token(d.Provision.HostAlias); err != nil {
			return fmt.Errorf("provision.host_alias: %w", err)
		}
	}
	if d.Provision.GroupAlias != "" {
		if err := validate.Token(d.Provision.GroupAlias); err != nil {
			return fmt.Errorf("provision.group_alias: %w", err)
		}
	}

	if d.SMTP.Host != "" {
		if err := validate.Host(d.SMTP.Host); err != nil {
			return fmt.Errorf("smtp.host: %w", err)
		}
	}

	for svc, ext := range d.ExternalServices {
		if ext.Subdomain != "" {
			if err := validate.Host(ext.Subdomain); err != nil {
				return fmt.Errorf("external_services.%s.subdomain: %w", svc, err)
			}
		}
		if ext.Upstream != "" {
			if err := validate.Upstream(ext.Upstream); err != nil {
				return fmt.Errorf("external_services.%s.upstream: %w", svc, err)
			}
		}
		if ext.Description != "" {
			if err := validate.PlainText(ext.Description); err != nil {
				return fmt.Errorf("external_services.%s.description: %w", svc, err)
			}
		}
	}

	if d.Restic.Enabled && d.Restic.Repository != "" {
		if err := validate.ResticRepo(d.Restic.Repository); err != nil {
			return fmt.Errorf("restic.repository: %w", err)
		}
	}

	for _, g := range d.Authelia.FamilySubjectGroups {
		if err := validate.Token(g); err != nil {
			return fmt.Errorf("authelia.family_subject_groups: %w", err)
		}
	}
	n := d.Authelia.Notifier
	if n.SMTPAddress != "" {
		if err := validate.Upstream(n.SMTPAddress); err != nil {
			return fmt.Errorf("authelia.notifier.smtp_address: %w", err)
		}
	}
	if n.Sender != "" {
		if err := validate.EmailShape(n.Sender); err != nil {
			return fmt.Errorf("authelia.notifier.sender: %w", err)
		}
	}
	if n.Identifier != "" {
		if err := validate.PlainText(n.Identifier); err != nil {
			return fmt.Errorf("authelia.notifier.identifier: %w", err)
		}
	}
	if n.Username != "" {
		if err := validate.PlainText(n.Username); err != nil {
			return fmt.Errorf("authelia.notifier.username: %w", err)
		}
	}
	if n.Password != "" {
		if err := validate.EnvRefOrPlainText(n.Password); err != nil {
			return fmt.Errorf("authelia.notifier.password: %w", err)
		}
	}

	return nil
}

func validateCron(field, line string) error {
	if line == "" {
		return nil
	}
	if err := validate.CronLine(line); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}
