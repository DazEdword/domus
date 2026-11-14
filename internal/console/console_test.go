package console

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRecorderFormatsPlainLines(t *testing.T) {
	rec := &Recorder{}
	rec.Step("Deploying dev Environment")
	rec.Success("Services started")
	rec.Warn("Protected environment: prod")
	rec.Note("  Operation: deploy up")
	rec.Blank()

	assert.Equal(t, []string{
		"==> Deploying dev Environment",
		"OK: Services started",
		"WARN: Protected environment: prod",
		"  Operation: deploy up",
		"",
	}, rec.Lines)
	assert.Contains(t, rec.Output(), "==> Deploying dev Environment\nOK: Services started")
}

func TestNopSwallowsAllEvents(t *testing.T) {
	Nop.Step("a")
	Nop.Success("b")
	Nop.Warn("c")
	Nop.Note("d")
	Nop.Blank()
}

func TestStreamsFallBackToProcessStreams(t *testing.T) {
	var s Streams
	assert.Equal(t, io.Reader(os.Stdin), s.In())
	assert.Equal(t, io.Writer(os.Stdout), s.Out())
	assert.Equal(t, io.Writer(os.Stderr), s.Err())

	buf := &bytes.Buffer{}
	s = Streams{Stdout: buf}
	assert.Equal(t, io.Writer(buf), s.Out())
}
