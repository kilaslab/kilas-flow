package engine

import (
	"context"
	"errors"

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
	// counted is set while the output about to be held is counted already.
	counted bool
	// saving is what the next row takes on its way to the database, asked for
	// with the output it holds.
	saving int64
}

func runMemoryOf(ctx context.Context) *runMemory {
	account := runmemory.From(ctx)
	if account == nil {
		return nil
	}
	return &runMemory{ctx: ctx, account: account}
}

// step is ctx for a node to run under, and what ends it.
func (memory *runMemory) step(ctx context.Context) (context.Context, func()) {
	if memory == nil {
		return ctx, func() {}
	}
	ctx, step := runmemory.Begin(ctx, memory.account)
	return ctx, step.End
}

// gatherer counts the results of a node's expressions, which it gathers for
// all its fields and items before it puts anything out.
func (memory *runMemory) gatherer(ctx context.Context) func(any) error {
	if memory == nil {
		return nil
	}
	return func(result any) error {
		if text, is := result.(string); is && len(text) < 4<<10 {
			return nil
		}
		return runmemory.Gather(ctx, runmemory.Size(result))
	}
}

// keep counts an output the run is about to hold and save beside the input it
// was made from. An error means that there is no room, and the run must let go
// of the output.
func (memory *runMemory) keep(ctx context.Context, input workflow.NodeInput, output workflow.NodeOutput) error {
	if memory == nil {
		return nil
	}
	fresh, whole := memory.data.Add(output)
	saving := int64(0)
	if memory.account.Would(max(fresh, whole)) {
		saving = memory.account.Saving(inputText(input), outputText(output))
	}
	if err := memory.account.Take(ctx, fresh, saving); err != nil {
		memory.data.Forget()
		return err
	}
	memory.kept, memory.counted = memory.kept+fresh, true
	memory.saving += saving
	return nil
}

// hold counts an output that the run holds, unless keep was asked about it:
// what the runner made itself, such as the items of a tolerated failure.
func (memory *runMemory) hold(output workflow.NodeOutput) {
	if memory == nil {
		return
	}
	if !memory.counted {
		fresh, _ := memory.data.Add(output)
		memory.kept += fresh
		memory.account.Hold(fresh, 0)
	}
	memory.counted = false
}

// row is asked before a node's row is handed over to be saved, and answers how
// much that takes. A row nobody asked for room for is a failure's, which holds
// the node's input. Where there is no room for that either, the row goes
// without it: it is the output of the nodes before.
func (memory *runMemory) row(run *NodeRun, saved bool) {
	if memory == nil {
		return
	}
	saving := memory.saving
	memory.saving = 0
	if saving == 0 && memory.account.Large() {
		saving = memory.account.Saving(inputText(run.Input), outputText(run.Output))
		if err := memory.account.Take(memory.ctx, 0, saving); err != nil {
			run.Input = nil
			saving = memory.account.Saving(0, outputText(run.Output))
			memory.account.Hold(0, saving)
		}
	}
	if !saved {
		// Whoever saves it asks then.
		memory.account.Give(0, saving)
		return
	}
	run.saving = saving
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
	memory.account.Hold(memory.kept, 0)
}

// pause is asked before a checkpoint is written.
func (memory *runMemory) pause(checkpoint *Checkpoint) error {
	if memory == nil || !memory.account.Large() {
		return nil
	}
	return memory.account.Take(memory.ctx, 0, memory.account.Saving(0, checkpoint.text()))
}

// release gives back what the run kept, for one whose account goes on: a
// sub-workflow, whose caller counts what it was handed.
func (memory *runMemory) release() {
	if memory != nil {
		memory.account.Give(memory.kept, 0)
		memory.kept = 0
	}
}

// refusedMemory reports whether err says that a run has no room for its data.
func refusedMemory(err error) bool {
	var tooMuch *runmemory.TooMuch
	return errors.As(err, &tooMuch) || errors.Is(err, runmemory.ErrBusy)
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

func outputsText(outputs map[string]workflow.NodeOutput) int64 {
	size := int64(0)
	for _, output := range outputs {
		size += outputText(output)
	}
	return size
}

// callText is how long the input of a called workflow is. A small run's is not
// worth measuring.
func callText(ctx context.Context, call WorkflowCall) int64 {
	if !runmemory.From(ctx).Large() {
		return 0
	}
	return runmemory.Text(call.Items)
}

// whole asks for the memory that the texts of a whole run take, and with write
// for that of writing them at once.
func (memory *runMemory) whole(result Result, rows, write bool) (done func(), err error) {
	if !memory.large() {
		return func() {}, nil
	}
	size := outputsText(result.Output)
	if rows {
		for _, run := range result.NodeRuns {
			size += inputText(run.Input) + outputText(run.Output)
		}
	}
	if write {
		size = memory.account.Saving(0, size)
	}
	if err := takeToSave(memory.ctx, memory.account, size); err != nil {
		return func() {}, err
	}
	return func() { memory.account.Give(0, size) }, nil
}

// large reports whether the run holds much data.
func (memory *runMemory) large() bool { return memory != nil && memory.account.Large() }

// saveLarge asks for the memory that writing text takes, for a write that has
// to happen once there is room. Only a text that can never fit is refused.
func saveLarge(ctx context.Context, input, output int64) (done func(), err error) {
	account := runmemory.From(ctx)
	saving := account.Saving(input, output)
	if !account.Would(saving) {
		return func() {}, nil
	}
	if err := takeToSave(ctx, account, saving); err != nil {
		return nil, err
	}
	return func() { account.Give(0, saving) }, nil
}

func takeToSave(ctx context.Context, account *runmemory.Account, saving int64) error {
	var tooMuch *runmemory.TooMuch
	err := account.Take(ctx, 0, saving)
	if errors.As(err, &tooMuch) {
		return err
	}
	if err != nil {
		account.Hold(0, saving)
	}
	return nil
}

// batchSaving is what the rows of one write take on their way to the database.
type batchSaving struct {
	account *runmemory.Account
	taken   int64
	rows    int
}

// largeRow is a row that asks before it is saved. The ones below it, of which a
// batch holds a few megabytes, are only counted.
const largeRow = 256 << 10

// add asks for the memory to save a row, which waits for other saves if it has
// to. It answers false where the rows before it have to be saved first: nobody
// waits for memory while they hold some that only they give back.
func (saving *batchSaving) add(ctx context.Context, run NodeRun) (ready bool, err error) {
	if !saving.account.Large() {
		saving.rows++
		return true, nil
	}
	input, output := inputText(run.Input), outputText(run.Output)
	size := saving.account.Saving(input, output)
	switch {
	case input+output < largeRow:
		saving.account.Hold(0, size)
	case saving.rows > 0:
		return false, nil
	default:
		if err := takeToSave(ctx, saving.account, size); err != nil {
			return false, err
		}
	}
	saving.taken += size
	saving.rows++
	return true, nil
}

// done gives it back.
func (saving *batchSaving) done() {
	saving.account.Give(0, saving.taken)
	saving.taken, saving.rows = 0, 0
}
