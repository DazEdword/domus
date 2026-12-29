package project

import (
	"errors"
	"fmt"
	"os"

	"github.com/dazedword/domus/internal/config"
)

// The canonical environment names. The env package aliases these into its
// typed EnvName values: the vocabulary of a project's environments block
// has exactly one home — this package describes the project, env loads
// what the project declares.
const (
	EnvDev     = "dev"
	EnvHomelab = "homelab"
	EnvProd    = "prod"
)

// ConfigLoader is the read seam for project.yaml. config.Manager satisfies
// it; the project-authoring entry points take it as a dependency so every starting
// state — missing file, existing file, corrupt file — and the post-write
// validation reload can be exercised without touching a filesystem.
type ConfigLoader interface {
	Load(path string) (*config.Project, error)
}

// DefaultBase is the compiled-in counterpart of the shipped sample
// project.yaml's shared block: the image pins and infra plumbing (postgres,
// authelia, redis, seafile, backup retention) that personalization must not
// re-guess. `domus init` seeds itself from this when no project.yaml
// exists, so the wizard can create the template in any directory — an
// domus checkout is not required. The drift guard test
// TestDefaultBaseMatchesShippedSample keeps these pins honest with the
// sample; upgrading an image means editing both.
//
// Deliberately absent: branding and app_timezone. Those are personalization,
// not repo-owned pins — the wizard prompts for them, and a directory without
// a project.yaml opens those prompts empty (the timezone prompt instead
// opens with this machine's detected zone, or demands an answer when
// nothing is detectable — never a silent Etc/UTC), so nothing seeds a
// product name into the user's own project identity.
func DefaultBase() config.Shared {
	return config.Shared{
		Images: config.Images{
			Caddy:          "caddy:2.11.3",
			CaddyDesec:     "ghcr.io/dazedword/caddy-desec:2.11.3",
			Authelia:       "authelia/authelia:4.39.28",
			Radicale:       "tomsquest/docker-radicale:3.9.3.1",
			Immich:         "ghcr.io/immich-app/immich-server:v3.4.3",
			ImmichML:       "ghcr.io/immich-app/immich-machine-learning:v3.4.3",
			Postgres:       "tensorchord/vchord-postgres:pg16-v1.1.1",
			Valkey:         "valkey/valkey:8-alpine",
			Seafile:        "seafileltd/seafile-mc:13.0.32",
			SeafileDB:      "mariadb:10.11",
			Affine:         "ghcr.io/toeverything/affine",
			AffineRevision: "0.27.4",
			LLDAP:          "lldap/lldap:v0.6.4",
			Firefly:        "fireflyiii/core:version-6.7.21",
			KitchenOwlWeb:  "tombursch/kitchenowl-web:v0.9.1",
			KitchenOwlBack: "tombursch/kitchenowl-backend:v0.9.1",
			Vaultwarden:    "vaultwarden/server:1.38.0",
			Restic:         "restic/restic:0.20.0",
			Alpine:         "alpine:3.25.1",
			Mailpit:        "axllent/mailpit:v1.35.1",
		},
		Subdomains: DefaultSubdomains(),
		Timezone:   config.DefaultTimezone,
		Postgres:   config.PostgresBlock{Port: 5432, User: "postgres", DBName: "postgres"},
		Authelia:   config.AutheliaBlock{InternalURL: "http://authelia:9091", Theme: "light"},
		Redis:      config.RedisBlock{CacheProvider: "redis", Host: "valkey", Port: 6379},
		Seafile: config.SeafileBlock{
			Protocol:    "https",
			MySQLPort:   3306,
			CCNetDB:     "ccnet_db",
			SeafileDB:   "seafile_db",
			SeahubDB:    "seahub_db",
			LogToStdout: false,
			ServiceURL:  "http://seafile:8000",
		},
		Backup: config.BackupShared{KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6},
	}
}

// ExistingOrDefaults resolves the wizard's starting project through the
// injected loader: an existing project.yaml is an editable source of truth
// (re-init keeps its values and pins); a missing one starts from the
// built-in defaults so `domus init` can create the template anywhere. An
// unparseable file is a hard error — never silently re-seed over user data.
func ExistingOrDefaults(cfg ConfigLoader, paths Paths) (*config.Project, error) {
	existing, err := cfg.Load(paths.ProjectFile)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("existing %s is not readable: %w", MarkerRelPath, err)
	}
	return &config.Project{Shared: DefaultBase()}, nil
}
