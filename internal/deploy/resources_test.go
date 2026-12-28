package deploy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dazedword/domus/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMeminfo(t *testing.T) {
	mem, err := parseMeminfo(`MemTotal:        3882564 kB
MemFree:         2616320 kB
SwapTotal:             0 kB
`)
	require.NoError(t, err)
	assert.Equal(t, int64(3791), mem.TotalMB)
	assert.Equal(t, int64(0), mem.SwapMB)

	t.Run("missing swap line is zero swap, not a fault", func(t *testing.T) {
		mem, err := parseMeminfo("MemTotal: 16465408 kB\n")
		require.NoError(t, err)
		assert.Equal(t, int64(16079), mem.TotalMB)
		assert.Equal(t, int64(0), mem.SwapMB)
	})

	t.Run("no MemTotal is no verdict", func(t *testing.T) {
		_, err := parseMeminfo("MemFree: 123 kB\n")
		require.Error(t, err)
	})
}

func TestParseMemoryMB(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"640M", 640, true},
		{"1G", 1024, true},
		{"1536m", 1536, true},
		{"256mb", 256, true},
		{"1048576", 1, true}, // bare bytes
		{"1k", 0, true},      // truncates below 1MB
		{"", 0, false},
		{"big", 0, false},
		{"-1G", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseMemoryMB(tc.in)
		assert.Equalf(t, tc.ok, ok, "parse %q", tc.in)
		if ok {
			assert.Equalf(t, tc.want, got, "parse %q", tc.in)
		}
	}
}

// fitCfg builds a deployment with only compose resource limits.
func fitCfg(limits map[string]string) *config.Deployment {
	res := make(map[string]*config.ServiceResource, len(limits))
	for svc, mem := range limits {
		m := mem
		res[svc] = &config.ServiceResource{Memory: m}
	}
	return &config.Deployment{Compose: config.ComposeConfig{Resources: res}}
}

func TestAssessResourceFit(t *testing.T) {
	demoStack := map[string]string{ // small tier, full limitCatalog
		"postgres": "1536M", "immich-server": "2G", "immich-machine-learning": "1G",
		"seafile": "1G", "seafile-db": "256M", "authelia": "256M", "caddy": "128M",
		"lldap": "128M", "radicale": "64M", "valkey": "64M", "affine": "1G",
		"affine-migration": "512M", "firefly-app": "512M", "firefly-cron": "64M",
		"restic-scheduler": "256M",
	}

	t.Run("nothing declared or nothing measured gives no opinion", func(t *testing.T) {
		w, f := AssessResourceFit(nil, HostMemory{TotalMB: 4096})
		assert.Empty(t, w)
		require.NoError(t, f)
		w, f = AssessResourceFit(fitCfg(nil), HostMemory{TotalMB: 4096})
		assert.Empty(t, w)
		require.NoError(t, f)
		w, f = AssessResourceFit(fitCfg(demoStack), HostMemory{})
		assert.Empty(t, w)
		require.NoError(t, f)
	})

	t.Run("a comfortable host is silent", func(t *testing.T) {
		w, f := AssessResourceFit(fitCfg(demoStack), HostMemory{TotalMB: 16384})
		assert.Empty(t, w)
		require.NoError(t, f)
	})

	t.Run("the bootstrap pair alone not fitting is a hard failure", func(t *testing.T) {
		// 1536MB cannot hold postgres (1536M) plus immich (2G).
		_, f := AssessResourceFit(fitCfg(demoStack), HostMemory{TotalMB: 1536})
		require.Error(t, f)
		assert.Contains(t, f.Error(), "postgres + immich-server together need 3584MB")
		assert.Contains(t, f.Error(), "1536MB this host has")
		assert.Contains(t, f.Error(), "compose.resources", "the remedy names the manifest key")
	})

	t.Run("swap counts toward every budget", func(t *testing.T) {
		w, f := AssessResourceFit(fitCfg(demoStack), HostMemory{TotalMB: 1536, SwapMB: 5120})
		require.NoError(t, f, "1536MB RAM + 5120MB swap holds the 3584MB pair")
		assert.Empty(t, w, "and 6656MB usable clears 60% of the 8896MB cap total and immich's 6144MB floor")
	})

	t.Run("oversubscribed caps warn without blocking", func(t *testing.T) {
		// Pair fits, summed caps do not (zero swap).
		w, f := AssessResourceFit(fitCfg(demoStack), HostMemory{TotalMB: 3789})
		require.NoError(t, f, "warning only: caps are caps, not reservations")
		require.Len(t, w, 2, "one for the cap sum, one for immich's documented machine minimum")
		assert.Contains(t, w[0], "service caps total 8896MB")
		assert.Contains(t, w[0], "swap")
		assert.Contains(t, w[0], "project.yaml")
		assert.Contains(t, w[1], "6GB machine minimum")
		assert.Contains(t, w[1], "immich_machine_learning: false")
	})

	t.Run("a sub-6GB host hears the immich advice even with sane caps", func(t *testing.T) {
		w, f := AssessResourceFit(fitCfg(map[string]string{
			"postgres": "1536M", "immich-server": "2G", "immich-machine-learning": "1G",
		}), HostMemory{TotalMB: 5500})
		require.NoError(t, f)
		require.Len(t, w, 1)
		assert.Contains(t, w[0], "immich_machine_learning: false")
	})

	t.Run("photos disabled skips the immich pair gate and advice", func(t *testing.T) {
		cfg := fitCfg(demoStack)
		sel := &config.Project{
			Shared:       config.Shared{Services: map[string]bool{config.ServicePhotos: false}},
			Environments: map[string]config.Deployment{"dev": *cfg},
		}
		sel.ApplySharedSelection()
		off := sel.Environments["dev"]

		// Stale immich caps cannot arm the photos gate while photos is off.
		w, f := AssessResourceFit(&off, HostMemory{TotalMB: 1536})
		require.NoError(t, f, "no immich bootstrap, no guaranteed OOM")
		for _, warning := range w {
			assert.NotContains(t, warning, "6GB", "immich advice must not fire while photos is off")
		}

		// With photos on, the same limits fail hard.
		_, f = AssessResourceFit(fitCfg(demoStack), HostMemory{TotalMB: 1536})
		require.Error(t, f)
	})

	t.Run("unparseable or absent limits are not counted", func(t *testing.T) {
		w, f := AssessResourceFit(fitCfg(map[string]string{
			"postgres": "1536M", "immich-server": "2G", "mystery": "lots",
		}), HostMemory{TotalMB: 3789})
		require.NoError(t, f)
		require.Len(t, w, 1, "3584MB of counted caps fits 3789MB; only the host-size advice remains")
		assert.Contains(t, w[0], "6GB machine minimum")
	})
}

func TestHostMemoryRemote(t *testing.T) {
	svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
	remote.output = "MemTotal:  3882564 kB\nSwapTotal: 2097152 kB\n"

	mem, err := svc.HostMemory(context.Background(), "prod")
	require.NoError(t, err)
	assert.Equal(t, int64(3791), mem.TotalMB)
	assert.Equal(t, int64(2048), mem.SwapMB)
	require.NotEmpty(t, remote.find("ssh"))
	assert.Contains(t, remote.find("ssh")[0].Script, "/proc/meminfo")

	t.Run("a probe failure is an error, never a silent zero", func(t *testing.T) {
		svc, _, remote, _, _ := newTestService(t, remoteDeployYAML)
		remote.err = os.ErrPermission
		_, err := svc.HostMemory(context.Background(), "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "2001:db8::1", "the failure names the host it could not read")
	})
}

func TestHostMemoryLocalReadsMeminfoFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meminfo")
	require.NoError(t, os.WriteFile(path,
		[]byte("MemTotal: 8192000 kB\nMemAvailable: 4096000 kB\nSwapTotal: 0 kB\n"), 0o600))
	orig := meminfoPath
	meminfoPath = path
	t.Cleanup(func() { meminfoPath = orig })

	svc, _, remote, _, _ := newTestService(t, localDeployYAML)
	mem, err := svc.HostMemory(context.Background(), "dev")
	require.NoError(t, err)
	assert.Equal(t, int64(8000), mem.TotalMB)
	assert.Equal(t, int64(0), mem.SwapMB)
	assert.Empty(t, remote.calls, "a local environment never dials out")
}
