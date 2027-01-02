package engine

import (
	"context"
	"errors"
	"slices"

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
	// rows is how many runs of nodes it holds, and before how many it came with
	// from a checkpoint.
	rows, before int64
	// counted is set once keep was asked about the output that the node ends
	// with. Then the run also said what its row takes to be saved.
	counted bool
	// bare is set where the row is to be saved without the node's input.
	bare bool
	// came is set where the run came with much.
	came bool
	// texts is how long the texts of that row are, if keep measured them.
	texts rowTexts
	// measured are the lists that were measured last. What one node puts out is what
	// the next one gets.
	measured []measuredItems
	// items is set while a node is resolved item by item.
	items *itemRow
	// unasked is what stands in for failed items that there was no room for.
	unasked int64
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
	// output so far.
	into, out int64
}

// room is how long the input is.
func (row *itemRow) room(memory *runMemory) int64 {
	if row.into == 0 {
		row.into = memory.inputRoom(row.input)
	}
	return row.into
}

// byItem is called before a node is resolved item by item, some of whose items
// may have given their output already.
func (memory *runMemory) byItem(input workflow.NodeInput, sofar workflow.NodeOutput) (done func()) {
	if memory == nil {
		return func() {}
	}
	memory.items = &itemRow{input: input}
	if memory.account.Large() {
		memory.items.out = memory.roomOf(sofar)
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
	return memory.keepFor(ctx, input, output, others, runmemory.Ask{Back: step.Handed()})
}

// keepFor is keep with an ask that says what the run lets go of.
func (memory *runMemory) keepFor(ctx context.Context, input workflow.NodeInput, output workflow.NodeOutput, others func() int64, ask runmemory.Ask) error {
	memory.texts = rowTexts{}
	sofar := int64(0)
	if memory.items != nil {
		sofar = memory.items.out
	}
	fresh, whole := memory.data.Add(output)
	ask.Data = fresh
	if memory.account.Would(max(fresh, whole)) {
		ask.Save = memory.rowSaving(input, output, others)
	}
	if err := memory.account.Need(ctx, ask); err != nil {
		memory.data.Forget()
		memory.measured = nil // It holds the output.
		memory.account.Give(ask.Back)
		if memory.items != nil {
			memory.items.out = sofar
		}
		return err
	}
	memory.kept, memory.counted = memory.kept+fresh, true
	return nil
}

func (memory *runMemory) rowSaving(input workflow.NodeInput, output workflow.NodeOutput, others func() int64) int64 {
	into, out := int64(0), memory.roomOf(output)
	if row := memory.items; row != nil {
		row.out += out
		into, out = row.room(memory), row.out
	} else {
		into = memory.inputRoom(input)
	}
	memory.texts = rowTexts{into, out}
	return memory.savingOf(memory.texts, others)
}

func (memory *runMemory) savingOf(texts rowTexts, others func() int64) int64 {
	saving := memory.account.Saving(texts.into, texts.out)
	if others != nil {
		saving = max(saving, memory.account.Saving(0, texts.out+others()))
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

// ends is an error for a node's output that keep let in and that would end the server
// when it is saved: by now the items say where they come from, which for small rows that
// went through several steps which each make many of one is most of their text.
func (memory *runMemory) ends(input workflow.NodeInput, output workflow.NodeOutput, others func() int64) error {
	if memory == nil || !memory.counted || memory.texts == (rowTexts{}) {
		return nil
	}
	if memory.bare {
		input = nil
	}
	texts := memory.texts.withOrigins(input, output)
	saving := memory.account.Saving(texts.into, texts.out)
	if others != nil {
		saving = max(saving, memory.account.Saving(0, texts.out+others()))
	}
	err := memory.account.Need(memory.ctx, runmemory.Ask{Save: saving, Spare: runmemory.BesideSave})
	if err != nil {
		// The row goes without them.
		memory.texts = rowTexts{}
	}
	return err
}

// withOrigins adds where the items come from, which the save counts in full.
func (texts rowTexts) withOrigins(input workflow.NodeInput, output workflow.NodeOutput) rowTexts {
	for _, items := range input {
		texts.into += runmemory.Origins(items)
	}
	for _, items := range output {
		texts.out += runmemory.Origins(items)
	}
	return texts
}

// runRowBytes is what a run keeps of one run of a node besides its items: its row, the
// lists of its input and output, and its place in the run's records. Where steps
// branch and meet again, a few dozen of them make millions of runs.
const runRowBytes = 1536

// waitedRowBytes is what it keeps of one from before a wait: the lists of its output.
// The row itself was saved with the checkpoint.
const waitedRowBytes = 640

// rowsSize is what a run is counted for its rows, in steps: an ordinary run has a
// few dozen, which is nothing, and no row of a longer one has to wait for the count
// of all runs.
func rowsSize(before, rows int64) int64 {
	const together = 256
	counted := max(0, (before+rows)/together-3) * together
	waited := min(counted, before)
	return waited*waitedRowBytes + (counted-waited)*runRowBytes
}

// row is asked before a node's row is handed over to be saved. One nobody asked
// about is a failure's, which holds the node's input. Where there is no room to
// save that, the row goes without it: it is the output of the nodes before.
func (memory *runMemory) row(run *NodeRun) {
	if memory == nil {
		return
	}
	memory.rows++
	if size := rowsSize(memory.before, memory.rows) - rowsSize(memory.before, memory.rows-1); size > 0 {
		memory.kept += size
		memory.account.Hold(size)
	}
	counted := memory.counted
	if memory.bare {
		run.Input = nil
	}
	memory.counted, memory.bare = false, false
	if counted && memory.texts != (rowTexts{}) {
		// Each item has its origin by now, and the save counts them in full.
		run.texts = memory.texts.withOrigins(run.Input, run.Output)
	}
	if counted || !memory.account.Large() {
		return
	}
	saving := memory.account.Saving(memory.inputRoom(run.Input), memory.roomOf(run.Output))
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
			memory.before++
		}
	}
	memory.kept += rowsSize(memory.before, 0)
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
	return memory.account.Need(memory.ctx, runmemory.Ask{Data: text, Save: memory.account.Saving(0, text) - text})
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
// say what went wrong and leave it out, and may take what the server has beside what
// runs may: the run was let in with the items that they stand for. size is what making
// them takes.
func (memory *runMemory) keepFailed(ctx context.Context, input workflow.NodeInput, others func() int64, size func(withInput bool) madeSize, items func(withInput bool) workflow.NodeOutput) (workflow.NodeOutput, error) {
	if memory == nil {
		return items(true), nil
	}
	var err error
	try := func(withInput bool, made madeSize, spare int64) (output workflow.NodeOutput) {
		making, step := memory.step(ctx)
		defer step.End()
		if err = memory.make(making, input, made, others, spare); err == nil {
			output = items(withInput)
			err = memory.keepFor(ctx, input, output, others, runmemory.Ask{Back: step.Handed(), Spare: spare})
		}
		return output
	}
	for _, withInput := range []bool{true, false} {
		if output := try(withInput, size(withInput), 0); err == nil {
			return output, nil
		}
		if !runmemory.Refused(err) || errors.Is(err, runmemory.ErrBusy) {
			return nil, err
		}
	}
	// The input is the output of the nodes before, and there is no room to save it again.
	memory.bare, input = true, nil
	if memory.items != nil {
		memory.items.input, memory.items.into = nil, 0
	}
	made := size(false)
	// At 256 MB, 64,000 whose count came to 183 MB went through, and 68,000 with 194 MB
	// ended the server now and then.
	if output := try(false, made, max(runmemory.BesideSave, memory.account.Container()*3/10)); err == nil {
		return output, nil
	}
	if !runmemory.Refused(err) || errors.Is(err, runmemory.ErrBusy) {
		return nil, err
	}
	// A run that is full goes on past a few failures all the same.
	if memory.unasked += made.data; memory.unasked > mostUnasked {
		return nil, err
	}
	return items(false), nil
}

// mostUnasked is what a run may have without room for it, for the items that stand in for
// failed ones.
const mostUnasked = 1 << 20

// madeSize is what items take that the runner makes itself, and their text.
type madeSize struct{ data, text int64 }

// make is asked before an output is made, for it and for its save. Runs that asked for the
// save once they have the output would wait for each other.
func (memory *runMemory) make(ctx context.Context, input workflow.NodeInput, made madeSize, others func() int64, spare int64) error {
	if memory == nil {
		return nil
	}
	ask := runmemory.Ask{Data: made.data, Spare: spare}
	if memory.account.Would(made.data) {
		into := int64(0)
		if row := memory.items; row == nil {
			into = memory.inputRoom(input)
		} else {
			into, made.text = row.room(memory), row.out+made.text
		}
		ask.Save = memory.savingOf(rowTexts{into, made.text}, others)
	}
	return runmemory.GatherFor(ctx, ask)
}

// failedItems is what the items take that errorItem makes of some: a few thousand
// pictures that could not be read take more than what they failed on.
func failedItems(node workflow.IRNode, items []workflow.Item, cause error, withInput bool) (made madeSize) {
	var whole *BatchFailure
	if errors.As(cause, &whole) && len(items) > 1 {
		items = items[:1] // One stands in for all of them.
	}
	if len(items) == 0 {
		return made
	}
	// All are alike but for the input, and a long message is there once.
	var held runmemory.Data
	one := []workflow.Item{errorItem(node, workflow.Item{}, cause, false)}
	first, _ := held.Add(workflow.NodeOutput{one})
	next, _ := held.Add(workflow.NodeOutput{{errorItem(node, workflow.Item{}, cause, false)}})
	made = madeSize{first + int64(len(items)-1)*next, int64(len(items)) * runmemory.Room(one)}
	if withInput {
		made.data += runmemory.Copied(items)
		made.text += runmemory.Room(items)
	}
	return made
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

// measuredItems is a list with its runmemory.Room. Nobody may put other data into the
// items of a list that a node has put out.
type measuredItems struct {
	// data is that of the items, and not the list itself: what the step put there about
	// where each came from is not what the run keeps.
	data []map[string]any
	room int64
}

// mostMeasured is how many lists are looked at for the one to measure.
const mostMeasured = 8

// roomOf and inputRoom are what is set aside for those texts before the run goes on.
func (memory *runMemory) roomOf(output workflow.NodeOutput) int64 {
	size := int64(0)
	for _, items := range output {
		size += memory.room(items)
	}
	return size
}

func (memory *runMemory) inputRoom(input workflow.NodeInput) int64 {
	size := int64(0)
	for _, items := range input {
		size += memory.room(items)
	}
	return size
}

func (memory *runMemory) room(items []workflow.Item) int64 {
	if len(items) == 0 {
		return 0
	}
	for _, known := range memory.measured {
		if runmemory.Same(known.data, items) {
			return known.room
		}
	}
	room := runmemory.Room(items)
	if len(memory.measured) >= mostMeasured {
		memory.measured = slices.Delete(memory.measured, 0, 1)
	}
	data := make([]map[string]any, len(items))
	for index := range items {
		data[index] = items[index].JSON
	}
	memory.measured = append(memory.measured, measuredItems{data, room})
	return room
}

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
type rowTexts struct{ into, out int64 }

// textsOf measures them, unless the step already did.
func textsOf(run NodeRun) rowTexts {
	texts := run.texts
	if texts == (rowTexts{}) {
		texts = rowTexts{inputText(run.Input), outputText(run.Output)}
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
