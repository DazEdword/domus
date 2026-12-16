package backup

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func FuzzParseSnapshotsJSON(f *testing.F) {
	seeds := []string{
		"",
		"[]",
		`[{"id":"abc1234567890","time":"2026-12-16T10:00:00.123456789Z","hostname":"cloud","paths":["/opt"],"size":"10"}]`,
		`[{"id":"x","time":"garbage"},{"id":"y","time":"2026-01-01T00:00:00+02:00"}]`,
		`[{"id":"a","time":"2026-01-01T00:00:00Z"},{"id":"bb","time":"2026-06-01T00:00:00+09:00"}]`,
		`{"not":"an array"}`,
		"[",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, output string) {
		snaps, err := parseSnapshotsJSON(output)
		if err != nil || len(snaps) == 0 {
			return // latestSnapshot indexes; callers guard the empty case
		}

		latest, err := latestSnapshot(snaps)
		if err != nil {
			return // unparseable times surface as errors, never a panic
		}
		latestTime, err := latest.Timestamp()
		require.NoError(t, err)

		for _, s := range snaps {
			ts, err := s.Timestamp()
			if !assert.NoError(t, err) {
				continue
			}
			assert.False(t, ts.After(latestTime), "latest must not lose to any snapshot")
		}
		_ = latest.ShortID()
	})
}
