package onboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/akalule-cloud/internal/config"
	"github.com/dazedword/akalule-cloud/internal/project"
)

// fakeLoader is the ConfigLoader double: canned responses in call order
// (exhausted => empty project) plus the observed paths for call-order
// assertions. Every branch of loadExistingOrDefaults is reachable through
// it without a filesystem.
type fakeLoader struct {
	canned []func() (*config.Project, error)
	calls  []string
}

func (f *fakeLoader) Load(path string) (*config.Project, error) {
	f.calls = append(f.calls, path)
	if len(f.canned) > 0 {
		next := f.canned[0]
		f.canned = f.canned[1:]
		return next()
	}
	return &config.Project{}, nil
}

// repoSample copies the shipped sample project.yaml into a temp root,
// mimicking a fresh clone. Without it, the wizard seeds itself from the
// built-in defaults (see DefaultBase).
func repoSample(t *testing.T) project.Paths {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "project.yaml"))
	require.NoError(t, err)
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), data, 0o644))
	return project.At(root)
}

// TestDefaultBaseMatchesShippedSample is the drift guard: DefaultBase is the
// compiled-in copy of the sample's shared block, so `akalule init` renders
// identically inside a checkout and in an empty directory. Upgrading an
// image tag means editing BOTH the sample and DefaultBase — this test fails
// the moment one moves without the other. Branding and app_timezone are
// deliberately excluded: they are personalization the wizard asks for, not
// repo-owned pins.
func TestDefaultBaseMatchesShippedSample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "project.yaml"))
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), project.MarkerRelPath)
	require.NoError(t, os.WriteFile(path, data, 0o600))

	sample, err := (&config.Manager{}).Load(path)
	require.NoError(t, err)

	base := DefaultBase()
	assert.Equal(t, sample.Shared.Images, base.Images)
	assert.Equal(t, sample.Shared.Postgres, base.Postgres)
	assert.Equal(t, sample.Shared.Authelia, base.Authelia)
	assert.Equal(t, sample.Shared.Redis, base.Redis)
	assert.Equal(t, sample.Shared.Seafile, base.Seafile)
	assert.Equal(t, sample.Shared.Backup, base.Backup)
	assert.Equal(t, sample.Shared.Subdomains, base.Subdomains)
	assert.Equal(t, sample.Shared.Timezone, base.Timezone)
}

// TestAnswersSeedFromBuiltInDefaults drives the same prefill path the
// wizard uses when there is no project.yaml: repo pins present, personal
// fields empty so their prompts demand real answers.
func TestAnswersSeedFromBuiltInDefaults(t *testing.T) {
	a := NewAnswers(&config.Project{Shared: DefaultBase()})

	assert.Equal(t, HostingHomelab, a.Hosting) // no envs hint at anything else
	assert.Empty(t, a.Sources)                 // nothing to reuse or base on
	assert.Equal(t, "", a.Source)
	assert.Equal(t, "", a.ProjectSlug) // generated from the name after its prompt
	assert.Equal(t, "", a.ProjectName) // the user names their own cloud — no product branding suggested
	assert.Equal(t, config.DefaultTimezone, a.Timezone)
	assert.True(t, a.StandardHostnames)
	assert.Len(t, a.Subdomains, len(canonicalServices))

	a.ProjectSlug = "newcloud"
	a.Domain = "cloud.test"
	a.Users[0] = UserAnswer{ID: "mom", Name: "Mom", Admin: true}
	a.UserCount = 1
	require.NoError(t, a.ToSpec(DefaultBase()).Validate())

	spec := a.ToSpec(DefaultBase())
	assert.Equal(t, DefaultBase(), spec.Base)
}

// TestLoadExistingOrDefaultsBranches covers the three starting states
// through the injected seam alone — no filesystem involved.
func TestLoadExistingOrDefaultsBranches(t *testing.T) {
	paths := project.At(t.TempDir())
	edited := &config.Project{Shared: config.Shared{Branding: config.Branding{ProjectSlug: "user-edited"}}}

	cases := []struct {
		name    string
		canned  func() (*config.Project, error)
		want    *config.Project
		wantErr string
	}{
		{
			name:   "missing file seeds built-in defaults",
			canned: func() (*config.Project, error) { return nil, fmt.Errorf("failed to read: %w", os.ErrNotExist) },
			want:   &config.Project{Shared: DefaultBase()},
		},
		{
			name:   "existing file passes through untouched",
			canned: func() (*config.Project, error) { return edited, nil },
			want:   edited,
		},
		{
			name: "corrupt file is a hard error, never re-seeded",
			canned: func() (*config.Project, error) {
				return nil, errors.New("yaml: line 3: found character that cannot start any token")
			},
			wantErr: "is not readable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeLoader{canned: []func() (*config.Project, error){tc.canned}}
			got, err := loadExistingOrDefaults(fake, paths)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, []string{paths.ProjectFile}, fake.calls, "loader must be consulted exactly once")
		})
	}
}

// TestLoadExistingOrDefaultsRealFiles is the integration counterpart: the
// three starting states against real files, proving config.Manager's error
// wrapping keeps errors.Is(err, os.ErrNotExist) honest for the seed branch.
func TestLoadExistingOrDefaultsRealFiles(t *testing.T) {
	t.Run("missing file seeds defaults", func(t *testing.T) {
		paths := project.At(t.TempDir())
		got, err := loadExistingOrDefaults(&config.Manager{}, paths)
		require.NoError(t, err)
		assert.Equal(t, DefaultBase(), got.Shared)
		assert.Empty(t, got.Environments)
	})

	t.Run("existing file is the source of truth", func(t *testing.T) {
		paths := repoSample(t)
		got, err := loadExistingOrDefaults(&config.Manager{}, paths)
		require.NoError(t, err)
		assert.Equal(t, "familycloud", got.Shared.Branding.ProjectSlug)
		assert.Contains(t, got.Environments, "prod")
	})

	t.Run("corrupt file is a hard error", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, project.MarkerRelPath), []byte("\tnot: [yaml"), 0o644))
		_, err := loadExistingOrDefaults(&config.Manager{}, project.At(root))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is not readable")
	})
}
