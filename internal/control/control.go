// Package control is the control node preparation domain
package control

import (
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"

	"github.com/dazedword/domus/internal/command"
)

// Status is one row's verdict.
type Status uint8

const (
	// Ready: present and matching the pin/floor.
	Ready Status = iota
	// Notice: present but divergent — a warning, never a failure.
	Notice
	// Missing: required and absent.
	Missing
	// Blocked: not probed because a prerequisite row failed.
	Blocked
)

func (s Status) String() string {
	switch s {
	case Ready:
		return "ok"
	case Notice:
		return "warn"
	case Missing:
		return "missing"
	}
	return "blocked"
}

// IsError reports the verdict that fails `domus control check`'s exit code.
func (s Status) IsError() bool { return s == Missing || s == Blocked }

// Row is one tool's picture: what the manifest requests, what this machine
// answers, and the command or URL that closes the gap.
type Row struct {
	Tool      string // display name: sops, age, ansible-core, git, rsync, mise
	Status    Status
	Requested string // pin ("3.13.3") or floor ("≥2.30")
	Found     string // resolved version, or "" when absent
	Source    string // "mise" | "system" | "native" | "pipx" | ""
	Detail    string // one honest line on WHY the status is what it is
	Hint      string // copy-pasteable completing command or URL
}

// Report is a full control-node verdict in display order.
type Report struct {
	Rows []Row
}

// HasErrors reports whether any row is an error verdict (exit code 1).
func (rep Report) HasErrors() bool {
	for _, r := range rep.Rows {
		if r.Status.IsError() {
			return true
		}
	}
	return false
}

// Counts tallies rows per status, for summaries and the onboard row.
func (rep Report) Counts() map[Status]int {
	m := map[Status]int{}
	for _, r := range rep.Rows {
		m[r.Status]++
	}
	return m
}

// Executor is the subprocess seam control needs: captured output for
// probes and mise metadata reads, streamed IO for installs (mise's
// progress bars and sudo prompts belong to the terminal).
type Executor interface {
	RunWithOutput(ctx context.Context, name string, args ...string) (string, error)
	RunStream(ctx context.Context, opts command.StreamOptions, name string, args ...string) error
}

// Service computes control-node state for one project root. Every external
// touchpoint is a field so tests drive the verdict tables without a host.
type Service struct {
	// Root is the domus project root: its mise.toml is the requested state.
	Root string

	Exec     Executor
	LookPath func(string) (string, error)
	Getenv   func(string) string
	GOOS     string
	ReadFile func(string) ([]byte, error)
	// Stdout receives streamed subprocess IO (mise install progress).
	Stdout io.Writer
	Stdin  io.Reader
	// Confirm asks before anything runs that mutates the machine (package
	// installs, uninstalls). nil means "no human available": mutations are
	// declined and the commands printed instead.
	Confirm func(prompt string) (bool, error)
}

// NewService wires the production host seams for one project root.
func NewService(root string) *Service {
	return &Service{
		Root:     root,
		Exec:     &command.Manager{Dir: root},
		LookPath: exec.LookPath,
		Getenv:   os.Getenv,
		GOOS:     runtime.GOOS,
		ReadFile: os.ReadFile,
		Stdout:   os.Stdout,
		Stdin:    os.Stdin,
	}
}

func (s *Service) confirm(prompt string) bool {
	if s.Confirm == nil {
		return false
	}
	ok, err := s.Confirm(prompt)
	return err == nil && ok
}

func (s *Service) stdout() io.Writer {
	if s.Stdout != nil {
		return s.Stdout
	}
	return io.Discard
}

func (s *Service) stderr() io.Writer { return s.stdout() }
