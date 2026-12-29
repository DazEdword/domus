package project

import (
	"slices"

	"github.com/dazedword/domus/internal/config"
)

// Catalog describes every deployable unit for the init services page.

// EntryKind classifies a catalog row.
type EntryKind uint8

const (
	// EntryApp is a toggleable optional application.
	EntryApp EntryKind = iota
	// EntryRequired always runs and is not persisted.
	EntryRequired
	// EntryInfra is a shared store implied by active entries.
	EntryInfra
)

// Entry is one catalog row.
type Entry struct {
	ID          string // shared.services key or compose name
	Name        string // table label
	Description string // one-line summary
	Kind        EntryKind
	Containers  []string // compose services owned
	Needs       []string // required infra entry ids
	Subdomains  []string // owned hostname keys
}

// Selectable reports whether the row may be toggled.
func (e Entry) Selectable() bool { return e.Kind == EntryApp }

// Catalog is ordered: required foundation, shared infra, optional apps.
var Catalog = []Entry{
	{ID: "caddy", Name: "Caddy", Kind: EntryRequired,
		Description: "Edge proxy: TLS certificates and routing for every hostname.",
		Containers:  []string{"caddy"}},
	{ID: "authelia", Name: "Authelia", Kind: EntryRequired,
		Description: "Single sign-on portal with TOTP 2FA; fronts every app.",
		Containers:  []string{"authelia"}, Needs: []string{"postgres"}},
	{ID: "lldap", Name: "LLDAP", Kind: EntryRequired,
		Description: "User directory: the logins and groups everything authenticates against.",
		Containers:  []string{"lldap"}, Needs: []string{"postgres"}},
	{ID: "postgres", Name: "PostgreSQL", Kind: EntryInfra,
		Description: "Shared VectorChord database for SSO, directory and apps.",
		Containers:  []string{"postgres"}},
	{ID: "valkey", Name: "Valkey", Kind: EntryInfra,
		Description: "Shared cache and job queue.",
		Containers:  []string{"valkey"}},
	{ID: "seafile-db", Name: "MariaDB", Kind: EntryInfra,
		Description: "Seafile's dedicated database.",
		Containers:  []string{"seafile-db"}},
	{ID: config.ServiceCalendar, Name: "Calendar & Contacts", Kind: EntryApp,
		Description: "Radicale: CalDAV and CardDAV sync for family calendars.",
		Containers:  []string{"radicale"}, Subdomains: []string{"calendar", "contacts"}},
	{ID: config.ServicePhotos, Name: "Photos", Kind: EntryApp,
		Description: "Immich: photo and video library with search.",
		Containers:  []string{"immich-server", "immich-machine-learning"},
		Needs:       []string{"postgres", "valkey"}, Subdomains: []string{"photos"}},
	{ID: config.ServiceDrive, Name: "Drive", Kind: EntryApp,
		Description: "Seafile: file sync, versioning and sharing.",
		Containers:  []string{"seafile"},
		Needs:       []string{"valkey", "seafile-db"}, Subdomains: []string{"drive"}},
	{ID: config.ServiceWiki, Name: "Wiki", Kind: EntryApp,
		Description: "AFFiNE: collaborative documents and whiteboards.",
		Containers:  []string{"affine", "affine-migration"},
		Needs:       []string{"postgres", "valkey"}, Subdomains: []string{"wiki"}},
	{ID: config.ServiceAccounting, Name: "Accounting", Kind: EntryApp,
		Description: "Firefly III: personal finance tracking.",
		Containers:  []string{"firefly-app", "firefly-cron"},
		Needs:       []string{"postgres", "valkey"}, Subdomains: []string{"accounting"}},
	{ID: config.ServiceShopping, Name: "Shopping", Kind: EntryApp,
		Description: "KitchenOwl: shared shopping lists.",
		Containers:  []string{"kitchenowl-back", "kitchenowl-web"},
		Needs:       []string{"postgres"}, Subdomains: []string{"shopping"}},
	{ID: config.ServicePasswords, Name: "Passwords", Kind: EntryApp,
		Description: "Vaultwarden: Bitwarden-compatible vault. SSO login only, and a lost master password cannot be recovered.",
		Containers:  []string{"vaultwarden"},
		Needs:       []string{"postgres"}, Subdomains: []string{"passwords"}},
}

// EntryByID finds a catalog row by id.
func EntryByID(id string) (Entry, bool) {
	i := slices.IndexFunc(Catalog, func(e Entry) bool { return e.ID == id })
	if i < 0 {
		return Entry{}, false
	}
	return Catalog[i], true
}

// EnabledServices canonicalizes selectable ids; absent keys mean enabled.
func EnabledServices(services map[string]bool) map[string]bool {
	out := make(map[string]bool, len(Catalog))
	for _, e := range Catalog {
		if e.Selectable() {
			out[e.ID] = serviceChoice(services, e.ID)
		}
	}
	return out
}

// seedChoices builds canonical app choices from a selection map.
func seedChoices(services map[string]bool) []ServiceChoice {
	enabled := EnabledServices(services)
	out := make([]ServiceChoice, 0, len(enabled))
	for _, e := range Catalog {
		if e.Selectable() {
			out = append(out, ServiceChoice{ID: e.ID, On: enabled[e.ID]})
		}
	}
	return out
}

// completeChoices repairs choices to catalog shape without moving canonical slices.
func completeChoices(choices []ServiceChoice) []ServiceChoice {
	apps := appEntries()
	if choicesAreCanonical(choices, apps) {
		return choices
	}
	enabled := EnabledServices(toSelection(choices))
	out := make([]ServiceChoice, 0, len(apps))
	for _, e := range apps {
		out = append(out, ServiceChoice{ID: e.ID, On: enabled[e.ID]})
	}
	return out
}

func choicesAreCanonical(choices []ServiceChoice, apps []Entry) bool {
	if len(choices) != len(apps) {
		return false
	}
	for i, e := range apps {
		if choices[i].ID != e.ID {
			return false
		}
	}
	return true
}

func appEntries() []Entry {
	var out []Entry
	for _, e := range Catalog {
		if e.Selectable() {
			out = append(out, e)
		}
	}
	return out
}

func toSelection(choices []ServiceChoice) map[string]bool {
	out := make(map[string]bool, len(choices))
	for _, c := range choices {
		out[c.ID] = c.On
	}
	return out
}

func serviceChoice(services map[string]bool, id string) bool {
	return config.ServiceEnabled(services, id)
}

// ActiveServices returns required, enabled, and implied infra entry ids.
func ActiveServices(services map[string]bool) []string {
	enabled := EnabledServices(services)
	active := make(map[string]bool, len(Catalog))
	for _, e := range Catalog {
		switch e.Kind {
		case EntryRequired:
			active[e.ID] = true
		case EntryApp:
			active[e.ID] = enabled[e.ID]
		case EntryInfra:
			active[e.ID] = false
		}
	}
	for _, e := range Catalog {
		if !active[e.ID] {
			continue
		}
		for _, need := range e.Needs {
			active[need] = true
		}
	}
	out := make([]string, 0, len(active))
	for _, e := range Catalog {
		if active[e.ID] {
			out = append(out, e.ID)
		}
	}
	return out
}
