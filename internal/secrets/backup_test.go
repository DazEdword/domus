package secrets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/console"
	"github.com/dazedword/domus/internal/env"
	"github.com/dazedword/domus/internal/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var bundleNow = time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC)

// untar reads the gzip'd bundle bytes into a name → content map.
func untar(t *testing.T, data []byte) map[string]string {
	t.Helper()

	zr, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	tr := tar.NewReader(zr)

	files := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), hdr.FileInfo().Mode(),
			"every bundle entry stays owner-only: %s", hdr.Name)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		files[hdr.Name] = string(body)
	}
	return files
}

// writeProject lays down project.yaml with one environment whose restic
// target is a b2:// repository (which is what makes the B2 pair required).
func writeProject(t *testing.T, root string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, "project.yaml"),
		[]byte("environments:\n  dev:\n    name: dev\n    restic:\n      enabled: true\n      repository: b2:testbucket\n"), 0o600))
}

// fakeLoader stands in for the sops decrypt inside the Auditor.
type fakeLoader struct {
	cfg *env.EnvConfig
	err error
}

func (f *fakeLoader) Load(_ context.Context, _ env.EnvName) (*env.EnvConfig, error) {
	return f.cfg, f.err
}

// pointAuditor replaces the service's production auditor with the fake.
func pointAuditor(svc *Service, loader env.VaultLoader) {
	svc.Auditor = &env.Auditor{
		Paths:    svc.Paths,
		FS:       file.NewFileManager(),
		Loader:   loader,
		LookPath: func(string) (string, error) { return "/bin/sops", nil },
	}
}

func TestPlanBackupScopeAndDestination(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	writeProject(t, root)

	// The default destination is the tool-owned backups dir beside the
	// user config file (config.BackupDir, resolved by os.UserConfigDir):
	// planning resolves it, it never creates it.
	defaultDir, err := config.BackupDir()
	require.NoError(t, err)

	plan, err := svc.PlanBackup("dev", BackupOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"dev"}, plan.Envs)
	assert.False(t, plan.Streamed)
	assert.Equal(t, defaultDir, filepath.Dir(plan.Path))
	assert.NotEqual(t, root, filepath.Dir(plan.Path), "the default destination is outside the project")
	assert.Contains(t, filepath.Base(plan.Path), "-dev-")
	assert.Contains(t, filepath.Base(plan.Path), ".tar.gz")

	all, err := svc.PlanBackup("dev", BackupOptions{All: true})
	require.NoError(t, err) // dev is the only env in this project
	assert.Equal(t, []string{"dev"}, all.Envs)

	stream, err := svc.PlanBackup("dev", BackupOptions{Out: "-"})
	require.NoError(t, err)
	assert.True(t, stream.Streamed)
	assert.Empty(t, stream.Path)

	_, err = svc.PlanBackup("staging", BackupOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid environment: staging")
}

func TestPlanBackupRefusesInsideRepo(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	writeProject(t, root)

	_, err := svc.PlanBackup("dev", BackupOptions{Out: root})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "inside the project")

	// Force is the acknowledged escape hatch.
	plan, err := svc.PlanBackup("dev", BackupOptions{Out: root, Force: true})
	require.NoError(t, err)
	assert.Contains(t, plan.Path, root)
}

func TestBuildBundleCollectsEverythingPresent(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n# public key: age1devpubkey\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"),
		[]byte("data: ENC[AES256_GCM,data:dev]\n"), 0o600))

	creds := map[string]map[string]string{
		"dev": {"RESTIC_PASSWORD": "restic-42", "B2_ACCOUNT_ID": "keyid", "B2_ACCOUNT_KEY": ""},
	}
	var buf bytes.Buffer
	res, err := svc.buildBundle(&buf, []string{"dev"}, creds, bundleNow)
	require.NoError(t, err)

	files := untar(t, buf.Bytes())
	assert.Contains(t, files, "RESTORE.txt")
	assert.Contains(t, files, ".sops.yaml")
	assert.Equal(t, "data: ENC[AES256_GCM,data:dev]\n", files["deploy/env/secrets.dev.enc.yaml"])
	assert.Contains(t, files[".sops/dev/keys.txt"], "AGE-SECRET-KEY-1DEV")
	assert.Contains(t, files["credentials/dev.txt"], "RESTIC_PASSWORD=restic-42")
	assert.Contains(t, files["credentials/dev.txt"], "B2_ACCOUNT_ID=keyid")
	assert.NotContains(t, files["credentials/dev.txt"], "B2_ACCOUNT_KEY",
		"unset credentials never appear, not even empty")

	assert.Empty(t, res.Warnings)
	require.Len(t, res.Envs, 1)
	assert.Equal(t, []string{
		".sops/dev/keys.txt",
		"deploy/env/secrets.dev.enc.yaml",
		"credentials/dev.txt",
	}, res.Envs[0].Files)
	assert.Contains(t, files["RESTORE.txt"], "credentials/dev.txt")
}

func TestBuildBundleWarnsAndSkipsMissingArtifacts(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".sops", "prod"), 0o700))

	var buf bytes.Buffer
	res, err := svc.buildBundle(&buf, []string{"dev", "prod"}, nil, bundleNow)
	require.NoError(t, err, "a missing vault must not abort the rescue of what exists")

	files := untar(t, buf.Bytes())
	assert.Contains(t, files, ".sops/dev/keys.txt")
	assert.NotContains(t, files, "deploy/env/secrets.dev.enc.yaml")
	assert.NotContains(t, files, ".sops/prod/keys.txt")

	require.Len(t, res.Envs, 2)
	assert.Len(t, res.Envs[0].Files, 1) // dev: identity only
	assert.Empty(t, res.Envs[1].Files)  // prod: nothing at all

	notes := warningNotes(res)
	assert.Contains(t, strings.Join(notes["dev"], "\n"), "no encrypted vault at deploy/env/secrets.dev.enc.yaml")
	assert.Contains(t, strings.Join(notes["dev"], "\n"), "domus deploy setup -e dev")
	assert.Contains(t, strings.Join(notes["prod"], "\n"), "no age identity at .sops/prod/keys.txt")
	assert.Contains(t, strings.Join(notes["prod"], "\n"), "domus deploy setup -e prod")
}

func TestBuildBundleNothingToBundle(t *testing.T) {
	svc, _, _, _ := newTestService(t)

	// Nothing is removed from disk here: the .sops.yaml gap is faked
	// through the FS seam, the way every other failure this bundle
	// survives is faked. The fixture leaves no keys or vaults behind it,
	// so an absent .sops.yaml means there is nothing to bundle.
	sopsYAML := svc.Paths.SopsConfigFile()
	svc.FS = &file.MockFileManager{
		ReadFileFunc: func(path string) ([]byte, error) {
			if path == sopsYAML {
				return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
			}
			return os.ReadFile(path)
		},
		StatFunc: func(path string) (os.FileInfo, error) {
			if path == sopsYAML {
				return nil, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
			}
			return os.Stat(path)
		},
	}

	var buf bytes.Buffer
	_, err := svc.buildBundle(&buf, []string{"dev"}, nil, bundleNow)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing to back up")
	assert.Zero(t, buf.Len(), "no partial archive may leak to the writer")

	// And the disk kept its file: the unit's claim was about the tool's
	// view, never about the repository.
	info, err := os.Stat(sopsYAML)
	require.NoError(t, err)
	assert.NotZero(t, info.Size(), ".sops.yaml survives on disk")
}

func TestBuildBundleOmitsEmptyCredentialFiles(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))

	var buf bytes.Buffer
	_, err := svc.buildBundle(&buf, []string{"dev"},
		map[string]map[string]string{"dev": {"RESTIC_PASSWORD": "  "}}, bundleNow)
	require.NoError(t, err)

	assert.NotContains(t, untar(t, buf.Bytes()), "credentials/dev.txt",
		"whitespace-only values are unset values")
}

func TestVaultPresent(t *testing.T) {
	svc, _, root, _ := newTestService(t)

	assert.False(t, svc.vaultPresent("dev"))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"),
		[]byte("enc\n"), 0o600))
	assert.True(t, svc.vaultPresent("dev"))
}

// The FS seam lets the persistence contract be tested without a disk:
// 0700 parent, 0600 bundle, and an existing bundle is never overwritten.
func TestPersistBundleThroughTheSeam(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))

	out := filepath.Join(root, "out", "b.tar.gz")
	var mkdirPerm, writePerm os.FileMode
	var written []byte
	bundleExists := false

	svc.FS = &file.MockFileManager{
		ReadFileFunc: os.ReadFile,
		StatFunc: func(path string) (os.FileInfo, error) {
			if path == out {
				if bundleExists {
					return fakeInfo{}, nil
				}
				return nil, fs.ErrNotExist
			}
			return os.Stat(path)
		},
		MkdirAllFunc: func(_ string, perm os.FileMode) error {
			mkdirPerm = perm
			return nil
		},
		WriteFileFunc: func(_ string, data []byte, perm os.FileMode) error {
			written, writePerm = data, perm
			return nil
		},
	}

	res, err := svc.persistBundle(out, []string{"dev"}, nil, bundleNow)
	require.NoError(t, err)
	assert.NotNil(t, res)
	assert.Equal(t, os.FileMode(0o700), mkdirPerm, "bundle directory is owner-only")
	assert.Equal(t, os.FileMode(0o600), writePerm, "bundle file is owner-only")
	assert.Contains(t, untar(t, written), ".sops/dev/keys.txt")

	bundleExists = true
	_, err = svc.persistBundle(out, []string{"dev"}, nil, bundleNow)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to overwrite")
}

func TestBuildBundleNotesOverriddenKeyFile(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))
	t.Setenv("SOPS_AGE_KEY_FILE", filepath.Join(root, "elsewhere", "keys.txt"))

	var buf bytes.Buffer
	res, err := svc.buildBundle(&buf, []string{"dev"}, nil, bundleNow)
	require.NoError(t, err)
	assert.Contains(t, strings.Join(warningNotes(res)[""], "\n"), "SOPS_AGE_KEY_FILE")
}

// TestBackupAuditsCredentialsBeforeBundling is the flow test the loose
// functions could not express without a real sops run: the fake auditor
// returns a vault whose B2 pair is unset, and the plan+Backup cycle must
// bundle what is set while warning about what is not.
func TestBackupAuditsCredentialsBeforeBundling(t *testing.T) {
	svc, _, root, _ := newTestService(t)
	writeProject(t, root)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", "secrets.dev.enc.yaml"),
		[]byte("data: ENC[AES256_GCM,data:dev]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "deploy", "env", ".env.dev"),
		[]byte("DOMAIN=x.dev\n"), 0o600))
	pointAuditor(svc, &fakeLoader{cfg: &env.EnvConfig{
		Secrets: env.Secrets{ResticPassword: "restic-42"},
	}})

	plan, err := svc.PlanBackup("dev", BackupOptions{Out: t.TempDir()})
	require.NoError(t, err)
	res, err := svc.Backup(context.Background(), plan)
	require.NoError(t, err)

	files := untar(t, readBundle(t, res.Path))
	require.Contains(t, files, "credentials/dev.txt")
	assert.Contains(t, files["credentials/dev.txt"], "RESTIC_PASSWORD=restic-42")
	notes := warningNotes(res)
	require.Len(t, notes["dev"], 2)
	assert.Contains(t, strings.Join(notes["dev"], "\n"), "B2_ACCOUNT_ID is unset")
	assert.Contains(t, strings.Join(notes["dev"], "\n"), "Backblaze B2 keyID")
}

func TestBackupStreamsToSessionStdout(t *testing.T) {
	svc, _, root, rec := newTestService(t)
	writeProject(t, root)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sops", "dev", "keys.txt"),
		[]byte("AGE-SECRET-KEY-1DEV\n"), 0o600))

	stream := &bytes.Buffer{}
	svc.Streams = console.Streams{Stdout: stream, Stderr: stream}

	plan, err := svc.PlanBackup("dev", BackupOptions{Out: "-"})
	require.NoError(t, err)
	res, err := svc.Backup(context.Background(), plan)
	require.NoError(t, err)

	assert.True(t, res.Streamed)
	assert.Equal(t, "stdout", res.Path)
	assert.Contains(t, rec.Output(), "Writing the out-of-band secrets bundle for dev")

	files := untar(t, stream.Bytes())
	assert.Contains(t, files, ".sops/dev/keys.txt")
	assert.Contains(t, files, "RESTORE.txt")
}

func readBundle(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func warningNotes(res *BackupResult) map[string][]string {
	out := map[string][]string{}
	for _, w := range res.Warnings {
		out[w.Env] = append(out[w.Env], w.Note)
	}
	return out
}

// fakeInfo is the minimal os.FileInfo the mock's exists path needs.
type fakeInfo struct{}

func (fakeInfo) Name() string       { return "b.tar.gz" }
func (fakeInfo) Size() int64        { return 0 }
func (fakeInfo) Mode() os.FileMode  { return 0o600 }
func (fakeInfo) ModTime() time.Time { return bundleNow }
func (fakeInfo) IsDir() bool        { return false }
func (fakeInfo) Sys() any           { return nil }
