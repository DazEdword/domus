package ui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var walkChoices = []Choice{
	{Key: "y", Default: true},
	{Key: "n"},
	{Key: "s"},
}

func TestChoosePlainAnswers(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantKey string
	}{
		{"explicit yes", "y\n", "y"},
		{"case-insensitive", "N\n", "n"},
		{"enter takes the default", "\n", "y"},
		{"garbage is re-asked, never guessed", "x\ns\n", "s"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := NewPlain(&out, strings.NewReader(tc.in))
			c, err := r.Choose("Continue?", walkChoices...)
			require.NoError(t, err)
			assert.Equal(t, tc.wantKey, c.Key)
			if tc.name == "garbage is re-asked, never guessed" {
				assert.Contains(t, out.String(), "Unrecognised answer")
			}
		})
	}
}

func TestChooseNoInputIsErrNoInput(t *testing.T) {
	var out bytes.Buffer
	_, err := NewPlain(&out, strings.NewReader("")).Choose("Continue?", walkChoices...)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoInput), "EOF must read as absence of input, not as a decline")
}

func TestChooseInterruptedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out bytes.Buffer
	r := NewPlain(&out, strings.NewReader("y\n"))
	r.(Interruptible).WithContext(ctx)

	_, err := r.Choose("Continue?", walkChoices...)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInterrupted))
}

func TestChooseBracketCapsTheDefault(t *testing.T) {
	var out bytes.Buffer
	r := NewPlain(&out, strings.NewReader("\n"))
	_, err := r.Choose("Continue?", walkChoices...)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "[Y/n/s]", "the Enter answer is visually the default")
}

func TestChooseStyledSameSemantics(t *testing.T) {
	var out bytes.Buffer
	r := NewStyledWithStyles(&out, strings.NewReader("n\n"), StylesFor("light"))
	c, err := r.Choose("Continue?", walkChoices...)
	require.NoError(t, err)
	assert.Equal(t, "n", c.Key)
	assert.Contains(t, out.String(), "Continue?")
}
