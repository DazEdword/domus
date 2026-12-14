package deploy

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/dazedword/domus/internal/config"
)

// Resource preflight: before a deploy starts, compare the environment's
// declared memory limits against the target host's actual RAM+swap. A
// bootstrap that outgrows the host does not fail cleanly — postgres gets
// OOM-killed mid-migration, dependent services restart-loop, and the
// partial state damages the databases. This gate names the mismatch while
// it is still advice, not forensics.

// HostMemory is the deployment target's memory facts, in MB (1024-based).
type HostMemory struct {
	TotalMB int64
	SwapMB  int64
}

// Usable is what the stack may consume: RAM plus swap. Swap-covered hosts
// churn slower but converge; zero-swap hosts OOM at the limit.
func (h HostMemory) Usable() int64 { return h.TotalMB + h.SwapMB }

// meminfoPath is a var so tests can point the local probe at a fixture.
var meminfoPath = "/proc/meminfo"

// HostMemory probes the environment's target machine (over ssh for remote
// environments, /proc/meminfo locally). An error means NO verdict — callers
// must treat it as unknown, never as a pass or a failure of the host.
func (s *Service) HostMemory(ctx context.Context, envName string) (HostMemory, error) {
	cfg, err := s.ConfigFor(envName)
	if err != nil {
		return HostMemory{}, err
	}
	if s.useRemote(cfg) {
		out, err := s.Remote.Output(ctx, s.target(cfg), "cat /proc/meminfo")
		if err != nil {
			return HostMemory{}, fmt.Errorf("reading /proc/meminfo on %s: %w", cfg.RemoteHost, err)
		}
		return parseMeminfo(out)
	}
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return HostMemory{}, err
	}
	return parseMeminfo(string(raw))
}

// parseMeminfo reads MemTotal/SwapTotal (kB) out of /proc/meminfo text.
func parseMeminfo(text string) (HostMemory, error) {
	var mem HostMemory
	found := 0
	for _, line := range strings.Split(text, "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if key != "MemTotal" && key != "SwapTotal" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return HostMemory{}, fmt.Errorf("/proc/meminfo %s: unreadable value %q", key, fields[0])
		}
		if key == "MemTotal" {
			mem.TotalMB = kb / 1024
		} else {
			mem.SwapMB = kb / 1024
		}
		found++
	}
	if found < 1 {
		return HostMemory{}, fmt.Errorf("/proc/meminfo answered without a MemTotal line")
	}
	return mem, nil
}

// parseMemoryMB converts a compose memory limit ("640M", "1G", "1536m") to
// MB. A bare number is bytes, matching docker compose's own unit rules.
// ok is false for anything unparseable, so a malformed manifest degrades to
// "not counted" rather than blocking a deploy on a typo.
func parseMemoryMB(value string) (int64, bool) {
	v := strings.TrimSpace(strings.ToLower(value))
	if v == "" {
		return 0, false
	}
	// Docker compose writes units as b/k/m/g with an optional trailing b
	// ("256mb", "1g"). Peel the b first so both spellings land here.
	v = strings.TrimSuffix(v, "b")
	if v == "" {
		return 0, false
	}
	mult := int64(1)
	switch v[len(v)-1] {
	case 'k':
		v, mult = v[:len(v)-1], 1<<10
	case 'm':
		v, mult = v[:len(v)-1], 1<<20
	case 'g':
		v, mult = v[:len(v)-1], 1<<30
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n * mult / (1 << 20), true
}

// bootstrapPair names the two services that MUST coexist for a first
// bootstrap to finish: immich's migrations run inside the postgres cgroup's
// work area while the immich server itself is up. If this pair alone cannot
// fit in RAM+swap, no amount of tuning elsewhere saves the deploy — the
// failure is guaranteed, so the gate is hard.
var bootstrapPair = []string{"postgres", "immich-server"}

// oversubscribedRatio is the soft floor: when RAM+swap falls below 60% of
// the summed service caps, the concurrent bootstrap spikes (immich
// migrations, ML model downloads, seafile autoinit, affine's migration
// job — all one-shot peaks that never happen together in steady state)
// collide. 60% is where the 3.7G demo box churned versus converged, i.e.
// an empirical band, not a law; it therefore warns and never blocks.
const oversubscribedRatio = 3 // of 5

// immichMinimumMB is Immich's documented machine minimum (6GB RAM) for a
// smooth experience. domus runs a shared family stack, not a dedicated
// photo server, so this is stated as advice with the vendor's own escape
// hatch (machine learning off), never as a gate.
const immichMinimumMB = 6144

// AssessResourceFit grades cfg's memory limits against the probed host.
// fatal is non-nil only for the guaranteed-OOM case (the bootstrap pair
// alone does not fit); warnings name the risky-but-runnable states.
// Callers invoke this only with a real HostMemory verdict.
func AssessResourceFit(cfg *config.Deployment, mem HostMemory) (warnings []string, fatal error) {
	if cfg == nil || len(cfg.Compose.Resources) == 0 || mem.Usable() <= 0 {
		return nil, nil // nothing declared, nothing measured: no opinion
	}
	var capsTotal int64
	pairTotal, pairKnown := int64(0), 0
	immichPresent := false
	for service, res := range cfg.Compose.Resources {
		if res == nil {
			continue
		}
		if service == "immich-server" {
			immichPresent = true
		}
		mb, ok := parseMemoryMB(res.Memory)
		if !ok {
			continue
		}
		capsTotal += mb
		for _, p := range bootstrapPair {
			if service == p {
				pairTotal += mb
				pairKnown++
			}
		}
	}
	if pairKnown == len(bootstrapPair) && pairTotal > mem.Usable() {
		return nil, fmt.Errorf(
			"resource preflight: %s together need %dMB of the %dMB this host has (%dMB RAM + %dMB swap) — the first bootstrap OOM-kills postgres mid-migration before any app converges. Raise the host's memory or lower these caps in project.yaml's compose.resources",
			strings.Join(bootstrapPair, " + "), pairTotal, mem.Usable(), mem.TotalMB, mem.SwapMB)
	}
	if capsTotal == 0 {
		return warningsFor(immichPresent, mem), nil
	}
	if capsTotal*oversubscribedRatio/5 > mem.Usable() {
		warnings = append(warnings, fmt.Sprintf(
			"resource preflight: this environment's service caps total %dMB but the host has %dMB RAM + %dMB swap — concurrent bootstrap spikes (immich migrations, ML downloads, seafile init) can OOM-kill services. Adding ~%dMB of swap, or shrinking unused services' caps in project.yaml, removes the risk",
			capsTotal, mem.TotalMB, mem.SwapMB, capsTotal*oversubscribedRatio/5-mem.Usable()))
	}
	return append(warnings, warningsFor(immichPresent, mem)...), nil
}

// warningsFor carries the host-size advice that does not depend on the cap
// math: Immich's documented 6GB machine minimum, with the vendor's own
// sub-6GB posture (machine learning off) as the named remedy. Advisory
// only — a shared family box below it is a trade, not a misconfiguration.
func warningsFor(immichPresent bool, mem HostMemory) []string {
	if !immichPresent || mem.Usable() >= immichMinimumMB || mem.Usable() <= 0 {
		return nil
	}
	return []string{fmt.Sprintf(
		"resource preflight: this host has %dMB RAM + %dMB swap — Immich documents a 6GB machine minimum for a smooth experience. Below it, turn off its heavy mode (immich_machine_learning: false in project.yaml) or expect restart churn on ingest-heavy days",
		mem.TotalMB, mem.SwapMB)}
}
