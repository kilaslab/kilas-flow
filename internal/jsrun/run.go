package jsrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// engineForTest, set only by export_test.go, runs every task elsewhere, so
// this package's tests can say what the other engine does too.
var engineForTest func(*Runner) Engine

// Run executes one node's code over its input items, in this process: it is
// Prepare, Execute and Finish in turn.
func (runner *Runner) Run(ctx context.Context, task Task) (Result, error) {
	if engineForTest != nil {
		return engineForTest(runner).Run(ctx, task)
	}
	job, host, err := runner.Prepare(task)
	if err != nil {
		return Result{}, err
	}
	executed, err := runner.Execute(ctx, job, host)
	return job.Finish(ctx, executed, err)
}

// Prepare turns a task into a job, which holds only data and so can cross
// into a worker process, and the host that answers what the job's code asks
// of the server while it runs. The input is encoded here, once, and the job,
// everything that will cross, is checked against the input cap before any VM
// exists. Prepare compiles and runs nothing.
func (runner *Runner) Prepare(task Task) (Job, Host, error) {
	limits := runner.limits.tighten(task.Limits)
	input, err := encodeItems(task.Items)
	if err != nil {
		return Job{}, Host{}, err
	}
	job := Job{
		Source: task.Source, Mode: task.Mode.orDefault(), Limits: limits, Input: input, Roots: task.Roots,
		ContinueOnItemError: task.ContinueOnItemError, LooseDates: task.LooseDates, Count: len(task.Items),
		Origins: make([]*workflow.PairedItem, len(task.Items)), Files: map[string]workflow.BinaryRef{},
		ledger: newLedger(),
	}
	for index, item := range task.Items {
		job.Origins[index] = item.Paired
		for _, ref := range item.Binary {
			if _, seen := job.Files[ref.ID]; !seen {
				job.Files[ref.ID] = ref
				job.FileIDs = append(job.FileIDs, ref.ID)
			}
		}
	}
	sort.Strings(job.FileIDs)
	header, err := json.Marshal(job)
	if err != nil {
		return Job{}, Host{}, fmt.Errorf("the node's context cannot be handed to code: %w", err)
	}
	if size := int64(len(input) + len(header)); size > limits.MaxInputBytes {
		return Job{}, Host{}, named(ErrInputLimit, fmt.Sprintf(
			"the node's input is %s as JSON, more than the %s code may be given", byteSize(size), byteSize(limits.MaxInputBytes)))
	}
	return job, hostFor(task.Roots, job.ledger), nil
}

// Execute runs a prepared job on a fresh VM, where the code is to run: in
// this process, or in a worker. It returns what the code produced still as
// the JSON it returned, which Finish decodes against the job's input.
//
// The work falls in two parts, and only the second is charged to the time
// limit:
//
//  1. Setup: the body is compiled (or found in the cache), a fresh VM is
//     created, the libraries the body uses are loaded, the input is parsed
//     inside it and the roots are installed.
//  2. The user's code: the call, every promise job it waits on, and turning
//     its result into JSON.
//
// What the code printed is returned even when the run fails, because that is
// usually how its author finds out why.
func (runner *Runner) Execute(ctx context.Context, job Job, answers Host) (executed Executed, err error) {
	if err := ctx.Err(); err != nil {
		return Executed{}, err
	}
	defer func() { err = bounded(err) }()
	mode := job.Mode.orDefault()
	limits := runner.limits.tighten(job.Limits)
	ready, err := sharedPrograms.prepare(job.Source, mode)
	if err != nil {
		return Executed{}, err
	}
	state, err := json.Marshal(job.Roots.snapshot(librariesFor(ready.analysis, runner.forcedLibrary)))
	if err != nil {
		return Executed{}, fmt.Errorf("the node's context cannot be handed to code: %w", err)
	}

	if err := runner.acquire(ctx); err != nil {
		return Executed{}, err
	}
	defer runner.release()

	v, err := newVM(limits)
	if err != nil {
		return Executed{}, err
	}
	defer v.close()
	if runner.afterRun != nil {
		defer runner.afterRun(v)
	}
	v.rt.SetLooseDates(job.LooseDates)
	v.onInterrupt = runner.onInterrupt
	defer func() { executed.HelperCalls = v.helperCalls }()
	defer heapWatchdog.enter(runner.heapCeiling, v.interrupt)()
	defer context.AfterFunc(ctx, func() { v.interrupt(ctx.Err()) })()
	printed := &console{limit: limits.MaxConsoleBytes}
	defer func() { executed.Console, executed.ConsoleTruncated = printed.lines, printed.truncated }()

	// Setup. Nothing here is charged, and nothing here runs user code. The
	// roots, the modules and the libraries the body uses are installed in one
	// step, after the built-ins are bounded, so they use the bounded ones too.
	function, err := v.body(ready)
	if err != nil {
		return Executed{}, err
	}
	parsed, err := v.parse(job.Input)
	if err != nil {
		return Executed{}, err
	}
	clock := newClock(limits.Timeout, func() { v.interrupt(timedOut(limits.Timeout)) })
	v.clock = clock
	answer := host{node: answers.Node, items: clock.items(answers), pair: answers.Pair, previous: answers.Previous, staticData: answers.StaticData, call: answers.Call, console: printed.write}
	if err := v.install(string(state), parsed, mode, answer); err != nil {
		return Executed{}, err
	}
	for _, id := range job.FileIDs {
		v.files[id] = true
	}
	call := invocation{v: v, clock: clock, function: function, mode: mode, count: job.count(), limits: limits}

	if mode == ModeComparator {
		text, err := call.order(ready.analysis.Returns)
		return Executed{Outputs: []string{text}, UserTime: clock.spent()}, err
	}
	if mode == ModeAllItems {
		text, _, err := call.run(ctx, 0, limits.MaxOutputBytes)
		if err != nil {
			return Executed{Outputs: []string{text}, UserTime: clock.spent()}, err
		}
		static, err := call.staticData()
		return Executed{Outputs: []string{text}, UserTime: clock.spent(), StaticData: static}, err
	}
	outputs := make([]string, 0, job.count())
	var failures []ItemFailure
	remaining := limits.MaxOutputBytes
	for index := range job.count() {
		if index > 0 && runner.betweenItems != nil {
			runner.betweenItems()
		}
		text, size, err := call.run(ctx, index, remaining)
		if err != nil {
			err = bounded(forItem(err, index))
			if !job.ContinueOnItemError || !itemScoped(err) {
				return Executed{Outputs: outputs, Failures: failures, UserTime: clock.spent()}, err
			}
			// A failed item becomes an error item downstream, so what it
			// says counts against the output like what it would have
			// returned.
			if remaining -= int64(len(err.Error())); remaining < 0 {
				return Executed{Outputs: outputs, Failures: failures, UserTime: clock.spent()}, outputTooLarge(limits)
			}
			failures = append(failures, ItemFailure{Index: index, Error: EncodeError(err)})
			outputs = append(outputs, "")
			continue
		}
		outputs = append(outputs, text)
		remaining -= size
	}
	static, err := call.staticData()
	return Executed{Outputs: outputs, Failures: failures, UserTime: clock.spent(), StaticData: static}, err
}

// Finish turns what Execute produced into the task's result, in the process
// that prepared the job: the returned items are decoded against the input's
// lineage and files, which never leave it. What came back is checked against
// the job's own limits first, so a worker cannot hand back more than its code
// could have, nor name a file or an item its input did not have. Files the
// code returned inline are stored last, through the job's helpers, once the
// whole result is known to be good; ctx is the execution's.
func (job Job) Finish(ctx context.Context, executed Executed, runErr error) (Result, error) {
	result := Result{UserTime: executed.UserTime}
	result.Console, result.ConsoleTruncated = job.console(executed)
	if job.Mode.orDefault() == ModeComparator {
		return job.finishOrder(result, executed, runErr)
	}
	eachItem := job.Mode.orDefault() == ModeEachItem
	if runErr != nil {
		// A per-item run that stopped keeps what the items before the failure
		// returned, which says how far it got.
		if eachItem && len(executed.Outputs) <= job.count() {
			decode := decoder{origins: job.Origins, files: job.ledger.knownFiles(job.Files)}
			for _, text := range executed.Outputs {
				if items, err := decode.decode(text, true); err == nil {
					result.Items = append(result.Items, items...)
				}
			}
		}
		return result, runErr
	}
	want := 1
	if eachItem {
		want = job.count()
	}
	if len(executed.Outputs) != want {
		return result, EngineFaultError(fmt.Sprintf("it returned %d results for %d calls", len(executed.Outputs), want))
	}
	var size, unpacked int64
	for _, text := range executed.Outputs {
		size, unpacked = size+int64(len(text)), unpacked+runmemory.Unpacked(text)
	}
	if size > job.Limits.MaxOutputBytes {
		return result, EngineFaultError(fmt.Sprintf("it returned %s of output, past the %s limit", byteSize(size), byteSize(job.Limits.MaxOutputBytes)))
	}
	if err := runmemory.Gather(ctx, unpacked); err != nil {
		return result, err
	}
	static, err := job.checkStaticData(executed.StaticData)
	if err != nil {
		return result, err
	}
	result.StaticData = static
	failed := make(map[int]*WireError, len(executed.Failures))
	for _, failure := range executed.Failures {
		if !eachItem || !job.ContinueOnItemError || failure.Index < 0 || failure.Index >= want || failure.Error == nil || executed.Outputs[failure.Index] != "" {
			return result, EngineFaultError("it reported a failed item that cannot have failed")
		}
		failed[failure.Index] = failure.Error
	}
	decode := decoder{origins: job.Origins, files: job.ledger.knownFiles(job.Files), maxInline: job.Limits.MaxHostCalls}
	for index, text := range executed.Outputs {
		if failure, ok := failed[index]; ok {
			result.Outcomes = append(result.Outcomes, ItemOutcome{Error: failure})
			continue
		}
		items, err := decode.decode(text, eachItem)
		if err != nil {
			// The code's own results were checked where it ran; one that fails
			// here was not the code's.
			return result, EngineFaultError("its result did not match its input: " + err.Error())
		}
		result.Items = append(result.Items, items...)
		if eachItem && job.ContinueOnItemError {
			result.Outcomes = append(result.Outcomes, ItemOutcome{Items: items})
		}
	}
	// The files given inline share the code's budget of host calls with the
	// helper calls it made: one budget per run, or per item in per-item
	// mode, where which item made a call is not known here, so the whole
	// run's calls and files are held to the budget of all its items.
	budget := job.Limits.MaxHostCalls
	if eachItem {
		budget *= max(job.count(), 1)
	}
	if calls := executed.HelperCalls; len(decode.pending)+calls > budget {
		return Result{UserTime: result.UserTime, Console: result.Console, ConsoleTruncated: result.ConsoleTruncated},
			EngineFaultError(fmt.Sprintf("it returned %d files inline after %d helper calls, more than its code's %d host calls", len(decode.pending), calls, budget))
	}
	if err := job.storeInline(ctx, decode.pending); err != nil {
		result.Items, result.Outcomes, result.StaticData = nil, nil, nil
		return result, err
	}
	return result, nil
}

// finishOrder takes a comparator's order, once it is known to be one: every
// input item exactly once, whatever a worker sent back.
func (job Job) finishOrder(result Result, executed Executed, runErr error) (Result, error) {
	if runErr != nil {
		return result, runErr
	}
	if len(executed.Outputs) != 1 {
		return result, EngineFaultError(fmt.Sprintf("it returned %d results for 1 call", len(executed.Outputs)))
	}
	order := []int{}
	if err := json.Unmarshal([]byte(executed.Outputs[0]), &order); err != nil || len(order) != job.count() {
		return result, EngineFaultError("its sort order does not name every item once")
	}
	placed := make([]bool, len(order))
	for _, index := range order {
		if index < 0 || index >= len(order) || placed[index] {
			return result, EngineFaultError("its sort order does not name every item once")
		}
		placed[index] = true
	}
	result.Order = order
	return result, nil
}

// console is what the code printed, held to the job's console limit again.
func (job Job) console(executed Executed) ([]ConsoleLine, bool) {
	kept := &console{limit: job.Limits.MaxConsoleBytes}
	for _, line := range executed.Console {
		if !kept.add(line.Level, line.Text, line.At) {
			break
		}
	}
	return kept.lines, executed.ConsoleTruncated || kept.truncated
}

// count is how many input items the job has.
func (job Job) count() int { return job.Count }

// itemScoped reports a failure that belongs to one item: what its code threw,
// or a value that is not an item. The VM is left as a successful item leaves
// it, so the next item can run. Everything else ends the run, an uncaught
// error included.
func itemScoped(err error) bool {
	var script *ScriptError
	if errors.As(err, &script) {
		return !script.Uncaught
	}
	return errors.Is(err, ErrInvalidReturn)
}

// The most of a thrown error a failure carries. Code can throw a message of
// any size, and a failure is stored with the node's run and shown in the
// editor, where the start of a message is what helps.
const (
	maxErrorText   = 4 << 10
	maxStackFrames = 32
)

// bounded cuts a thrown error down to what a failure carries.
func bounded(err error) error {
	var script *ScriptError
	if !errors.As(err, &script) {
		return err
	}
	if len(script.Message) > maxErrorText {
		script.Message = truncateText(script.Message, maxErrorText) + "…"
	}
	if len(script.Stack) > maxStackFrames {
		script.Stack = script.Stack[:maxStackFrames]
	}
	return err
}

// itemsOf is the node's item at index, or all with AllItems, with the files of each, or
// nil when there is none.
func itemsOf(roots Roots, name string, index int) ([]map[string]any, []map[string]workflow.BinaryRef) {
	if roots.Node == nil {
		return nil, nil
	}
	view, ok := roots.Node(name)
	switch {
	case !ok || index != AllItems && (index < 0 || index >= len(view.Items)):
		return nil, nil
	case view.Items == nil:
		return []map[string]any{}, nil
	case index != AllItems && view.Files != nil:
		return view.Items[index : index+1], view.Files[index : index+1]
	case index != AllItems:
		return view.Items[index : index+1], nil
	}
	return view.Items, view.Files
}

// noPreviousNode is an object whose fields read as undefined, as an expression's.
const noPreviousNode = "{}"

// hostFor answers what the code asks of the server, from the roots,
// recording in the job's ledger what the helpers hand out.
func hostFor(roots Roots, handedOut *ledger) Host {
	return Host{
		StaticData: handedOut.staticData(roots.Helpers),
		Call:       handedOut.call(roots.Helpers),
		Node: func(name string) (string, bool) {
			if roots.Node == nil {
				return "", false
			}
			view, ok := roots.Node(name)
			if !ok {
				return "", false
			}
			encoded, err := json.Marshal(struct {
				NodeView
				Count int `json:"count"`
			}{view, len(view.Items)})
			return string(encoded), err == nil
		},
		Items: func(name string, index int) (string, []string, bool) {
			items, refs := itemsOf(roots, name, index)
			if items == nil {
				return "", nil, false
			}
			files, filesOf, shown := filesOfView(refs)
			encoded, err := json.Marshal(struct {
				Items   []map[string]any        `json:"items"`
				Files   []map[string]wireBinary `json:"files,omitempty"`
				FilesOf []int                   `json:"filesOf,omitempty"`
			}{items, files, filesOf})
			if err != nil {
				return "", nil, false
			}
			handedOut.showed(shown)
			return string(encoded), sortedKeys(shown), true
		},
		Weigh: func(name string, index int) (memory int64) {
			items, refs := itemsOf(roots, name, index)
			for _, item := range items {
				memory += runmemory.InScript(item)
			}
			files, filesOf, _ := filesOfView(refs)
			for _, entry := range files {
				memory += runmemory.FilesInScript(len(entry))
			}
			memory += runmemory.FilesInScript(0) * int64(len(filesOf))
			return memory
		},
		Pair: func(name string, index int) (int, string) {
			if roots.Pair == nil {
				return -1, "item lineage is not available here"
			}
			return roots.Pair(name, index)
		},
		Previous: func(index int) string {
			if roots.Previous == nil {
				return noPreviousNode
			}
			previous := roots.Previous(index)
			if previous == nil {
				return noPreviousNode
			}
			encoded, err := json.Marshal(previous)
			if err != nil {
				return noPreviousNode
			}
			return string(encoded)
		},
	}
}

// invocation is one call of the user's code, with the clock running around
// exactly the part that runs it.
type invocation struct {
	v        *vm
	clock    *clock
	function value
	mode     Mode
	count    int
	limits   Limits
}

// run calls the code for one item (or all of them) and returns its result as
// JSON, with its size, which is what the output limit measures.
func (call invocation) run(ctx context.Context, index int, maxOutput int64) (string, int64, error) {
	if call.mode == ModeEachItem {
		// The code runs once per item, and each run has the whole budget of
		// helper calls, as each would if it were its own run.
		call.v.hostCalls, call.v.perItem = 0, true
	}
	call.clock.start()
	text, err := call.v.invoke(ctx, call.function, call.mode, index, call.count, maxOutput)
	exhausted := call.clock.stop()
	if err == nil && exhausted {
		err = timedOut(call.limits.Timeout)
	}
	if err != nil {
		return "", 0, err
	}
	size := int64(len(text))
	if size > maxOutput {
		return "", 0, outputTooLarge(call.limits)
	}
	inline, err := checkFiles(text, call.v.files, call.mode == ModeEachItem)
	if err != nil {
		return "", 0, err
	}
	// Each file given inline will be stored as a prepareBinaryData call
	// would store it, so it is charged as one.
	call.v.hostCalls += inline
	if inline > 0 && call.v.hostCalls > call.limits.MaxHostCalls {
		return "", 0, inlineHostCalls(call.limits.MaxHostCalls, call.mode == ModeEachItem)
	}
	return text, size, nil
}

// order sorts the input with a comparator, with the clock running around
// the sort, and returns the order as JSON. returns are the lines of the
// comparator's own return statements: once one has answered, which it was
// cannot be told, so a wrong answer is located only when there is one, and
// only when it is a value, since answering with nothing may be the
// comparator falling off its end.
func (call invocation) order(returns []int) (string, error) {
	where := ""
	if len(returns) == 1 {
		where = location(returns[0], -1)
	}
	call.clock.start()
	text, err := call.v.sortOrder(call.function, where)
	exhausted := call.clock.stop()
	if err == nil && exhausted {
		err = timedOut(call.limits.Timeout)
	}
	if err != nil {
		return "", err
	}
	if int64(len(text)) > call.limits.MaxOutputBytes {
		return "", outputTooLarge(call.limits)
	}
	return text, nil
}

// staticData writes back the static data the code was handed, as JSON. It
// runs the code's toJSON and getters, so it is charged like the result.
func (call invocation) staticData() (map[string]string, error) {
	call.clock.start()
	static, err := call.v.exportStaticData()
	exhausted := call.clock.stop()
	if err == nil && exhausted {
		err = timedOut(call.limits.Timeout)
	}
	return static, err
}

func outputTooLarge(limits Limits) error {
	return named(ErrOutputLimit, fmt.Sprintf("code produced more output than the %s limit allows", byteSize(limits.MaxOutputBytes)))
}

// forItem names the item a per-item failure happened on. An uncaught error
// may come from an earlier item's callback, so it names none.
func forItem(err error, index int) error {
	var script *ScriptError
	if errors.As(err, &script) {
		if !script.Uncaught {
			script.ItemIndex = index
		}
		return script
	}
	var invalid *LimitError
	if errors.As(err, &invalid) && errors.Is(invalid.Cause, ErrInvalidReturn) {
		invalid.Detail += location(0, index)
	}
	return err
}

func (runner *Runner) acquire(ctx context.Context) error {
	select {
	case runner.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (runner *Runner) release() { <-runner.slots }
