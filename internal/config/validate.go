package config

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/dazedword/domus/internal/validate"
)

// Load-boundary schema: every string project.yaml can reach is checked by rule.

type check func(string) error

// schema holds one struct's value and key rules; map/slice elements use *.
type schema struct {
	values map[string]check
	keys   map[string]check
	inert  map[string]string
}

// found is one string leaf or map key.
type found struct {
	path    string // wildcarded lookup path
	display string // concrete error path
	value   string
}

// checkValues reports the first violation in deterministic order.
func (s schema) checkValues(root any) error {
	leaves, keys, err := collect(reflect.ValueOf(root), "", "")
	if err != nil {
		return err
	}

	apply := func(items []found, table map[string]check) error {
		for _, it := range items {
			c, ok := table[it.path]
			if !ok || it.value == "" {
				continue
			}
			if err := c(it.value); err != nil {
				return fmt.Errorf("%s: %w", it.display, err)
			}
		}
		return nil
	}

	if err := apply(leaves, s.values); err != nil {
		return err
	}
	return apply(keys, s.keys)
}

// collect returns every string leaf and map key under root.
func collect(v reflect.Value, path, display string) ([]found, []found, error) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return nil, nil, nil
		}
		return collect(v.Elem(), path, display)

	case reflect.Struct:
		var leaves, keys []found
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if f.PkgPath != "" {
				continue
			}
			name := yamlName(f)
			if name == "" || name == "-" {
				continue
			}
			l, k, err := collect(v.Field(i), join(path, name), join(display, name))
			if err != nil {
				return nil, nil, err
			}
			leaves, keys = append(leaves, l...), append(keys, k...)
		}
		return leaves, keys, nil

	case reflect.Map:
		var leaves, keys []found
		names := make([]string, 0, v.Len())
		for _, kv := range v.MapKeys() {
			if kv.Kind() != reflect.String {
				return nil, nil, fmt.Errorf("%s: map keys must be strings to be checked", path)
			}
			names = append(names, kv.String())
		}
		slices.Sort(names)
		for _, name := range names {
			keys = append(keys, found{path: path, display: path, value: name})
			ev := reflect.ValueOf(name).Convert(v.Type().Key())
			l, k, err := collect(v.MapIndex(ev), join(path, star), join(path, name))
			if err != nil {
				return nil, nil, err
			}
			leaves, keys = append(leaves, l...), append(keys, k...)
		}
		return leaves, keys, nil

	case reflect.Slice, reflect.Array:
		var leaves, keys []found
		for i := range v.Len() {
			l, k, err := collect(v.Index(i), join(path, star), display)
			if err != nil {
				return nil, nil, err
			}
			leaves, keys = append(leaves, l...), append(keys, k...)
		}
		return leaves, keys, nil

	case reflect.String:
		return []found{{path: path, display: display, value: v.String()}}, nil, nil

	default:
		return nil, nil, nil
	}
}

const star = "*"

// yamlName returns the field's YAML key.
func yamlName(f reflect.StructField) string {
	tag := f.Tag.Get("yaml")
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		return strings.ToLower(f.Name)
	}
	return name
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

var sharedSchema = schema{
	values: map[string]check{
		"branding.project_slug": validate.Slug,
		"branding.project_name": validate.Label,

		"images.caddy":           validate.Image,
		"images.caddy_desec":     validate.Image,
		"images.authelia":        validate.Image,
		"images.radicale":        validate.Image,
		"images.immich":          validate.Image,
		"images.immich_ml":       validate.Image,
		"images.postgres":        validate.Image,
		"images.valkey":          validate.Image,
		"images.seafile":         validate.Image,
		"images.seafile_db":      validate.Image,
		"images.affine":          validate.Image,
		"images.affine_revision": validate.Tag,
		"images.lldap":           validate.Image,
		"images.firefly":         validate.Image,
		"images.kitchenowl_web":  validate.Image,
		"images.kitchenowl_back": validate.Image,
		"images.vaultwarden":     validate.Image,
		"images.restic":          validate.Image,
		"images.alpine":          validate.Image,
		"images.mailpit":         validate.Image,

		"postgres.user":         validate.Token,
		"postgres.db_name":      validate.Token,
		"authelia.internal_url": validate.Upstream,
		"authelia.theme":        validate.Token,
		"redis.cache_provider":  validate.Token,
		"redis.host":            validate.Host,
		"seafile.protocol":      validate.Token,
		"seafile.service_url":   validate.Upstream,
		"seafile.ccnet_db":      validate.Token,
		"seafile.seafile_db":    validate.Token,
		"seafile.seahub_db":     validate.Token,
		"subdomains.*":          validate.Host,
		"timezone":              validate.Timezone,
		"app_timezone":          validate.Timezone,
	},
	keys: map[string]check{
		"subdomains": validate.Token,
		"services":   validate.Token,
	},
	inert: map[string]string{},
}

// deploymentSchema shapes one environment relative to environments.<name>.
var deploymentSchema = schema{
	values: map[string]check{
		"name":              validate.Token,
		"display_name":      validate.Label,
		"environment_label": validate.Token,
		"tls":               validate.Token,
		"log_level":         validate.Token,
		"realm":             validate.Label,
		"domain":            validate.Domain,
		"acme_email":        validate.EmailShape,
		"admin_email":       validate.EmailShape,

		"remote_host": validate.Host,
		"remote_user": validate.SSHUser,
		"remote_port": validate.Port,
		"remote_dir":  validate.RemoteDir,

		// A newline in a crontab line is a second job.
		"backup.daily_schedule":  validate.CronLine,
		"backup.weekly_schedule": validate.CronLine,

		"provision.host_alias":  validate.Token,
		"provision.group_alias": validate.Token,

		"smtp.host":               validate.Host,
		"smtp.user":               validate.PlainText,
		"smtp.from":               validate.PlainText,
		"firefly.app_env":         validate.Token,
		"firefly.mail_from":       validate.PlainText,
		"firefly.mail_encryption": validate.Token,

		"restic.repository": validate.ResticRepo,

		"authelia.app_policy":              validate.Token,
		"authelia.totp_algorithm":          validate.Token,
		"authelia.metrics_address":         validate.PlainText,
		"authelia.family_subject_groups.*": validate.Token,
		"authelia.notifier.smtp_address":   validate.Upstream,
		"authelia.notifier.sender":         validate.EmailShape,
		"authelia.notifier.identifier":     validate.PlainText,
		"authelia.notifier.username":       validate.PlainText,
		"authelia.notifier.password":       validate.EnvRefOrPlainText,

		"affine.smtp_name":     validate.PlainText,
		"affine.smtp_host":     validate.Host,
		"affine.smtp_username": validate.PlainText,
		"affine.smtp_password": validate.EnvRefOrPlainText,
		"affine.smtp_sender":   validate.PlainText,

		"compose.postgres_user":       validate.Token,
		"compose.lldap_url":           validate.Upstream,
		"compose.local_backup_mount":  validate.Path,
		"compose.shared_buffers":      validate.Token,
		"compose.valkey_memory":       validate.Token,
		"compose.immich_node_options": validate.PlainText,
		"compose.seafile_smtp_host":   validate.Host,
		"compose.seafile_smtp_user":   validate.PlainText,
		"compose.resources.*.memory":  validate.Token,
		"compose.resources.*.cpus":    validate.Token,

		"external_services.*.subdomain":   validate.Host,
		"external_services.*.upstream":    validate.Upstream,
		"external_services.*.description": validate.PlainText,

		"access_urls.*":    validate.Upstream,
		"lldap.groups.*":   validate.Token,
		"lldap.users.*.id": validate.Token,
	},
	keys: map[string]check{
		"external_services": validate.Token,
		"compose.resources": validate.Token,
	},
	inert: map[string]string{
		"access_note": "printed only, never rendered to a file",
		"access_urls": "display label; the URL beneath it is shaped",
		"authelia.notifier.startup_check_address": "no template reads it",
		"lldap.users.*.email":                     "validateLLDAP shapes it with the group rules",
		"lldap.users.*.display_name":              "validateLLDAP shapes it with the group rules",
		"lldap.users.*.password":                  "validateLLDAP shapes it with the group rules",
		"lldap.users.*.avatar":                    "validateLLDAP shapes it with the group rules",
		"lldap.users.*.groups.*":                  "validateLLDAP checks these against declared groups",
	},
}

func validateShared(s *Shared) error {
	if err := sharedSchema.checkValues(s); err != nil {
		return err
	}
	return validateServiceSelection(s.Services)
}

// validateDeployment checks deployment shape and dev's local-only contract.
func validateDeployment(name string, d *Deployment) error {
	if err := validate.Token(name); err != nil {
		return err
	}

	if strings.EqualFold(name, "dev") {
		if d.RemoteHost != "" || d.RemoteUser != "" || d.RemotePort != "" || d.RemoteDir != "" {
			return errors.New("dev is a local-only environment (its credentials are public by design); point prod/homelab at your server instead")
		}
	}

	return deploymentSchema.checkValues(d)
}
