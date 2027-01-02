package jsworker

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
)

var testPython = sync.OnceValue(func() error {
	if pyrun.Unsupported != "" {
		return errors.New(pyrun.Unsupported)
	}
	pool := New(Options{Python: true, MaxConcurrent: 1})
	defer pool.Close()
	err := pool.Start()
	if err != nil && (strings.Contains(err.Error(), "the kernel refused") || strings.Contains(err.Error(), layerLandlock)) {
		return err
	}
	return nil
})

// needsPython skips a test where a Python worker cannot be confined, which the worker
// refuses. Any other reason not to start is a failure, which the test will meet.
func needsPython(t testing.TB) {
	t.Helper()
	gojaOnly(t, "Python has its own workers")
	if err := testPython(); err != nil {
		if os.Getenv("JSWORKER_EXPECT_CONFINED") == "1" {
			t.Fatalf("no Python here: %v", err)
		}
		t.Skipf("no Python here: %v", err)
	}
}

func newPythonPool(t *testing.T, options Options) *testPool {
	t.Helper()
	needsPython(t)
	options.Python = true
	if options.HeapCeiling == 0 {
		options.HeapCeiling = 128 << 20
	}
	return newTestPool(t, options)
}

func TestPythonRunsInAWorker(t *testing.T) {
	pool := newPythonPool(t, Options{})
	for range 2 {
		result, err := pool.Run(context.Background(), jsrun.Task{
			Source: "import json\nprint('seen', len(_items), hasattr(json, 'mark'))\njson.mark = 1\nfor i in _items: i['json']['n'] = len(i['json'])\nreturn _items",
			Items:  items("a", "b"),
		})
		if err != nil || len(result.Items) != 2 || result.Items[1].JSON["n"] == nil || len(result.Console) != 1 || result.Console[0].Text != "seen 2 False" {
			t.Fatalf("Run() = %+v, %v", result, err)
		}
	}
	if started := pool.started(); started != 1 {
		t.Errorf("%d workers for two jobs of one tenant, want 1", started)
	}
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return []", Tenant: "other"}); err != nil {
		t.Fatal(err)
	}
	if started := pool.started(); started != 2 {
		t.Errorf("%d workers for two tenants, want 2", started)
	}
}

// What goes wrong is told in the words of Python's keys, and costs at most the worker.
func TestPythonIsHeldToItsLimits(t *testing.T) {
	for _, test := range []struct {
		name, source string
		want         error
		says         string
		within       time.Duration
	}{
		{"time", "while True: pass", jsrun.ErrTimeLimit, "300ms time limit", 2 * time.Second},
		{"time, whatever it catches", "while True:\n  try:\n    while True: pass\n  except BaseException: pass", jsrun.ErrTimeLimit, "300ms time limit", 2 * time.Second},
		{"time, in one call", "return {'n': sum(range(10**11))}", jsrun.ErrTimeLimit, "300ms time limit", 2 * time.Second},
		{"memory", "x = []\nwhile True: x.append(bytearray(4000000))", jsrun.ErrMemoryLimit, "code.python_memory_mb", 5 * time.Second},
		{"memory, at once", "x = bytearray(1 << 30)", jsrun.ErrMemoryLimit, "128 MiB", 5 * time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := newPythonPool(t, Options{})
			if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return []"}); err != nil {
				t.Fatal(err)
			}
			limits := jsrun.Limits{}
			if test.want == jsrun.ErrTimeLimit {
				limits.Timeout = 300 * time.Millisecond
			}
			began := time.Now()
			_, err := pool.Run(context.Background(), jsrun.Task{Source: test.source, Limits: limits})
			if !errors.Is(err, test.want) || !strings.Contains(err.Error(), test.says) || time.Since(began) > test.within {
				t.Errorf("Run() = %v after %v", err, time.Since(began))
			}
			if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return []"}); err != nil {
				t.Errorf("the next job: %v", err)
			}
		})
	}
}

func TestCancellingEndsPython(t *testing.T) {
	pool := newPythonPool(t, Options{})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	began := time.Now()
	if _, err := pool.Run(ctx, jsrun.Task{Source: "while True: pass"}); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 3*time.Second {
		t.Errorf("Run() = %v after %v", err, time.Since(began))
	}
}

// As a worker of Node.js, one of Python starts wholly confined or not at all.
func TestAPythonWorkerNeverStartsPartlyConfined(t *testing.T) {
	var logs lockedBuffer
	pool := newPythonPool(t, Options{MaxRuns: 1, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if len(pool.profiles) != 1 || !slices.Contains(pool.profiles[0].gives.Active, layerNetwork) || !slices.Contains(pool.profiles[0].gives.Active, layerPID) {
		t.Fatalf("profiles = %+v, want only the strongest", pool.profiles)
	}
	if err := pool.Start(); err != nil {
		t.Fatal(err)
	}
	if text := logs.String(); !strings.Contains(text, "Python workers are confined") {
		t.Errorf("logged %s", text)
	}
	pool.retireAll()
	pool.mode.Store("no-landlock")
	if err := pool.Start(); err == nil || !strings.Contains(err.Error(), "landlock: not available in this kernel, and Python runs only with it") {
		t.Errorf("Start() without landlock = %v", err)
	}
	pool.mode.Store("")
	pool.profiles[0].apply = refusedByTheKernel
	if err := pool.Start(); err == nil || !strings.Contains(err.Error(), "namespaces") || !strings.Contains(err.Error(), "Python runs only in one") {
		t.Errorf("Start() without namespaces = %v", err)
	}
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return []"}); !errors.Is(err, jsrun.ErrEngineFault) || !strings.Contains(err.Error(), "Python failed while") {
		t.Errorf("Run() error = %v, want it refused", err)
	}
}

// A worker of Python has nothing to ask the server for, so one that asks has been taken
// over.
func TestAPythonWorkerMayAskNothing(t *testing.T) {
	pool := newPythonPool(t, Options{})
	pool.mode.Store("calls")
	if _, err := pool.Run(context.Background(), jsrun.Task{Source: "return []", Roots: jsrun.Roots{Helpers: &serverHelpers{}}}); !errors.Is(err, jsrun.ErrEngineFault) || !strings.Contains(err.Error(), "can ask the server nothing") {
		t.Errorf("Run() error = %v", err)
	}
}

// Without Options.Python nothing of it is there: no interpreter boots, and JavaScript
// workers reserve no addresses for one.
func TestJavaScriptWorkersCarryNoInterpreter(t *testing.T) {
	gojaOnly(t, "about goja workers")
	pool := newTestPool(t, Options{})
	if pool.python || pool.language() != "JavaScript" || pool.readyTimeout != readyTimeout {
		t.Errorf("%+v", pool.Pool)
	}
	if err := pool.inWords(jsrun.MemoryLimitError(1 << 20)); !strings.Contains(err.Error(), "javascript_heap_ceiling_mb") {
		t.Error(err)
	}
}
