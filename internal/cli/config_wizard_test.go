package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dazedword/domus/internal/config"
	"github.com/dazedword/domus/internal/forms"
)

// The real store is deliberate here: the wizard's contract is that it
// writes (and refuses to write) the very file the config package renders.

// configTestPath is the config file the wizard writes in a temp home.
func configTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "config.yaml")
}

// runConfigAccessible drives the whole wizard through line prompts with
// scripted answers (one line per field, blanks keep the pre-filled value),
// which is how the flow is exercised without a TTY.
func runConfigAccessible(t *testing.T, path, script string) (*configWizardResult, error) {
	t.Helper()

	return runConfigWizard(context.Background(), config.NewStore(), path, forms.Options{
		Accessible: true,
		Input:      strings.NewReader(script),
		Output:     io.Discard,
	})
}

func TestConfigWizardWithoutFileWritesDocumentedDefaults(t *testing.T) {
	path := configTestPath(t)

	// Blank answers all the way: every prompt keeps the built-in default
	// it was pre-filled with, and the review is accepted with y.
	res, err := runConfigAccessible(t, path, "\n\n\ny\n")
	require.NoError(t, err)
	assert.Equal(t, path, res.Path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "env: dev")
	assert.Contains(t, content, "theme: auto")
	assert.Contains(t, content, "plain: false")
	assert.NotContains(t, content, "projects:",
		"workspace memory is not the config wizard's business")
	assert.Contains(t, content, "# Fallback environment for checkouts",
		"the wizard writes the same self-documenting file as config init")
	require.NoError(t, config.NewStore().Validate(path))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.EqualValues(t, 0o600, info.Mode().Perm())
}

func TestConfigWizardKeepsStoredValuesOnBlankAnswers(t *testing.T) {
	store := config.NewStore()
	path := configTestPath(t)
	require.NoError(t, store.Write(path, config.Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}))

	// CLI defaults group: env blank (keep prod), theme "1" (light), plain
	// blank (keep true). Review: y.
	_, err := runConfigAccessible(t, path, "\n1\n\ny\n")
	require.NoError(t, err)

	cfg, err := store.Read(path)
	require.NoError(t, err)
	assert.Equal(t, "prod", cfg.Env, "a blank line must keep the stored value")
	assert.Equal(t, "light", cfg.Theme)
	assert.Equal(t, true, cfg.Plain)
}

func TestConfigWizardDeclineWritesNothing(t *testing.T) {
	store := config.NewStore()
	path := configTestPath(t)
	require.NoError(t, store.Write(path, config.Config{Env: "prod", Theme: "dark"}))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	_, err = runConfigAccessible(t, path, "\n\n\nn\n")
	require.ErrorIs(t, err, forms.ErrAborted)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "declining the review must leave the file untouched")
}

func TestConfigWizardCancelledContextAbortsBeforeAnyForm(t *testing.T) {
	path := configTestPath(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := runConfigWizard(ctx, config.NewStore(), path, forms.Options{Accessible: true, Output: io.Discard})
	require.ErrorIs(t, err, forms.ErrAborted)
	assert.Nil(t, res)
	assert.NoFileExists(t, path)
}

func TestConfigSummaryCoversEveryKey(t *testing.T) {
	cfg := config.Config{
		Env:   "prod",
		Theme: "dark",
		Plain: true,
	}
	got := configSummary(cfg, true, "/x/config.yaml")
	assert.Contains(t, got, "based on:   the existing config.yaml")
	// The reflection contract, same shape as the help test: whatever
	// fields the struct grows, the review already shows them with their
	// values. Padding is the summary loop's business, so the value is
	// matched loosely after its key.
	v := reflect.ValueOf(cfg)
	for _, f := range config.Schema() {
		assert.Regexp(t, f.Key+":\\s+"+regexp.QuoteMeta(fmt.Sprint(v.FieldByName(f.Name))), got)
	}
	assert.Contains(t, got, "workspaces.yaml",
		"the review points at the file the wizard deliberately does not own")

	fresh := configSummary(config.Defaults(), false, "/x/config.yaml")
	assert.Contains(t, fresh, "built-in defaults (no config file)")
}
