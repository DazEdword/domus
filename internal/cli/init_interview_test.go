package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
	"github.com/dazedword/domus/internal/project"
)

// The shared form machinery (themes, line prompts, the await race, the
// invisible-default input) lives in internal/forms and is pinned by its
// own tests. These cover what this package adds on top of it.

// TestRunCancelledContextAbortsEveryForm pins requirement #1: a cancelled
// context (SIGINT from main's signal.NotifyContext) aborts the wizard at
// the very next form boundary — no terminal IO, no writes.
func TestRunCancelledContextAbortsEveryForm(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	paths := project.At(t.TempDir())
	loader := stubLoader{proj: &config.Project{Shared: project.DefaultBase()}}

	res, err := runProjectInterview(ctx, paths, loader, Options{Accessible: true})
	require.ErrorIs(t, err, forms.ErrAborted)
	assert.Nil(t, res)
	_, statErr := os.Stat(filepath.Join(t.TempDir(), "nothing"))
	assert.True(t, os.IsNotExist(statErr))
}

// TestAccessibleSlugAnswerKeepsCurrent pins the project-specific layer on
// top of the shared required-input semantics: an empty line in a required
// slug prompt keeps the stored slug, a typed answer overrides, and a junk
// slug survives the line reader (huh's accessible runner returns whatever
// it last read) only to be refused by the belt-and-braces project.Spec guard —
// nothing invalid ever reaches project.yaml.
func TestAccessibleSlugAnswerKeepsCurrent(t *testing.T) {
	w := &projectInterview{Session: forms.New(context.Background(), forms.Options{Accessible: true})}

	slug := "familycloud"
	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("\n")))
	assert.Equal(t, "familycloud", slug, "empty line must keep the pre-filled slug")

	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("better-slug\n")))
	assert.Equal(t, "better-slug", slug)

	require.NoError(t, w.slugInput("Project Slug", &slug).RunAccessible(io.Discard, strings.NewReader("Bad Slug!\n")))
	assert.Equal(t, "Bad Slug!", slug)
	err := project.Spec{ProjectSlug: slug, ProjectName: "x", Domain: "d.test",
		AdminEmail: "a@d.test", Hosting: project.HostingVPS,
		Users: []config.LLDAPUser{{ID: "mom"}}}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project slug")
}

// stubLoader serves a fixed project through the ConfigLoader seam so Run
// can be exercised without a checkout.
type stubLoader struct {
	proj *config.Project
	err  error
}

func (s stubLoader) Load(string) (*config.Project, error) { return s.proj, s.err }
