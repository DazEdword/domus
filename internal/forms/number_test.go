package forms

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNumberKeepsOnBlankAndReasksOnJunk(t *testing.T) {
	s := New(context.Background(), Options{Accessible: true})
	v := 2

	var out bytes.Buffer
	require.NoError(t, s.Number("count?", "the screens follow it", &v, 12).
		RunAccessible(&out, strings.NewReader("junk\n20\n7\n")))
	assert.Equal(t, 7, v, "junk and out-of-range re-prompt, a real number lands")
	prompted := out.String()
	assert.Contains(t, prompted, "count? [2]\nthe screens follow it",
		"the title carries the kept value and the styled description")
	assert.Contains(t, prompted, "Invalid: must be a number between 1 and 12")

	require.NoError(t, s.Number("count?", "", &v, 12).
		RunAccessible(&bytes.Buffer{}, strings.NewReader("\n")))
	assert.Equal(t, 7, v, "blank Enter keeps the current value")

	require.NoError(t, s.Number("count?", "", &v, 12).
		RunAccessible(&bytes.Buffer{}, strings.NewReader("")))
	assert.Equal(t, 7, v, "EOF keeps the current value")
}
