package main

import (
	"log/slog"
	"os"
	"os/exec"
	"runtime"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/jsworker"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	// defaultPythonMemory is what code.python_memory_mb stands for when it is unset
	// and no container is smaller.
	defaultPythonMemory = 512 << 20
	// memoryPerPython is the container's memory for which one Python node may run at
	// a time by default.
	memoryPerPython = 128 << 20
)

// pythonWorker is what starts a worker: this binary, unless a test says otherwise.
var pythonWorker func() *exec.Cmd

// pythonRuntime hands the Python Code node its worker pool, built from the
// code.python_* keys. off is why it does not run: nobody switched it on, or this server
// cannot confine it, which one worker started here tells. The second does not stop the
// boot, since nothing but that node needs it. Off, no process is started and nothing of
// the interpreter is read into memory.
func pythonRuntime(cfg config.Code, log *slog.Logger) (option nodes.ExecutorOption, off string, close func()) {
	if !cfg.PythonEnabled {
		return nodes.WithoutPython(nodes.PythonDisabled), nodes.PythonDisabled, func() {}
	}
	cannot := func(reason string) (nodes.ExecutorOption, string, func()) {
		off := "Python is switched on, and this server cannot run it: " + reason
		log.Error("Python Code nodes do not run", "reason", reason, "key", "code.python_enabled")
		return nodes.WithoutPython(off), off, func() {}
	}
	if pyrun.Unsupported != "" {
		return cannot(pyrun.Unsupported)
	}
	container := containerMemory(os.DirFS("/sys/fs/cgroup"))
	memory := pythonMemory(cfg.PythonMemoryMB, container)
	pool := jsworker.New(jsworker.Options{
		Python:  true,
		Command: pythonWorker,
		Limits: jsrun.Limits{
			Timeout:         cfg.PythonTimeout,
			MaxInputBytes:   cfg.JavaScriptMaxInputBytes,
			MaxOutputBytes:  cfg.JavaScriptMaxOutputBytes,
			MaxConsoleBytes: cfg.JavaScriptMaxConsoleBytes,
		},
		MaxConcurrent: pythonConcurrent(cfg.PythonMaxConcurrent, runtime.GOMAXPROCS(0), container),
		HeapCeiling:   memory,
		Logger:        log.With("component", "python-workers"),
		UID:           cfg.JavaScriptWorkerUID,
		GID:           cfg.JavaScriptWorkerGID,
	})
	if err := pool.Start(); err != nil {
		pool.Close()
		return cannot(err.Error())
	}
	log.Info("Python Code nodes run, as an experiment, in the server's own workspace", "memoryMiB", memory>>20, "key", "code.python_enabled")
	return nodes.WithPython(pool), "", pool.Close
}

// pythonMemory is what the code of one node may fill: the configured size, or half the
// container's memory where that is less than the default.
func pythonMemory(configuredMB int, containerMemory int64) uint64 {
	if configuredMB > 0 {
		return uint64(configuredMB) << 20
	}
	if containerMemory <= 0 {
		return defaultPythonMemory
	}
	return min(max(uint64(containerMemory)/2, pyrun.MinCeiling), defaultPythonMemory)
}

func pythonConcurrent(configured, processors int, containerMemory int64) int {
	if configured > 0 {
		return configured
	}
	if containerMemory <= 0 {
		return processors
	}
	return min(processors, max(int(containerMemory/memoryPerPython), 1))
}

// pythonAvailability reports the Python Code node where it does not run.
func pythonAvailability(off string) func() map[string]string {
	if off == "" {
		return nil
	}
	return func() map[string]string { return map[string]string{nodes.PyCodeNodeType: off} }
}

// The bounds the configuration checks are the interpreter's.
var _ = [1]struct{}{}[config.MinPythonMemoryMB<<20-pyrun.MinCeiling+config.MaxPythonMemoryMB<<20-pyrun.MaxCeiling]
