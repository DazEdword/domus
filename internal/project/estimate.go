package project

import (
	"fmt"
	"slices"
	"strings"

	"github.com/docker/go-units"

	"github.com/dazedword/domus/internal/config"
)

// RAMEstimate is the summed compose memory caps for a services selection.

type RAMEstimate struct {
	TotalMB int64
	ByEntry map[string]int64 // entry id -> MB
	Tier    int
}

// EstimateRAM prices active catalog containers at the tier's caps.
func EstimateRAM(services map[string]bool, tier int, restic bool) RAMEstimate {
	caps := resources(tier, services)
	est := RAMEstimate{Tier: tier, ByEntry: map[string]int64{}}
	price := func(name string) int64 {
		res, ok := caps[name]
		if !ok || res == nil {
			return 0
		}
		n, err := units.RAMInBytes(strings.TrimSpace(res.Memory))
		if err != nil {
			return 0
		}
		return n / (1 << 20)
	}
	ids := ActiveServices(services)
	for _, id := range ids {
		entry, ok := EntryByID(id)
		if !ok {
			continue
		}
		var mb int64
		for _, container := range entry.Containers {
			mb += price(container)
		}
		if mb > 0 {
			est.ByEntry[id] = mb
			est.TotalMB += mb
		}
	}
	if restic {
		if mb := price("restic-scheduler"); mb > 0 {
			est.ByEntry["restic"] = mb
			est.TotalMB += mb
		}
	}
	return est
}

// String renders the estimate headline, for example "≈ 8.4G".
func (e RAMEstimate) String() string {
	if e.TotalMB >= 1024 {
		return fmt.Sprintf("≈ %.1fG", float64(e.TotalMB)/1024)
	}
	return fmt.Sprintf("≈ %dM", e.TotalMB)
}

// TierName labels the resource tier.
func (e RAMEstimate) TierName() string {
	return tierName(e.Tier)
}

// tierForUsers maps household size to a resource tier.
// TODO how accurate is this? take better measurements of real-world usage and adjust the thresholds accordingly
func tierForUsers(users int) int {
	switch {
	case users <= 2:
		return 0
	case users <= 6:
		return 1
	default:
		return 2
	}
}

func tierName(tier int) string {
	switch tier {
	case 0:
		return "small"
	case 1:
		return "medium"
	}
	return "large"
}

// RAM projects the current answers' selection, tier, and restic state.
func (a *Answers) RAM() RAMEstimate {
	a.Normalize()
	return EstimateRAM(a.Selection(), a.tier(), a.ResticRepository != "")
}

func (a *Answers) tier() int {
	return tierForUsers(a.VisibleUserCount())
}

// memorySummary renders the review's sizing line.
func (a *Answers) memorySummary() string {
	est := a.RAM()
	return fmt.Sprintf("%s at %s tier (caps, %s)", est, est.TierName(), a.servicesSummary())
}

// EnabledAppIDs lists enabled apps in catalog order.
func (a *Answers) EnabledAppIDs() []string {
	a.Normalize()
	var out []string
	for _, c := range a.Services {
		if c.On {
			out = append(out, c.ID)
		}
	}
	return out
}

// DisabledSubdomainKeys returns hostname keys owned by disabled apps.
func (a *Answers) DisabledSubdomainKeys() []string {
	a.Normalize()
	var out []string
	for _, c := range a.Services {
		if !c.On {
			out = append(out, config.ServiceSubdomains(c.ID)...)
		}
	}
	slices.Sort(out)
	return out
}

// SubdomainPromptHidden reports whether a hostname prompt belongs to a disabled app.
func (a *Answers) SubdomainPromptHidden(key string) bool {
	for _, disabled := range a.DisabledSubdomainKeys() {
		if disabled == key {
			return true
		}
	}
	return false
}
