package main

import (
	"bytes"
	"log/slog"
	"runtime"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
)

func TestASmallContainerGetsTheCPUsAndRunsThatFitItsMemory(t *testing.T) {
	const mib = 1 << 20
	for _, test := range []struct {
		container      int64
		seen           int
		cpus, js, runs int
	}{
		{64 * mib, 32, 2, 1, 2},
		{96 * mib, 32, 2, 1, 3},
		{128 * mib, 32, 2, 2, 10},
		{256 * mib, 32, 4, 4, 10},
		{512 * mib, 32, 8, 8, 10},
		{1024 * mib, 32, 16, 16, 10},
		{4096 * mib, 32, 32, 32, 10},
		// Never more than the CPU limit and the machine give.
		{128 * mib, 1, 1, 1, 10},
		{512 * mib, 2, 2, 2, 10},
		{1024 * mib, 1, 1, 1, 10},
		// Smaller than the server itself.
		{16 * mib, 32, 2, 1, 2},
		{1, 1, 1, 1, 2},
		// No memory limit.
		{0, 32, 32, 32, 10},
		{0, 1, 1, 1, 10},
	} {
		if cpus, js, runs := cpusFor(test.container, test.seen, 2), cpusFor(test.container, test.seen, 1), runsFor(test.container); cpus != test.cpus || js != test.js || runs != test.runs {
			t.Errorf("%d MiB and %d CPUs give %d CPUs, %d scripts and %d runs, want %d, %d and %d",
				test.container/mib, test.seen, cpus, js, runs, test.cpus, test.js, test.runs)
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
	if got := runtime.GOMAXPROCS(0); got != 2 || cfg.Code.JavaScriptMaxConcurrent != 1 || cfg.Execution.MaxConcurrent != 3 {
		t.Errorf("96 MiB: %d CPUs, %d scripts, %d runs", got, cfg.Code.JavaScriptMaxConcurrent, cfg.Execution.MaxConcurrent)
	}
	for _, want := range []string{"GOMAXPROCS", "execution.max_concurrent", "less than 128 MiB"} {
		if !strings.Contains(said, want) {
			t.Errorf("the log does not say %q:\n%s", want, said)
		}
	}

	cfg, _ = fit(96<<20, func(cfg *config.Config) {
		cfg.Code.JavaScriptMaxConcurrent, cfg.Execution.MaxConcurrent = 5, 20
	})
	if cfg.Code.JavaScriptMaxConcurrent != 5 || cfg.Execution.MaxConcurrent != 20 {
		t.Errorf("set to 5 scripts and 20 runs, it is %d and %d", cfg.Code.JavaScriptMaxConcurrent, cfg.Execution.MaxConcurrent)
	}

	for _, container := range []int64{0, 512 << 20, 8 << 30} {
		cfg, said = fit(container, nil)
		if got := runtime.GOMAXPROCS(0); got != 8 || cfg.Execution.MaxConcurrent != config.DefaultConcurrency || cfg.Code.JavaScriptMaxConcurrent != 8 || said != "" {
			t.Errorf("%d MiB: %d CPUs, %d scripts, %d runs, and the log says %q", container>>20, got, cfg.Code.JavaScriptMaxConcurrent, cfg.Execution.MaxConcurrent, said)
		}
	}

	t.Setenv("GOMAXPROCS", "8")
	if cfg, _ = fit(128<<20, nil); runtime.GOMAXPROCS(0) != 8 || cfg.Code.JavaScriptMaxConcurrent != 2 {
		t.Errorf("GOMAXPROCS=8 gives %d CPUs and %d scripts, want 8, and the 2 scripts that fit", runtime.GOMAXPROCS(0), cfg.Code.JavaScriptMaxConcurrent)
	}
}
