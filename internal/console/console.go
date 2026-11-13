// Package console defines the presentation-agnostic output contract shared
// by the internal services (deploy, secrets, provision, render, backup).
//
// Services never import a presenter (internal/ui, web, CI): they emit
// progress events through the Progress interface, wire subprocess IO through
// Streams, and return typed results. Confirmation ceremonies belong to the
// calling edge — like gh's command layer gating api calls — so services take
// no approval parameters and own no risk types. ui.Renderer satisfies
// Progress, so the CLI can pass its renderer directly; Recorder gives
// services (and tests) a plain line-capture presenter.
package console

import (
	"io"
	"os"
	"strings"
)

// Progress receives the user-facing event stream of a service operation.
// Implementations decorate the plain text (terminal styling, JSON lines,
// SSE frames); services pass semantic sentences and nothing else.
type Progress interface {
	Step(text string)
	Success(text string)
	Warn(text string)
	Note(text string)
	Blank()
}

// Nop discards every event. It is the safe default for callers that do not
// care about progress output (programmatic use, tests).
var Nop Progress = nopProgress{}

type nopProgress struct{}

func (nopProgress) Step(string)    {}
func (nopProgress) Success(string) {}
func (nopProgress) Warn(string)    {}
func (nopProgress) Note(string)    {}
func (nopProgress) Blank()         {}

// Recorder is a Progress implementation that captures events as plain,
// prefixed lines — the same shape the terminal plain renderer produces, which
// makes it usable as a log-style presenter in production and as an assertion
// target in service tests.
type Recorder struct {
	Lines []string
}

func (r *Recorder) record(line string) { r.Lines = append(r.Lines, line) }

// Step records a "==> text" line.
func (r *Recorder) Step(text string) { r.record("==> " + text) }

// Success records an "OK: text" line.
func (r *Recorder) Success(text string) { r.record("OK: " + text) }

// Warn records a "WARN: text" line.
func (r *Recorder) Warn(text string) { r.record("WARN: " + text) }

// Note records text verbatim.
func (r *Recorder) Note(text string) { r.record(text) }

// Blank records an empty line.
func (r *Recorder) Blank() { r.record("") }

// Output joins all recorded lines with newlines (no trailing newline).
func (r *Recorder) Output() string {
	return strings.Join(r.Lines, "\n")
}

// Streams wires the IO of long-running or interactive subprocesses. A nil
// field falls back to the corresponding process stream, so the zero value is
// usable for standalone callers while the CLI injects its own in/out.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// In returns the stdin stream, defaulting to os.Stdin.
func (s Streams) In() io.Reader {
	if s.Stdin != nil {
		return s.Stdin
	}
	return os.Stdin
}

// Out returns the stdout stream, defaulting to os.Stdout.
func (s Streams) Out() io.Writer {
	if s.Stdout != nil {
		return s.Stdout
	}
	return os.Stdout
}

// Err returns the stderr stream, defaulting to os.Stderr.
func (s Streams) Err() io.Writer {
	if s.Stderr != nil {
		return s.Stderr
	}
	return os.Stderr
}
