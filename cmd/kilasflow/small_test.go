package main

import (
	"bytes"
	"log/slog"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

func TestASmallContainerGetsTheCPUsThatFitItsMemory(t *testing.T) {
	const mib = 1 << 20
	for _, test := range []struct {
		container int64
		seen      int
		cpus, js  int
	}{
		{64 * mib, 32, 2, 1},
		{96 * mib, 32, 2, 1},
		{128 * mib, 32, 2, 2},
		{256 * mib, 32, 4, 4},
		{512 * mib, 32, 8, 8},
		{1024 * mib, 32, 16, 16},
		{4096 * mib, 32, 32, 32},
		// Never more than the CPU limit and the machine give.
		{128 * mib, 1, 1, 1},
		{512 * mib, 2, 2, 2},
		{1024 * mib, 1, 1, 1},
		// Smaller than the server itself.
		{16 * mib, 32, 2, 1},
		{1, 1, 1, 1},
		// No memory limit.
		{0, 32, 32, 32},
		{0, 1, 1, 1},
	} {
		if cpus, js := cpusFor(test.container, test.seen, 2), cpusFor(test.container, test.seen, 1); cpus != test.cpus || js != test.js {
			t.Errorf("%d MiB and %d CPUs give %d CPUs and %d scripts, want %d and %d",
				test.container/mib, test.seen, cpus, js, test.cpus, test.js)
		}
	}
}

func TestWhatIsSetIsLeftAsItIs(t *testing.T) {
	before := runtime.GOMAXPROCS(8)
	defer runtime.GOMAXPROCS(before)
	fit := func(container int64, set func(*config.Config)) (config.Config, string) {
		runtime.GOMAXPROCS(8)
		cfg := config.Default()
		if set != nil {
			set(&cfg)
		}
		var said bytes.Buffer
		fitContainer(&cfg, container, slog.New(slog.NewTextHandler(&said, nil)))
		return cfg, said.String()
	}
	t.Setenv("GOMAXPROCS", "")

	cfg, said := fit(96<<20, nil)
	if got := runtime.GOMAXPROCS(0); got != 2 || cfg.Code.JavaScriptMaxConcurrent != 1 {
		t.Errorf("96 MiB: %d CPUs, %d scripts", got, cfg.Code.JavaScriptMaxConcurrent)
	}
	for _, want := range []string{"set GOMAXPROCS", "less than 128 MiB"} {
		if !strings.Contains(said, want) {
			t.Errorf("the log does not say %q:\n%s", want, said)
		}
	}

	cfg, _ = fit(96<<20, func(cfg *config.Config) { cfg.Code.JavaScriptMaxConcurrent = 5 })
	if cfg.Code.JavaScriptMaxConcurrent != 5 {
		t.Errorf("set to 5 scripts, it is %d", cfg.Code.JavaScriptMaxConcurrent)
	}

	for _, container := range []int64{0, 512 << 20, 8 << 30} {
		cfg, said = fit(container, nil)
		if got := runtime.GOMAXPROCS(0); got != 8 || cfg.Code.JavaScriptMaxConcurrent != 8 || said != "" {
			t.Errorf("%d MiB: %d CPUs, %d scripts, and the log says %q", container>>20, got, cfg.Code.JavaScriptMaxConcurrent, said)
		}
	}

	t.Setenv("GOMAXPROCS", "8")
	if cfg, _ = fit(128<<20, nil); runtime.GOMAXPROCS(0) != 8 || cfg.Code.JavaScriptMaxConcurrent != 2 {
		t.Errorf("GOMAXPROCS=8 gives %d CPUs and %d scripts, want 8, and the 2 scripts that fit", runtime.GOMAXPROCS(0), cfg.Code.JavaScriptMaxConcurrent)
	}
}
