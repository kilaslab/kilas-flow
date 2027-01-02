//go:build linux && !race && (arm64 || (amd64 && !amd64.v2))

package pyrun

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	python "github.com/goccy/go-python"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// Unsupported says why this build has no Python, or "" when it has.
const Unsupported = ""

//go:embed runner.py
var runnerSource string

// prepared are the modules the image holds imported: what much code uses, so that it
// does not load them on every run. What else there is loads on its first use.
const prepared = `
import base64, collections, datetime, decimal, functools, hashlib, html, itertools, math, random, re, statistics, string, urllib.parse, uuid, zoneinfo
import os
zoneinfo.reset_tzpath(["/tz"])
os.environ.clear()
import gc
gc.collect()
gc.freeze()
`

// stopGrace is how long after its time limit code may go on before its interpreter is
// left behind. Most code stops at once: the interpreter looks between two of its own
// instructions. A single long call, a sleep, or code that catches everything does not.
const stopGrace = 300 * time.Millisecond

// Runner runs jobs, one at a time.
type Runner struct {
	ceiling uint64
	image   *python.Snapshot
	stuck   bool
}

// New boots the interpreter. Each job may take up to ceiling bytes of memory for it.
func New(ceiling uint64) (*Runner, error) {
	ceiling = min(max(ceiling, MinCeiling), MaxCeiling) &^ 0xffff
	runner := &Runner{ceiling: ceiling}
	config, err := runner.config()
	if err != nil {
		return nil, err
	}
	runner.image, err = python.NewSnapshot(config, func(p *python.Python) error {
		result, err := p.Eval(context.Background(), runnerSource+prepared)
		return errors.Join(err, result.Error)
	})
	return runner, err
}

func (runner *Runner) config() (python.Config, error) {
	files, err := openLibrary()
	return python.Config{FS: files, MaxMemoryBytes: int(runner.ceiling)}, err
}

// Stuck reports that code was left running past its limit. This process is of no more
// use then and has to end.
func (runner *Runner) Stuck() bool { return runner.stuck }

type outcome struct {
	executed jsrun.Executed
	err      error
}

// Execute runs one job in an interpreter of its own.
func (runner *Runner) Execute(job jsrun.Job) (jsrun.Executed, error) {
	ended, timed := make(chan outcome, 1), make(chan struct{})
	go func() {
		// Its own goroutine, and its own to end: the memory must not go while code runs in it.
		p, discard, err := runner.instance()
		if err != nil {
			ended <- outcome{err: jsrun.EngineFaultError("starting Python: " + err.Error())}
			return
		}
		executed, err := runner.run(p, job, func() { close(timed) })
		discard()
		ended <- outcome{executed, err}
	}()
	select {
	case result := <-ended:
		return result.executed, result.err
	case <-timed:
	}
	select {
	case result := <-ended:
		return result.executed, result.err
	case <-time.After(job.Limits.Timeout + stopGrace):
		runner.stuck = true
		return jsrun.Executed{}, jsrun.TimeLimitError(job.Limits.Timeout)
	}
}

func (runner *Runner) instance() (*python.Python, func(), error) {
	config, err := runner.config()
	if err != nil {
		return nil, nil, err
	}
	return runner.image.New(config)
}

// answer is what runner.py says of a run.
type answer struct {
	Executed jsrun.Executed   `json:"executed"`
	Sizes    []int            `json:"sizes"`
	Error    *jsrun.WireError `json:"error"`
}

// run loads the job, which is not charged to its time limit, calls begin and runs it.
func (runner *Runner) run(p *python.Python, job jsrun.Job, begin func()) (jsrun.Executed, error) {
	main, err := p.Import(context.Background(), "__main__")
	if err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	// go-python frees a handle that the collector sees unused, also while the call it
	// is used in is on its way.
	defer runtime.KeepAlive(main)
	limits := fmt.Sprintf(`{"console":%d,"output":%d,"goOn":%t}`, job.Limits.MaxConsoleBytes, job.Limits.MaxOutputBytes, job.ContinueOnItemError)
	if _, err := main.CallMethod(context.Background(), "kf_load", python.ValueOf(job.Source), python.ValueOf(string(job.Mode)), python.ValueOf(job.Input), python.ValueOf(limits)); err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), job.Limits.Timeout)
	defer cancel()
	begin()
	said, err := main.CallMethod(ctx, "kf_run")
	if ctx.Err() != nil {
		return jsrun.Executed{}, jsrun.TimeLimitError(job.Limits.Timeout)
	}
	if err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	pair, err := python.As[python.TupleValue](said)
	if err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	defer runtime.KeepAlive(pair)
	head, err := item[python.StrValue](pair, 0)
	if err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	results, err := item[python.BytesValue](pair, 1)
	if err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	var result answer
	if err := json.Unmarshal([]byte(head.String()), &result); err != nil {
		return jsrun.Executed{}, runner.fault(err)
	}
	rest := string(results.Bytes())
	for _, size := range result.Sizes {
		if size < 0 || size > len(rest) {
			return jsrun.Executed{}, jsrun.EngineFaultError("its results do not add up")
		}
		result.Executed.Outputs = append(result.Executed.Outputs, rest[:size])
		rest = rest[size:]
	}
	err = result.Error.Decode()
	switch {
	case errors.Is(err, jsrun.ErrMemoryLimit):
		err = jsrun.MemoryLimitError(runner.ceiling)
	case errors.Is(err, jsrun.ErrOutputLimit):
		err = jsrun.OutputLimitError(job.Limits)
	}
	return result.Executed, err
}

func item[T python.Value](pair python.TupleValue, index int) (T, error) {
	value, err := pair.Index(context.Background(), index)
	if err != nil {
		var none T
		return none, err
	}
	return python.As[T](value)
}

// fault is a failure of the run that runner.py could not describe.
func (runner *Runner) fault(err error) error {
	var raised *python.PythonError
	if errors.As(err, &raised) && raised.Type == "MemoryError" {
		return jsrun.MemoryLimitError(runner.ceiling)
	}
	text := err.Error()
	if strings.Contains(text, "proc_exit") {
		return &jsrun.ScriptError{Name: "SystemExit", Message: "the code ended Python itself, with os._exit or os.abort", ItemIndex: -1}
	}
	return jsrun.EngineFaultError(text)
}
