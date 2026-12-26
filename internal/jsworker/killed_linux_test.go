package jsworker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// children are the processes this one started. The pool's commands do not say it
// while one of them is being started.
func children(t *testing.T) []int {
	t.Helper()
	stats, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Error(err)
	}
	var pids []int
	for _, stat := range stats {
		text, err := os.ReadFile(stat)
		if err != nil {
			continue // It ended.
		}
		// The name before it may hold anything, a bracket too.
		fields := strings.Fields(string(text[bytes.LastIndexByte(text, ')')+1:]))
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(stat))); err == nil && len(fields) > 1 && fields[1] == strconv.Itoa(os.Getpid()) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// A worker that has not said it yet is chosen before the server all the same.
func TestANewWorkerIsKilledBeforeTheServer(t *testing.T) {
	worker := exec.Command("sleep", "60")
	if err := startCommand(worker); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = worker.Process.Kill(); _ = worker.Wait() }()
	score, err := os.ReadFile("/proc/" + strconv.Itoa(worker.Process.Pid) + "/oom_score_adj")
	if err != nil || strings.TrimSpace(string(score)) != "1000" {
		t.Errorf("its oom_score_adj is %q, %v", score, err)
	}
}

// Linux frees memory by killing a script, and not always the one that took it.
// A small one that has done nothing others can see runs again, once.
func TestASmallScriptTheSystemKilledRunsAgain(t *testing.T) {
	const linger = `const until = Date.now() + 700; while (Date.now() < until) {} `
	for name, test := range map[string]struct {
		source  string
		kills   int
		workers int
		failed  bool
		large   bool
	}{
		"killed once":           {linger + "return items", 1, 2, false, false},
		"killed twice":          {linger + "return items", 2, 2, true, false},
		"after a helper call":   {"await this.helpers.httpRequest({ url: 'https://example.com' }); " + linger + "return items", 1, 1, true, false},
		"with a lot of its own": {strings.Replace(hoard, "500", "1500", 1), 1, 1, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			others := children(t)
			pool := newTestPool(t, Options{HeapCeiling: 1 << 30})
			done := make(chan struct{})
			killed := make(chan struct{})
			go func() {
				defer close(killed)
				for count := 0; count < test.kills; {
					for _, pid := range children(t) {
						if slices.Contains(others, pid) || residentMemory(pid) == 0 {
							continue
						}
						if time.Sleep(400 * time.Millisecond); test.large {
							for wait := time.Now(); residentMemory(pid) < bystanderMemory+8<<20 && time.Since(wait) < 5*time.Second; {
								time.Sleep(5 * time.Millisecond)
							}
							time.Sleep(4 * memoryInterval)
						}
						_ = syscall.Kill(pid, syscall.SIGKILL)
						others = append(others, pid)
						count++
						break
					}
					select {
					case <-done:
						return
					case <-time.After(5 * time.Millisecond):
					}
				}
			}()
			result, err := pool.Run(context.Background(), jsrun.Task{
				Source: test.source, Items: items("a"), Roots: jsrun.Roots{Helpers: &serverHelpers{}},
				Limits: jsrun.Limits{Timeout: 20 * time.Second},
			})
			close(done)
			<-killed
			switch {
			case !test.failed && (err != nil || len(result.Items) != 1):
				t.Errorf("it ended with %d items and %v, want it run again", len(result.Items), err)
			case test.failed && (!errors.Is(err, jsrun.ErrMemoryLimit) || !strings.Contains(err.Error(), "stopped by the operating system")):
				t.Errorf("it ended with %v, want it to say that the system stopped it", err)
			}
			if started := pool.started(); started != test.workers {
				t.Errorf("it took %d workers, want %d", started, test.workers)
			}
		})
	}
}
