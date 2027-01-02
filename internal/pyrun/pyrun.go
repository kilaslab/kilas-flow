// Package pyrun runs Python Code nodes. It is a prototype, made to measure
// Python against the JavaScript engines, and nothing in it is finished.
package pyrun

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"

	python "github.com/goccy/go-python"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// The ways to run Python that are compared.
const (
	// Fresh boots a go-python interpreter for every job, with its public API.
	Fresh = "go-fresh"
	// Snapshot boots one for the process and starts every job from a
	// copy-on-write map of it.
	Snapshot = "go-snapshot"
	// Native is a worker that is a python3, and forks a child for every job.
	Native = "native"
)

//go:embed runner.py
var runnerSource string

//go:embed native.py
var nativeSource string

// NativeProgram is the whole program of a native worker, for python3 -c.
func NativeProgram() string { return runnerSource + "\n" + nativeSource }

// preloaded are the modules a snapshot holds imported.
const preloaded = "import datetime, re, math, hashlib, collections, itertools, functools, base64, random, string, statistics, decimal\n"

// Runner runs jobs, one at a time, in this process.
type Runner struct {
	ceiling  int
	snapshot *python.Snapshot
}

func config(ceiling int) (python.Config, error) {
	library, err := openLibrary()
	return python.Config{FS: library, MaxMemoryBytes: ceiling}, err
}

// New makes a runner. For Snapshot it boots the interpreter now.
func New(kind string, heapCeiling uint64) (*Runner, error) {
	runner := &Runner{ceiling: int(min(heapCeiling, 2<<30))}
	if kind != Snapshot {
		return runner, nil
	}
	cfg, err := config(runner.ceiling)
	if err != nil {
		return nil, err
	}
	runner.snapshot, err = python.NewSnapshot(cfg, func(p *python.Python) error {
		result, err := p.Eval(context.Background(), runnerSource+preloaded+"import gc\ngc.collect()\ngc.freeze()\n")
		return errors.Join(err, result.Error)
	})
	return runner, err
}

func (runner *Runner) instance() (*python.Python, func(), error) {
	cfg, err := config(runner.ceiling)
	if err != nil {
		return nil, nil, err
	}
	if runner.snapshot != nil {
		return runner.snapshot.New(cfg)
	}
	p, err := python.New(cfg)
	if err != nil {
		return nil, nil, err
	}
	result, err := p.Eval(context.Background(), runnerSource)
	if err = errors.Join(err, result.Error); err != nil {
		return nil, nil, err
	}
	return p, func() { _ = p.Close() }, nil
}

// Execute runs one job in an interpreter of its own.
func (runner *Runner) Execute(job jsrun.Job) (executed jsrun.Executed, err error) {
	p, discard, err := runner.instance()
	if err != nil {
		return executed, jsrun.EngineFaultError("starting Python: " + err.Error())
	}
	defer discard()
	ctx, cancel := context.WithTimeout(context.Background(), job.Limits.Timeout)
	defer cancel()
	main, err := p.Import(context.Background(), "__main__")
	if err != nil {
		return executed, jsrun.EngineFaultError(err.Error())
	}
	if runner.snapshot != nil {
		// Or every run would draw the numbers the snapshot was about to.
		if result, err := p.Eval(context.Background(), "random.seed()"); err != nil || result.Error != nil {
			return executed, jsrun.EngineFaultError(fmt.Sprint(err, result.Error))
		}
	}
	answer, err := main.CallMethod(ctx, "kf_run", python.ValueOf(job.Source), python.ValueOf(string(job.Mode)),
		python.ValueOf(job.Input), python.ValueOf(job.Limits.MaxConsoleBytes))
	// go-python frees a handle that the collector sees unused, also while the
	// call it is used in is on its way.
	defer runtime.KeepAlive(main)
	if err != nil {
		var raised *python.PythonError
		switch {
		case ctx.Err() != nil:
			return executed, jsrun.TimeLimitError(job.Limits.Timeout)
		case errors.As(err, &raised) && raised.Type == "MemoryError":
			return executed, jsrun.MemoryLimitError(uint64(runner.ceiling))
		}
		return executed, jsrun.EngineFaultError(err.Error())
	}
	pair, err := python.As[python.TupleValue](answer)
	if err != nil {
		return executed, jsrun.EngineFaultError(err.Error())
	}
	head, err := pair.Index(context.Background(), 0)
	if err != nil {
		return executed, jsrun.EngineFaultError(err.Error())
	}
	blob, err := pair.Index(context.Background(), 1)
	runtime.KeepAlive(pair)
	if err != nil {
		return executed, jsrun.EngineFaultError(err.Error())
	}
	var header struct {
		Executed    jsrun.Executed   `json:"executed"`
		OutputSizes []int            `json:"outputSizes"`
		Error       *jsrun.WireError `json:"error"`
	}
	headText, _ := python.As[python.StrValue](head)
	if err := json.Unmarshal([]byte(headText.String()), &header); err != nil {
		return executed, jsrun.EngineFaultError(err.Error())
	}
	blobBytes, _ := python.As[python.BytesValue](blob)
	rest := string(blobBytes.Bytes())
	executed = header.Executed
	for _, size := range header.OutputSizes {
		executed.Outputs = append(executed.Outputs, rest[:size])
		rest = rest[size:]
	}
	return executed, header.Error.Decode()
}
