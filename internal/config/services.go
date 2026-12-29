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

// servicePolicy is one selectable app's semantic contract.
type servicePolicy struct {
	// owned lists the hostname keys the service claims.
	owned []string
	// defaultOn is the effective state when the manifest declares nothing.
	defaultOn bool
}

// selectableServices is the source of truth for service selection.
// In the manifest, an absent key means "no customisation" and resolves
// through defaultOn
var selectableServices = map[string]servicePolicy{
	ServiceCalendar:   {owned: []string{"calendar", "contacts"}, defaultOn: true},
	ServicePhotos:     {owned: []string{"photos"}, defaultOn: true},
	ServiceDrive:      {owned: []string{"drive"}, defaultOn: true},
	ServiceWiki:       {owned: []string{"wiki"}, defaultOn: true},
	ServiceAccounting: {owned: []string{"accounting"}, defaultOn: true},
	ServiceShopping:   {owned: []string{"shopping"}, defaultOn: true},
	ServicePasswords:  {owned: []string{"passwords"}, defaultOn: true},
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

// ServiceSubdomains lists the hostname keys a service owns, nil for services
// the manifest cannot select.
func ServiceSubdomains(id string) []string {
	return slices.Clone(selectableServices[id].owned)
}

// serviceOwningSubdomain returns the service owning a subdomain key, or "".
func serviceOwningSubdomain(key string) string {
	for id, pol := range selectableServices {
		if slices.Contains(pol.owned, key) {
			return id
		}
	}
	return ""
}

// ServiceDeclared reports whether the selection map says anything about id —
// the "is it custom" question. A false answer never means off; it means the
// file predates the service or deleted its key.
func ServiceDeclared(services map[string]bool, id string) bool {
	_, ok := services[id]
	return ok
}

// ServiceDefaultOn is the shipped state of an undeclared service. Ids that
// are not selectable (mandatory, infra, unknown) read as always on.
func ServiceDefaultOn(id string) bool {
	pol, ok := selectableServices[id]
	return !ok || pol.defaultOn
}

// ServiceEnabled is the effective state: the declared value when the map
// carries one, the shipped default otherwise. This is the only place the
// sparse-manifest rule resolves.
func ServiceEnabled(services map[string]bool, id string) bool {
	if on, ok := services[id]; ok {
		return on
	}
	return ServiceDefaultOn(id)
}

// Enabled reports whether a service is enabled in shared.services.
func (s Shared) Enabled(service string) bool {
	return ServiceEnabled(s.Services, service)
}

// Enabled reports whether a service is enabled in this deployment. A nil
// deployment means "no config loaded": the full stack, so call sites read
// cfg.Enabled(x) instead of repeating the nil check.
func (d *Deployment) Enabled(service string) bool {
	if d == nil {
		return true
	}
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
