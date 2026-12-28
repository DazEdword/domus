package deploy

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/docker/go-units"

	"github.com/dazedword/domus/internal/config"
)

// HostMemory is the target's memory facts in MB (1024-based).
type HostMemory struct {
	TotalMB int64
	SwapMB  int64
}

// Usable is RAM plus swap.
func (h HostMemory) Usable() int64 { return h.TotalMB + h.SwapMB }

// meminfoPath is a test seam.
var meminfoPath = "/proc/meminfo"

// LocalMemory probes the local machine's RAM and swap.
func LocalMemory() (HostMemory, error) {
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return HostMemory{}, err
	}
	return parseMeminfo(string(raw))
}

// HostMemory probes the environment's target machine; errors mean unknown.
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
	return LocalMemory()
}

// parseMeminfo reads MemTotal and SwapTotal from /proc/meminfo text.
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

func parseMemoryMB(value string) (int64, bool) {
	n, err := units.RAMInBytes(strings.TrimSpace(value))
	if err != nil {
		return 0, false
	}
	return n / (1 << 20), true
}

// bootstrapPair must coexist for a first bootstrap to finish.
var bootstrapPair = []string{"postgres", "immich-server"}

// oversubscribedRatio warns when RAM+swap falls below 3/5 of summed caps.
const oversubscribedRatio = 3 // of 5

// immichMinimumMB is Immich's documented 6GB machine minimum (advisory).
const immichMinimumMB = 6144

// AssessResourceFit grades memory limits against the host; fatal is guaranteed OOM.
func AssessResourceFit(cfg *config.Deployment, mem HostMemory) (warnings []string, fatal error) {
	if cfg == nil || len(cfg.Compose.Resources) == 0 || mem.Usable() <= 0 {
		return nil, nil
	}
	photosEnabled := cfg.Enabled(config.ServicePhotos)
	var capsTotal int64
	pairTotal, pairKnown := int64(0), 0
	immichPresent := false
	for service, res := range cfg.Compose.Resources {
		if res == nil {
			continue
		}
		// Ignore stale immich caps while photos is off.
		if !photosEnabled && (service == "immich-server" || service == "immich-machine-learning") {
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
	if photosEnabled && pairKnown == len(bootstrapPair) && pairTotal > mem.Usable() {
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

// warningsFor returns host-size advice independent of cap math.
func warningsFor(immichPresent bool, mem HostMemory) []string {
	if !immichPresent || mem.Usable() >= immichMinimumMB || mem.Usable() <= 0 {
		return nil
	}
	return []string{fmt.Sprintf(
		"resource preflight: this host has %dMB RAM + %dMB swap — Immich documents a 6GB machine minimum for a smooth experience. Below it, turn off its heavy mode (immich_machine_learning: false in project.yaml) or expect restart churn on ingest-heavy days",
		mem.TotalMB, mem.SwapMB)}
}
