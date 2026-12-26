package engine

import (
	"context"
	"errors"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// runMemory counts the data one run holds in memory: what its nodes produced,
// all of which it keeps until it ends. A nil runMemory counts nothing.
type runMemory struct {
	// ctx is the run's, for waiting where a node's own has ended.
	ctx     context.Context
	account *runmemory.Account
	data    runmemory.Data
	kept    int64
	// counted is set once keep was asked about the output that the node ends
	// with. Then the run also said what its row takes to be saved.
	counted bool
	// came is set where the run came with much.
	came bool
	// texts is how long the texts of that row are, if keep measured them.
	texts rowTexts
	// items is set while a node is resolved item by item.
	items *itemRow
}

func runMemoryOf(ctx context.Context) *runMemory {
	account := runmemory.From(ctx)
	if account == nil {
		return nil
	}
	return &runMemory{ctx: ctx, account: account}
}

// step is ctx for a node to run under, and what it gathers there.
func (memory *runMemory) step(ctx context.Context) (context.Context, *runmemory.Step) {
	if memory == nil {
		return ctx, nil
	}
	return runmemory.Begin(ctx, memory.account)
}

// has notes the texts of an item that the run's account has already, so that they
// are not counted again when a step hands them on.
func (memory *runMemory) has(item workflow.Item) {
	if memory != nil {
		memory.came = true
		memory.data.Add(workflow.NodeOutput{{item}})
	}
}

// input counts the copy of its input that a node gets, which goes with the step.
func (memory *runMemory) input(ctx context.Context, input workflow.NodeInput) error {
	if memory == nil {
		return nil
	}
	size, large := int64(0), memory.came || memory.account.Large()
	for _, items := range input {
		if large || len(items) >= manyItems {
			size += runmemory.Copied(items)
		}
	}
	return runmemory.Gather(ctx, size)
}

// manyItems is a list whose copy is worth counting in a run that is small so far.
const manyItems = 500

// expressions counts what a node's expressions make while they work, and their
// results, which the node gathers for all its fields and items before it puts
// anything out.
func (memory *runMemory) expressions(ctx context.Context) *expression.Memory {
	if memory == nil {
		return nil
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	return &expression.Memory{
		Keep: func(result any, lent func(int64) int64) error {
			if text, is := result.(string); is && len(text) < 4<<10 {
				return nil
			}
			size := runmemory.Size(result)
			return gatherer.Add(size - lent(size))
		},
		Borrow: func(leave func() func(), bytes int64) (func(int64) int64, error) {
			return runmemory.Lend(runmemory.InPlace(ctx, leave), bytes)
		},
	}
}

// itemRow is the one row that all items of a node make: with the whole input,
// and what the items before gave.
type itemRow struct {
	input workflow.NodeInput
	// into is how long the input is, measured when it matters, and out the
	// output so far, of which origins is where its items come from.
	into, out, origins int64
}

// byItem is called before a node is resolved item by item, some of whose items
// may have given their output already.
func (memory *runMemory) byItem(input workflow.NodeInput, sofar workflow.NodeOutput) (done func()) {
	if memory == nil {
		return func() {}
	}
	memory.items = &itemRow{input: input}
	if memory.account.Large() {
		memory.items.out, memory.items.origins = outputText(sofar), originsText(sofar)
	}
	return func() { memory.items = nil }
}

// keep counts an output the run is about to hold, which it saves beside the
// input it was made from. The step that gathered it gives back what it took. An
// error means that there is no room, and the run must let go of the output.
// others is set for a node nothing follows: its output is also the run's, which
// is saved with that of the other nodes nothing follows.
func (memory *runMemory) keep(ctx context.Context, input workflow.NodeInput, output workflow.NodeOutput, others func() int64, step *runmemory.Step) error {
	if memory == nil {
		return nil
	}
	memory.texts = rowTexts{}
	before := itemRow{}
	if memory.items != nil {
		before = *memory.items
	}
	fresh, whole := memory.data.Add(output)
	ask := runmemory.Ask{Data: fresh, Back: step.Handed()}
	if memory.account.Would(max(fresh, whole)) {
		ask.Save = memory.rowSaving(input, output, others)
	}
	if err := memory.account.Need(ctx, ask); err != nil {
		memory.data.Forget()
		memory.account.Give(ask.Back)
		if memory.items != nil {
			memory.items.out, memory.items.origins = before.out, before.origins
		}
		return err
	}
	memory.kept, memory.counted = memory.kept+fresh, true
	return nil
}

func (memory *runMemory) rowSaving(input workflow.NodeInput, output workflow.NodeOutput, others func() int64) int64 {
	into, added := int64(0), addedOrigins(input, output)
	out, origins := outputText(output)+added, originsText(output)+added
	if row := memory.items; row != nil {
		if row.into == 0 {
			row.into = inputText(row.input)
		}
		row.out, row.origins = row.out+out, row.origins+origins
		into, out, origins = row.into, row.out, row.origins
	} else {
		into = inputText(input)
	}
	memory.texts = rowTexts{into, out, origins}
	saving := memory.account.Saving(into, out)
	if others != nil {
		saving = max(saving, memory.account.Saving(0, out+others()))
	}
	// Its console and answer are saved with it, and are not known yet.
	saving += saving / 32
	return saving
}

// hold counts an output that the run holds, unless keep was asked about it:
// what the runner made itself, such as the items of a tolerated failure.
func (memory *runMemory) hold(output workflow.NodeOutput) {
	if memory == nil || memory.counted {
		return
	}
	fresh, _ := memory.data.Add(output)
	memory.kept += fresh
	memory.account.Hold(fresh)
}

// row is asked before a node's row is handed over to be saved. One nobody asked
// about is a failure's, which holds the node's input. Where there is no room to
// save that, the row goes without it: it is the output of the nodes before.
func (memory *runMemory) row(run *NodeRun) {
	if memory == nil {
		return
	}
	counted := memory.counted
	memory.counted = false
	if counted && memory.texts.out > 0 {
		// Each item has its origin by now, which keep could only guess.
		run.texts = memory.texts
		run.texts.out += originsText(run.Output) - run.texts.origins
	}
	if counted || !memory.account.Large() {
		return
	}
	saving := memory.account.Saving(inputText(run.Input), outputText(run.Output))
	if memory.account.Take(memory.ctx, runmemory.Ask{Save: saving}) != nil {
		run.Input = nil
	}
}

// resumed counts what a run holds that goes on from a checkpoint.
func (memory *runMemory) resumed(checkpoint Checkpoint) {
	if memory == nil {
		return
	}
	for _, runs := range checkpoint.Runs {
		for _, output := range runs {
			fresh, _ := memory.data.Add(output)
			memory.kept += fresh
		}
	}
	if partial := checkpoint.Partial; partial != nil {
		fresh, _ := memory.data.Add(partial.Output)
		memory.kept += fresh
	}
	memory.account.Hold(memory.kept - checkpoint.taken)
}

// gave counts what the node that waited puts out. The run asked for that much with
// its checkpoint.
func (memory *runMemory) gave(output workflow.NodeOutput) {
	if memory != nil {
		fresh, _ := memory.data.Add(output)
		memory.kept += fresh
		memory.account.Hold(fresh)
	}
}

// pause is asked before a checkpoint is written, whose text the run holds until
// it is saved.
func (memory *runMemory) pause(checkpoint *Checkpoint) error {
	if memory == nil || !memory.account.Large() {
		return nil
	}
	text := checkpoint.text()
	text += text / 32 // It is an estimate, and what is written should fit.
	return memory.account.Take(memory.ctx, runmemory.Ask{Data: text, Save: memory.account.Saving(0, text) - text})
}

// saveCheckpoint waits until there is memory to write a checkpoint, whose text
// is among what the run holds already.
func saveCheckpoint(ctx context.Context, text int64) (done func()) {
	account := runmemory.From(ctx)
	return account.Save(account.Saving(0, text) - text)
}

// release gives back what the run kept, for one whose account goes on: a
// sub-workflow, whose caller counts what it was handed.
func (memory *runMemory) release() {
	if memory != nil {
		memory.account.Give(memory.kept)
		memory.kept = 0
	}
}

// turnedAway is the error of a run that is over because others hold the memory
// it needs. That is no failure of an item to go on past: run again later, the
// same item would do. A run that is too large by itself never gets further, and
// goes on without the data where its author wants that.
func (memory *runMemory) turnedAway() error {
	if memory == nil {
		return nil
	}
	return memory.account.TurnedAway()
}

// goesOn reports whether a node goes on past an error, as its settings say.
func (policy retry) goesOn(cause error) bool {
	return policy.onError != errorStop && !errors.Is(cause, runmemory.ErrBusy)
}

// keepFailed is keep for the items that stand in for the ones that failed, which
// may hold all that those had. Where there would never be room for that, they
// say what went wrong and leave it out.
func (memory *runMemory) keepFailed(ctx context.Context, input workflow.NodeInput, others func() int64, items func(withInput bool) workflow.NodeOutput) (workflow.NodeOutput, error) {
	for _, withInput := range []bool{true, false} {
		output := items(withInput)
		switch err := memory.keep(ctx, input, output, others, nil); {
		case err == nil:
			return output, nil
		case !runmemory.Refused(err) || errors.Is(err, runmemory.ErrBusy):
			return nil, err
		}
	}
	return items(false), nil
}

func inputText(input workflow.NodeInput) int64 {
	size := int64(0)
	for _, items := range input {
		size += runmemory.Text(items)
	}
	return size
}

func outputText(output workflow.NodeOutput) int64 {
	size := int64(0)
	for _, items := range output {
		size += runmemory.Text(items)
	}
	return size
}

// originsText is the part of outputText that says where the items come from.
func originsText(output workflow.NodeOutput) int64 {
	size := int64(0)
	for _, items := range output {
		for _, item := range items {
			size += runmemory.Origin(item.Paired)
		}
	}
	return size
}

// addedOrigins is about how long what the runner adds to the origins of a node's
// items will be, once it completes the node. An item without one takes over that
// of the item it was made from, if there are as many, and gets a new one if not.
// Several items made from one get a new one each that names that one (see
// anchorFanOuts).
func addedOrigins(input workflow.NodeInput, output workflow.NodeOutput) int64 {
	given, longest := 0, int64(0)
	for _, items := range input {
		given += len(items)
		for _, item := range items {
			longest = max(longest, runmemory.Origin(item.Paired))
		}
	}
	size := int64(0)
	for _, items := range output {
		same := len(items) == given && longest > 0
		for _, item := range items {
			switch {
			case item.Paired == nil && same:
				size += longest
			case item.Paired == nil || len(items) > given:
				size += newOrigin
			}
		}
	}
	return size
}

// newOrigin is about how long a new origin is, besides the one it names.
const newOrigin = 200

func outputsText(outputs map[string]workflow.NodeOutput) int64 {
	size := int64(0)
	for _, output := range outputs {
		size += outputText(output)
	}
	return size
}

// whole asks for the memory for the texts of a whole run, and with write waits
// until they can be written at once. It refuses a run that never could.
func (memory *runMemory) whole(result Result, rows, write bool) (done func(), err error) {
	if !memory.large() {
		return func() {}, nil
	}
	size := outputsText(result.Output)
	if rows {
		for _, run := range result.NodeRuns {
			texts := textsOf(run)
			size += texts.into + texts.out
		}
	}
	if write {
		size = memory.account.Saving(0, size)
	}
	if !write {
		// Whoever is answered from them holds them while the rows are saved. Once
		// those are, the answer is there as well, so nobody waits for this.
		if err := memory.account.TryTake(runmemory.Ask{Data: size}); err != nil {
			return func() {}, err
		}
		return func() { memory.account.Give(size) }, nil
	}
	if err := memory.account.TooMuch(size); err != nil {
		return func() {}, err
	}
	return memory.account.Save(size), nil
}

// large reports whether the run's data is counted.
func (memory *runMemory) large() bool { return memory != nil && memory.account.Large() }

// much reports whether a run holds so much that it is better written step by
// step than at once.
func (memory *runMemory) much() bool {
	return memory != nil && memory.account.Data() > atOnce
}

// atOnce is how much data a run is written with at once.
const atOnce = 5 << 20

// saveLarge waits until there is memory to write text. In between it and done
// nothing else may be asked for (see runmemory).
func saveLarge(ctx context.Context, input, output int64) (done func()) {
	account := runmemory.From(ctx)
	return account.Save(account.Saving(input, output))
}

// handOver is saveLarge for the text of what a node hands to another run. It
// can still be refused, and is then the node's error.
func handOver(ctx context.Context, call WorkflowCall) (done func(), err error) {
	account := runmemory.From(ctx)
	if !account.Large() {
		return func() {}, nil
	}
	saving := account.Saving(0, runmemory.Text(call.Items))
	if err := account.Take(ctx, runmemory.Ask{Save: saving}); err != nil {
		return nil, err
	}
	return account.Save(saving), nil
}

// rowTexts is about how long the texts of a row's input and of its output are.
// origins is the part of the output that says where its items come from.
type rowTexts struct{ into, out, origins int64 }

// textsOf measures them, unless the step already did.
func textsOf(run NodeRun) rowTexts {
	texts := run.texts
	if texts == (rowTexts{}) {
		texts = rowTexts{into: inputText(run.Input), out: outputText(run.Output)}
	}
	texts.out += int64(len(run.Response) + len(run.Console) + len(run.AILog))
	return texts
}

// rowBatch collects the rows of a large run that are saved together. A small
// run's are counted by their text once it is written, and all fit.
type rowBatch struct {
	account      *runmemory.Account
	saving, most int64
	rows         int
}

func newRowBatch(ctx context.Context) rowBatch {
	batch := rowBatch{account: runmemory.From(ctx)}
	if batch.account.Large() {
		batch.most = batch.account.Batch()
	}
	return batch
}

// add answers whether the row goes with those before it.
func (batch *rowBatch) add(run NodeRun) bool {
	if batch.most > 0 {
		texts := textsOf(run)
		saving := batch.account.Saving(texts.into, texts.out)
		if batch.rows > 0 && batch.saving+saving > batch.most {
			return false
		}
		batch.saving += saving
	}
	batch.rows++
	return true
}

// save waits until there is memory to render and write the batch.
func (batch *rowBatch) save() (done func()) { return batch.account.Save(batch.saving) }
