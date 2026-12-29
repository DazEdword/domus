package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Selectable service ids.
const (
	ServiceCalendar   = "calendar"
	ServicePhotos     = "photos"
	ServiceDrive      = "drive"
	ServiceWiki       = "wiki"
	ServiceAccounting = "accounting"
	ServiceShopping   = "shopping"
	ServicePasswords  = "passwords"
)

// selectableServices maps each service to the subdomain keys it owns.
var selectableServices = map[string][]string{
	ServiceCalendar:   {"calendar", "contacts"},
	ServicePhotos:     {"photos"},
	ServiceDrive:      {"drive"},
	ServiceWiki:       {"wiki"},
	ServiceAccounting: {"accounting"},
	ServiceShopping:   {"shopping"},
	ServicePasswords:  {"passwords"},
}

// mandatoryServices always run and cannot be declared in shared.services.
var mandatoryServices = []string{"caddy", "authelia", "lldap"}

// SelectableServices lists valid shared.services ids, sorted.
func SelectableServices() []string {
	return slices.Sorted(maps.Keys(selectableServices))
}

// MandatoryServices lists services that can never be disabled.
func MandatoryServices() []string {
	return slices.Clone(mandatoryServices)
}

// IsSelectableService reports whether id may appear in shared.services.
func IsSelectableService(id string) bool {
	_, ok := selectableServices[id]
	return ok
}

// serviceOwningSubdomain returns the service owning a subdomain key, or "".
func serviceOwningSubdomain(key string) string {
	for id, owned := range selectableServices {
		if slices.Contains(owned, key) {
			return id
		}
	}
	return ""
}

// ServiceEnabled treats an absent key as enabled.
// TODO this is wrong, and the logic is repeated so many times
// we need to differentiate between "srevice is not enabled" and "should default to enabled if missing"
func ServiceEnabled(services map[string]bool, service string) bool {
	on, ok := services[service]
	return !ok || on
}

// Enabled reports whether a service is enabled in shared.services.
func (s Shared) Enabled(service string) bool {
	return ServiceEnabled(s.Services, service)
}

// Enabled reports whether a service is enabled in this deployment.
func (d Deployment) Enabled(service string) bool {
	return ServiceEnabled(d.services, service)
}

// subdomainEnabled gates hostname keys owned by disabled services.
func (d *Deployment) subdomainEnabled(key string) bool {
	id := serviceOwningSubdomain(key)
	return id == "" || d.Enabled(id)
}

// validateServiceSelection rejects unknown and mandatory service ids.
func validateServiceSelection(services map[string]bool) error {
	for _, id := range slices.Sorted(maps.Keys(services)) {
		if IsSelectableService(id) {
			continue
		}
		if slices.Contains(mandatoryServices, id) {
			return fmt.Errorf("services.%s: %s is mandatory — caddy, authelia and lldap always run and must not be declared here", id, id)
		}
		return fmt.Errorf("services.%s: unknown service (selectable: %s)", id, strings.Join(SelectableServices(), ", "))
	}
	return nil
}
