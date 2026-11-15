package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// syncBuf lets the test read while the animation goroutine writes.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func dotFramesIn(s string) []string {
	var seen []string
	for _, f := range spinner.Dot.Frames {
		if strings.Contains(s, f) {
			seen = append(seen, f)
		}
	}
	return seen
}

func TestSpinRendersCharmDotAndClears(t *testing.T) {
	var out syncBuf
	stop := Spin(&out, "Deriving onboarding state…")

	require.Eventually(t, func() bool {
		return len(dotFramesIn(out.String())) >= 2
	}, time.Second, 10*time.Millisecond, "the bubbles model advances on our ticks")

	stop()
	got := out.String()
	assert.Contains(t, got, "Deriving onboarding state")
	assert.True(t, strings.HasSuffix(got, "\r\033[2K"), "stop leaves no residue")

	stop() // safe to call twice
}

func TestSpinWithoutStreamOrText(t *testing.T) {
	Spin(nil, "text")()
	var out syncBuf
	Spin(&out, "")()
	assert.Empty(t, out.String())
}
