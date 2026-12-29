package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// knownStepServices lists catalog and cross-cutting service domains.
var knownStepServices = map[string]bool{
	"auth": true, "drive": true, "photos": true, "backup": true,
	"db":        true, // shared postgres cluster
	"passwords": true, // vaultwarden
}

// registryIDs pins the registered steps.
var registryIDs = map[string]bool{
	"pg-databases":    true,
	"lldap-admin":     true,
	"seafile-restart": true,
	"photos-admin":    true,
	"vaultwarden-sso": true,
	"backup-init":     true,
}

func TestStepRegistryInvariants(t *testing.T) {
	steps := Steps(nil)
	require.NotEmpty(t, steps)
	assert.Len(t, steps, len(registryIDs), "the registry changed; a new automated step needs probes and tests, a removed one lands here too")

	seen := map[string]bool{}
	for _, s := range steps {
		assert.False(t, seen[s.ID], "duplicate step id %q", s.ID)
		seen[s.ID] = true
		assert.True(t, registryIDs[s.ID], "step %q is not pinned in registryIDs", s.ID)
		assert.True(t, knownStepServices[s.Service], "step %q keys off unknown service %q — the catalog is one vocabulary", s.ID, s.Service)
		assert.NotEmpty(t, s.Title, s.ID)
		assert.NotEmpty(t, s.Guidance, "every step must carry real guidance (the human fallback): %s", s.ID)

		// Every registered step is automated.
		require.NotNil(t, s.Done, s.ID)
		require.NotNil(t, s.Run, s.ID)
	}
}

// deploymentWithServices builds a deployment with injected selection.
func deploymentWithServices(services map[string]bool) *config.Deployment {
	p := &config.Project{
		Shared:       config.Shared{Services: services},
		Environments: map[string]config.Deployment{"dev": {Name: "dev"}},
	}
	p.ApplySharedSelection()
	d := p.Environments["dev"]
	return &d
}

func TestStepsGateDisabledApps(t *testing.T) {
	d := deploymentWithServices(map[string]bool{
		config.ServiceDrive:  false,
		config.ServicePhotos: false,
	})
	steps := Steps(d)
	assert.NotNil(t, findStep(t, steps, "pg-databases"), "shared databases stay")
	assert.NotNil(t, findStep(t, steps, "lldap-admin"), "identity stays")
	assert.Nil(t, findStep(t, steps, "seafile-restart"), "drive off means no seafile restart")
	assert.Nil(t, findStep(t, steps, "photos-admin"), "photos off means no immich signup")

	onlyDriveOff := Steps(deploymentWithServices(map[string]bool{config.ServiceDrive: false}))
	assert.Nil(t, findStep(t, onlyDriveOff, "seafile-restart"))
	assert.NotNil(t, findStep(t, onlyDriveOff, "photos-admin"))
}

func TestStepsBackupGating(t *testing.T) {
	// Degraded table keeps backup visible and unverified.
	assert.NotNil(t, findStep(t, Steps(nil), "backup-init"))

	disabled := &config.Deployment{}
	disabled.Restic.Enabled = false
	assert.Nil(t, findStep(t, Steps(disabled), "backup-init"), "restic disabled is no step, not an open one")

	enabled := &config.Deployment{}
	enabled.Restic.Enabled = true
	assert.NotNil(t, findStep(t, Steps(enabled), "backup-init"))
}

func findStep(t *testing.T, steps []Step, id string) *Step {
	t.Helper()
	for i, s := range steps {
		if s.ID == id {
			return &steps[i]
		}
	}
	return nil
}

func TestStepStatusProbePaths(t *testing.T) {
	deps := StepDeps{EnvName: "dev"}
	cases := []struct {
		name string
		step Step
		want StepStatus
	}{
		{"done", Step{ID: "x",
			Done: func(context.Context, StepDeps) (bool, error) { return true, nil }}, StepDone},
		{"open", Step{ID: "x",
			Done: func(context.Context, StepDeps) (bool, error) { return false, nil }}, StepOpen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.step.Status(context.Background(), deps)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("probe failure is unknown, not open", func(t *testing.T) {
		s := Step{ID: "x",
			Done: func(context.Context, StepDeps) (bool, error) { return false, assert.AnError }}
		status, err := s.Status(context.Background(), deps)
		assert.ErrorIs(t, err, assert.AnError)
		assert.Equal(t, StepUnknown, status)
		assert.Equal(t, "unverified", status.String())
	})
}

func pgDeps(dbs, exts []string, dbErr, extErr error) StepDeps {
	return StepDeps{Exec: func(_ context.Context, service string, cmd []string) (string, error) {
		if service != "postgres" || cmd[0] != "sh" || cmd[1] != "-c" {
			panic("pg probe must list databases via sh -c inside postgres, got " + service)
		}
		if cmd[2] == pgListDatabases {
			return strings.Join(dbs, "\n"), dbErr
		}
		return strings.Join(exts, "\n"), extErr
	}}
}

func TestPGDatabasesDone(t *testing.T) {
	all := []string{"postgres", "template1", "authelia", "immich", "affine", "firefly", "kitchenowl", "lldap"}
	both := []string{"vector", "vchord"}

	t.Run("complete cluster is done", func(t *testing.T) {
		got, err := stepPGDatabases().Done(context.Background(), pgDeps(all, both, nil, nil))
		require.NoError(t, err)
		assert.True(t, got)
	})

	t.Run("conditional databases are only expected when their vault password is set", func(t *testing.T) {
		// No database passwords means the skipped databases are done.
		deps := pgDeps([]string{"authelia", "immich", "affine"}, both, nil, nil)
		got, err := stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.True(t, got)

		deps.Vault = map[string]string{"FIREFLY_DB_PASSWORD": "x"}
		got, err = stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.False(t, got, "the vault promises firefly: the row is open, not done")
	})

	t.Run("disabled apps are not expected even when the vault carries their secrets", func(t *testing.T) {
		deps := pgDeps([]string{"authelia"}, both, nil, nil)
		deps.Cfg = deploymentWithServices(map[string]bool{
			config.ServicePhotos:     false,
			config.ServiceWiki:       false,
			config.ServiceAccounting: false,
			config.ServiceShopping:   false,
		})
		deps.Vault = map[string]string{
			"FIREFLY_DB_PASSWORD":    "x",
			"KITCHENOWL_DB_PASSWORD": "y",
		}
		deps.Exec = func(_ context.Context, service string, cmd []string) (string, error) {
			if cmd[2] == pgListImmichExtensions {
				t.Fatal("photos disabled must not probe immich extensions")
			}
			return "authelia", nil
		}
		got, err := stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.True(t, got, "only authelia is expected with those apps off")

		// Under all-on, missing immich/affine databases are open work.
		deps.Cfg = nil
		deps.Exec = pgDeps([]string{"authelia"}, both, nil, nil).Exec
		got, err = stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("photos disabled needs no immich extension probe", func(t *testing.T) {
		deps := pgDeps([]string{"authelia"}, nil, nil, nil)
		deps.Cfg = deploymentWithServices(map[string]bool{
			config.ServicePhotos:     false,
			config.ServiceWiki:       false,
			config.ServiceAccounting: false,
			config.ServiceShopping:   false,
		})
		deps.Exec = func(_ context.Context, _ string, cmd []string) (string, error) {
			if cmd[2] == pgListImmichExtensions {
				t.Fatal("photos disabled must not probe immich extensions")
			}
			return "authelia", nil
		}
		got, err := stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.True(t, got)
	})

	t.Run("half-created init: databases without the immich extensions", func(t *testing.T) {
		deps := pgDeps(all, []string{"vector"}, nil, nil)
		got, err := stepPGDatabases().Done(context.Background(), deps)
		require.NoError(t, err)
		assert.False(t, got, "vchord missing is repairable, so open — not unknown")
	})

	t.Run("a dead listing is unknown, never open", func(t *testing.T) {
		_, err := stepPGDatabases().Done(context.Background(), pgDeps(nil, nil, assert.AnError, nil))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "did not answer")

		_, err = stepPGDatabases().Done(context.Background(), pgDeps(all, nil, nil, assert.AnError))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "extension listing failed")
	})
}

func TestPGDatabasesRun(t *testing.T) {
	t.Run("re-runs the idempotent init script", func(t *testing.T) {
		var got []string
		deps := StepDeps{Exec: func(_ context.Context, service string, cmd []string) (string, error) {
			got = append(got, service+" "+strings.Join(cmd, " "))
			return "PostgreSQL initialization complete.", nil
		}}
		require.NoError(t, stepPGDatabases().Run(context.Background(), deps))
		assert.Equal(t, []string{"postgres bash /docker-entrypoint-initdb.d/init-databases.sh"}, got)
	})

	t.Run("failure carries the script's own diagnosis", func(t *testing.T) {
		deps := StepDeps{Exec: func(context.Context, string, []string) (string, error) {
			return "Verifying PostgreSQL initialization...\nPostgreSQL initialization INCOMPLETE — missing: kitchenowl",
				errors.New("exit status 1")
		}}
		err := stepPGDatabases().Run(context.Background(), deps)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "INCOMPLETE — missing: kitchenowl")
	})
}

func TestStepsDatabasesLead(t *testing.T) {
	// Databases run before dependent app steps.
	steps := Steps(nil)
	require.NotEmpty(t, steps)
	assert.Equal(t, "pg-databases", steps[0].ID)
}

// dirJSON renders the LLDAP GraphQL listing shape.
func dirJSON(t *testing.T, users, groups []string) string {
	t.Helper()
	type u struct {
		ID string `json:"id"`
	}
	type g struct {
		DisplayName string `json:"displayName"`
	}
	var resp struct {
		Data struct {
			Users  []u `json:"users"`
			Groups []g `json:"groups"`
		} `json:"data"`
	}
	for _, x := range users {
		resp.Data.Users = append(resp.Data.Users, u{x})
	}
	for _, x := range groups {
		resp.Data.Groups = append(resp.Data.Groups, g{x})
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	return string(raw)
}

func lldapCfg(users, groups []string) *config.Deployment {
	cfg := &config.Deployment{}
	cfg.LLDAP.Groups = groups
	for _, u := range users {
		cfg.LLDAP.Users = append(cfg.LLDAP.Users, config.LLDAPUser{ID: u})
	}
	return cfg
}

func TestLLDAPSeedProbe(t *testing.T) {
	cases := []struct {
		name    string
		users   []string
		groups  []string
		out     string
		execErr error
		want    bool
		wantErr string
	}{
		{name: "everything declared is live",
			users: []string{"fc-admin", "parent1"}, groups: []string{"admin", "family"},
			out:  dirJSON(t, []string{"fc-admin", "parent1", "stray"}, []string{"admin", "family", "extra"}),
			want: true},
		{name: "a declared user is missing",
			users: []string{"fc-admin", "parent1"}, groups: []string{"admin", "family"},
			out:  dirJSON(t, []string{"fc-admin"}, []string{"admin", "family"}),
			want: false},
		{name: "a contract group is missing",
			users: []string{"fc-admin"}, groups: []string{"admin", "family"},
			out:  dirJSON(t, []string{"fc-admin"}, []string{"admin"}),
			want: false},
		{name: "rotated admin password is unverifiable, not open",
			users: []string{"fc-admin"}, groups: []string{"admin", "family"},
			execErr: errors.New("exec failed: exit status 3"),
			wantErr: "rotated"},
		{name: "unreachable stack is unverifiable",
			users: []string{"fc-admin"}, groups: []string{"admin"},
			execErr: errors.New("connection reset by peer"),
			wantErr: "probe failed"},
		{name: "unreadable listing",
			users: []string{"fc-admin"}, groups: []string{"admin"},
			out: "not json", wantErr: "unreadable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := StepDeps{
				Cfg:  lldapCfg(tc.users, tc.groups),
				Exec: func(context.Context, string, []string) (string, error) { return tc.out, tc.execErr },
			}
			got, err := stepLLDAPSeed().Done(context.Background(), deps)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLLDAPSeedRun(t *testing.T) {
	var svc string
	var argv []string
	deps := StepDeps{Exec: func(_ context.Context, s string, c []string) (string, error) {
		svc, argv = s, c
		return "Group \"admin\" already exists\nUser \"fc-admin\" already exists\n", nil
	}}
	require.NoError(t, stepLLDAPSeed().Run(context.Background(), deps))
	assert.Equal(t, "lldap", svc)
	assert.Equal(t, []string{"/app/bootstrap.sh"}, argv)

	failing := StepDeps{Exec: func(context.Context, string, []string) (string, error) {
		return "", errors.New("exit status 1")
	}}
	assert.Error(t, stepLLDAPSeed().Run(context.Background(), failing))
}

// immichDeps wires Immich step dependencies around a handler.
func immichDeps(t *testing.T, handler http.HandlerFunc) StepDeps {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return StepDeps{
		EnvName:    "dev",
		AccessURLs: map[string]string{"Photos": srv.URL},
		HTTP:       srv.Client(),
	}
}

func TestImmichProbe(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		want    bool
		wantErr bool
	}{
		{"guard rejects: admin exists (v3)", http.StatusBadRequest, `{"message":"Admin setup is not available"}`, true, false},
		{"guard rejects: admin exists (v2)", http.StatusBadRequest, `{"message":"This server already has an admin"}`, true, false},
		{"guard passed: validation complains, setup open", http.StatusBadRequest, `{"message":["email must be an email"]}`, false, false},
		{"server down-ish answer is no verdict", http.StatusInternalServerError, "boom", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := immichDeps(t, func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, immichSignUpPath, r.URL.Path)
				require.Equal(t, http.MethodPost, r.Method)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			got, err := immichHasAdmin(context.Background(), deps)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestImmichRun(t *testing.T) {
	t.Run("signup accepted", func(t *testing.T) {
		var body map[string]string
		deps := immichDeps(t, func(w http.ResponseWriter, r *http.Request) {
			var got map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			if got["email"] == "" { // awaiting first signup
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"message":["email must be an email"]}`)
				return
			}
			body = got
			w.WriteHeader(http.StatusCreated)
		})
		deps.Admin = &ImmichAdmin{Email: "admin@dev.home", Password: "secretpw", Name: "Admin"}
		require.NoError(t, stepPhotosAdmin().Run(context.Background(), deps))
		assert.Equal(t, "admin@dev.home", body["email"])
		assert.Equal(t, "secretpw", body["password"])
		assert.Equal(t, "Admin", body["name"])
	})

	t.Run("the secret is asked only once signup is confirmed open", func(t *testing.T) {
		var sent map[string]string
		guardSeen := 0
		deps := immichDeps(t, func(w http.ResponseWriter, r *http.Request) {
			var got map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
			if got["email"] == "" {
				guardSeen++
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"message":["email must be an email"]}`)
				return
			}
			sent = got
			w.WriteHeader(http.StatusCreated)
		})
		prompts := 0
		deps.Admin = &ImmichAdmin{Email: "admin@dev.home", Name: "Admin"}
		deps.PromptAdminPassword = func() (string, error) {
			prompts++
			return "chosen-later", nil
		}
		require.NoError(t, stepPhotosAdmin().Run(context.Background(), deps))
		assert.Equal(t, 1, prompts, "asked once, and only after the guard said open")
		assert.GreaterOrEqual(t, guardSeen, 1)
		require.NotNil(t, sent)
		assert.Equal(t, "chosen-later", sent["password"])
	})

	t.Run("a cold server never earns the secret", func(t *testing.T) {
		restoreGrace, restoreWait := immichSignUpGrace, immichSignUpWait
		immichSignUpGrace = 60 * time.Millisecond
		immichSignUpWait = 10 * time.Millisecond
		t.Cleanup(func() { immichSignUpGrace, immichSignUpWait = restoreGrace, restoreWait })

		deps := immichDeps(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		prompted := false
		deps.Admin = &ImmichAdmin{Email: "admin@dev.home"}
		deps.PromptAdminPassword = func() (string, error) {
			prompted = true
			return "x", nil
		}
		err := stepPhotosAdmin().Run(context.Background(), deps)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "never answered")
		assert.False(t, prompted, "no prompt against a server that cannot use it")
	})

	t.Run("converged elsewhere is success", func(t *testing.T) {
		deps := immichDeps(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":"Admin setup is not available"}`)
		})
		deps.Admin = &ImmichAdmin{Email: "admin@dev.home"}
		deps.PromptAdminPassword = func() (string, error) {
			t.Error("an owned instance must not be asked for a new secret")
			return "", nil
		}
		require.NoError(t, stepPhotosAdmin().Run(context.Background(), deps))
	})

	t.Run("no candidate is a refusal, never a guess", func(t *testing.T) {
		deps := immichDeps(t, func(http.ResponseWriter, *http.Request) { t.Fatal("must not dial") })
		err := stepPhotosAdmin().Run(context.Background(), deps)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no admin candidate")
	})

	t.Run("a real rejection surfaces verbatim", func(t *testing.T) {
		deps := immichDeps(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"password too short"}`)
		})
		deps.Admin = &ImmichAdmin{Email: "admin@dev.home", Password: "x"}
		err := stepPhotosAdmin().Run(context.Background(), deps)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "password too short")
	})

	t.Run("missing Photos URL is unverified, never open", func(t *testing.T) {
		deps := StepDeps{EnvName: "dev", HTTP: http.DefaultClient}
		_, err := immichHasAdmin(context.Background(), deps)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no Photos access URL")
	})
}

func TestImmichNameFallsBackToEmail(t *testing.T) {
	body := immichSignUpBody(&ImmichAdmin{Email: "admin@dev.home", Password: "pw"})
	assert.Contains(t, body, `"name":"admin@dev.home"`)
	named := immichSignUpBody(&ImmichAdmin{Email: "a@b.c", Name: "Admin", Password: "pw"})
	assert.Contains(t, named, `"name":"Admin"`)
}

func TestResticProbe(t *testing.T) {
	cases := []struct {
		name     string
		out      string
		execErr  error
		mountOut string
		mountErr error
		want     bool
		wantErr  string
	}{
		{name: "repo answers with a config", out: "version 4\nid abc\n", want: true},
		{name: "restic names the remedy", execErr: errors.New("exit status 1: did you forget to run 'restic init'?")},
		{name: "config does not exist", execErr: errors.New("Create(read): config does not exist")},
		{name: "transport failure is no verdict", execErr: errors.New("connection reset by peer"), wantErr: "probe failed"},
		{
			name:     "repo ready but mounts drifted is unverified, not done",
			out:      "version 4\nid abc\n",
			mountErr: errors.New("exit status 1: FATAL: the compose file mounts these into restic-scheduler but they are absent in the running container: /data/seafile"),
			wantErr:  "mount contract violated",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := StepDeps{Exec: func(_ context.Context, service string, cmd []string) (string, error) {
				assert.Equal(t, "restic-scheduler", service)
				switch cmd[0] {
				case "restic":
					assert.Equal(t, []string{"restic", "cat", "config"}, cmd)
					return tc.out, tc.execErr
				default:
					assert.Equal(t, []string{"/usr/local/bin/run-backup.sh", "--check"}, cmd)
					return tc.mountOut, tc.mountErr
				}
			}}
			got, err := stepBackupInit().Done(context.Background(), deps)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResticInitRun(t *testing.T) {
	// execScript routes init and mount-check execs for one scenario.
	execScript := func(t *testing.T, initOut string, initErr, mountErr error) (*[]string, StepDeps) {
		t.Helper()
		var called []string
		return &called, StepDeps{Exec: func(_ context.Context, _ string, cmd []string) (string, error) {
			called = append(called, strings.Join(cmd, " "))
			if cmd[0] == "restic" {
				return initOut, initErr
			}
			return "", mountErr
		}}
	}

	called, deps := execScript(t, "create exclusive /data/keys/abc: file already exists", nil, nil)
	require.NoError(t, stepBackupInit().Run(context.Background(), deps))
	assert.Equal(t, []string{"restic init", "/usr/local/bin/run-backup.sh --check"}, *called)

	// Already-initialized is converged, and the mount check still runs.
	_, converged := execScript(t, "", errors.New("exit status 1: repository already initialized"), nil)
	require.NoError(t, stepBackupInit().Run(context.Background(), converged))

	_, bad := execScript(t, "", errors.New("authorization failure"), nil)
	assert.Error(t, stepBackupInit().Run(context.Background(), bad))

	_, drifted := execScript(t, "", nil, errors.New("exit status 1: FATAL: ... /data/seafile_db"))
	err := stepBackupInit().Run(context.Background(), drifted)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "domus deploy up", "the failure ships the recreation order, since re-running cannot fix drift")
}

func TestSeafileRestart(t *testing.T) {
	yes := StepDeps{Exec: func(_ context.Context, service string, _ []string) (string, error) {
		assert.Equal(t, "seafile", service)
		return "yes\n", nil
	}}
	done, err := stepSeafileRestart().Done(context.Background(), yes)
	require.NoError(t, err)
	assert.True(t, done, "the OAuth fragment is live: the restart has been done")

	no := StepDeps{Exec: func(context.Context, string, []string) (string, error) { return "no", nil }}
	done, err = stepSeafileRestart().Done(context.Background(), no)
	require.NoError(t, err)
	assert.False(t, done, "first-boot overwrote the fragment: the restart is owed")

	garbage := StepDeps{Exec: func(context.Context, string, []string) (string, error) { return "maybe?", nil }}
	_, err = stepSeafileRestart().Done(context.Background(), garbage)
	assert.Error(t, err, "an unreadable answer is no verdict")

	var restarted string
	run := StepDeps{RestartService: func(_ context.Context, service string) error {
		restarted = service
		return nil
	}}
	require.NoError(t, stepSeafileRestart().Run(context.Background(), run))
	assert.Equal(t, "seafile", restarted)

	failing := StepDeps{RestartService: func(context.Context, string) error { return assert.AnError }}
	assert.ErrorIs(t, stepSeafileRestart().Run(context.Background(), failing), assert.AnError)

	t.Run("the restart is verified through the proxy, not just issued", func(t *testing.T) {
		oldGrace, oldBeat := stepVerifyGrace, verifyBeat
		stepVerifyGrace, verifyBeat = 100*time.Millisecond, time.Millisecond
		t.Cleanup(func() { stepVerifyGrace, verifyBeat = oldGrace, oldBeat })

		live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer live.Close()

		var restarted string
		deps := StepDeps{
			RestartService: func(_ context.Context, service string) error { restarted = service; return nil },
			AccessURLs:     map[string]string{"Drive": live.URL},
			HTTP:           live.Client(),
		}
		require.NoError(t, stepSeafileRestart().Run(context.Background(), deps))
		assert.Equal(t, "seafile", restarted)

		dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer dead.Close()

		deps = StepDeps{
			RestartService: func(context.Context, string) error { return nil },
			AccessURLs:     map[string]string{"Drive": dead.URL},
			HTTP:           dead.Client(),
		}
		err := stepSeafileRestart().Run(context.Background(), deps)
		require.Error(t, err, "a restart that leaves 502s is not a done step")
		assert.Contains(t, err.Error(), "HTTP 502")
		assert.Contains(t, err.Error(), "domus deploy logs seafile", "the error ships its own next command")
	})
}

func TestAdminCandidatesFromManifest(t *testing.T) {
	cfg := lldapCfg([]string{"fc-admin"}, []string{"admin", "family"})
	cfg.LLDAP.Users[0].Groups = []string{"admin"}
	cands := cfg.AdminCandidates()
	require.Len(t, cands, 1)
	assert.Equal(t, "fc-admin", cands[0].ID)
}

// The vault step probes from inside the vault container: reachability of the
// OIDC authority is what an SSO login needs, and nothing else observes it.
func TestVaultwardenSSOStep(t *testing.T) {
	serving := StepDeps{Exec: func(_ context.Context, service string, cmd []string) (string, error) {
		if service != "vaultwarden" || cmd[0] != "sh" || cmd[1] != "-c" {
			t.Fatal("the discovery probe must run sh -c inside vaultwarden")
		}
		return "yes\n", nil
	}}
	got, err := stepVaultwardenSSO().Done(context.Background(), serving)
	require.NoError(t, err)
	assert.True(t, got)

	refused := StepDeps{Exec: func(context.Context, string, []string) (string, error) { return "no\n", nil }}
	status, err := stepVaultwardenSSO().Status(context.Background(), refused)
	require.NoError(t, err)
	assert.Equal(t, StepOpen, status, "an unreachable authority is open work, not a failure")

	garbage := StepDeps{Exec: func(context.Context, string, []string) (string, error) { return "curl: (6) ...", nil }}
	_, err = stepVaultwardenSSO().Done(context.Background(), garbage)
	assert.Error(t, err, "an unreadable answer is no verdict")

	// Run restarts (which re-imports Caddy's root under `tls: internal`) and
	// then waits for the discovery document to actually answer.
	oldGrace, oldBeat := stepVerifyGrace, verifyBeat
	stepVerifyGrace, verifyBeat = 100*time.Millisecond, time.Millisecond
	t.Cleanup(func() { stepVerifyGrace, verifyBeat = oldGrace, oldBeat })

	var restarts int
	converged := StepDeps{
		RestartService: func(context.Context, string) error { restarts++; return nil },
		Exec: func(context.Context, string, []string) (string, error) {
			if restarts == 0 {
				return "no", nil
			}
			return "yes", nil
		},
	}
	require.NoError(t, stepVaultwardenSSO().Run(context.Background(), converged))
	assert.Equal(t, 1, restarts)

	stillDead := StepDeps{
		RestartService: func(context.Context, string) error { return nil },
		Exec:           func(context.Context, string, []string) (string, error) { return "no", nil },
	}
	err = stepVaultwardenSSO().Run(context.Background(), stillDead)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "still cannot reach its SSO authority")

	assert.Error(t, stepVaultwardenSSO().Run(context.Background(), StepDeps{}), "no restart seam")
}

func TestVaultwardenSSOStepRetriesTransportErrors(t *testing.T) {
	oldGrace, oldBeat := stepVerifyGrace, verifyBeat
	stepVerifyGrace, verifyBeat = 5*time.Second, time.Millisecond
	t.Cleanup(func() { stepVerifyGrace, verifyBeat = oldGrace, oldBeat })

	var calls int
	warming := StepDeps{
		RestartService: func(context.Context, string) error { return nil },
		Exec: func(context.Context, string, []string) (string, error) {
			calls++
			if calls < 3 {
				return "", errors.New("container vaultwarden-1 is not running")
			}
			return "yes\n", nil
		},
	}
	require.NoError(t, stepVaultwardenSSO().Run(context.Background(), warming),
		"two transient exec failures must not abort a step that converges on the third")
	assert.Equal(t, 3, calls)

	calls = 0
	crashing := StepDeps{
		RestartService: func(context.Context, string) error { return nil },
		Exec: func(context.Context, string, []string) (string, error) {
			calls++
			return "", errors.New("container is restarting")
		},
	}
	stepVerifyGrace = 50 * time.Millisecond
	err := stepVaultwardenSSO().Run(context.Background(), crashing)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "crash-looping")
	assert.Contains(t, err.Error(), "domus secrets fill", "the upgrade-shaped failure names its own repair")
	assert.Contains(t, err.Error(), "domus deploy logs vaultwarden")
	assert.Greater(t, calls, 1, "transient failures are retried, not fatal")
}

func TestVaultwardenProbeBoundsCurl(t *testing.T) {
	var payload string
	deps := StepDeps{Exec: func(_ context.Context, _ string, cmd []string) (string, error) {
		payload = strings.Join(cmd, " ")
		return "yes\n", nil
	}}
	done, err := stepVaultwardenSSO().Done(context.Background(), deps)
	require.NoError(t, err)
	assert.True(t, done)
	assert.Contains(t, payload, "curl -fsS -m 10", "the in-container curl carries its own deadline")
}
