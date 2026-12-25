package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A run from the queue gets the memory for what it starts with before it begins:
// for its input, and after a wait for its checkpoint. Whoever queued it was told
// that it is accepted, so it does not fail because others have the memory just
// then. It goes back to where it was in the queue, and until there is room for it
// this process claims only runs that start with little.

const (
	// lightRun is how much text a run may start with that never goes back. Whatever
	// is in it, it takes less than what a small run may have.
	lightRun = 16 << 10
	// longestShortage is how long only light runs are claimed at most, in case
	// another process took the run that waits for room.
	longestShortage = 10 * time.Second
	// knownNeeds is of how many runs that went back it is known what they need.
	knownNeeds = 1000
)

// errNotNow is a run that goes back to the queue.
var errNotNow = errors.New("other large runs hold the memory that this one starts with")

// shortage is set while a run waits in the queue for memory.
type shortage struct {
	mu    sync.Mutex
	until time.Time
	// needs is what runs that went back need, which takes reading their data.
	needs map[string]int64
}

func (shortage *shortage) now() bool {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	return time.Now().Before(shortage.until)
}

func (shortage *shortage) begin(executionID string, need int64) {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	shortage.until = time.Now().Add(longestShortage)
	if shortage.needs == nil || len(shortage.needs) >= knownNeeds {
		shortage.needs = map[string]int64{}
	}
	shortage.needs[executionID] = need
}

func (shortage *shortage) end() {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	shortage.until = time.Time{}
}

// need is what a run needed when it went back, or 0. It is asked once.
func (shortage *shortage) need(executionID string) int64 {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	defer delete(shortage.needs, executionID)
	return shortage.needs[executionID]
}

// admission is what a run got before it began.
type admission struct {
	// input is what is counted for its input, which it keeps.
	input int64
	// checkpoint is the text it goes on from, and taken what is counted for that
	// until it is read.
	checkpoint json.RawMessage
	taken      int64
	// refused is why the run fails: it needs more than there is.
	refused error
}

// admit takes the memory for what a claimed run starts with. It answers errNotNow
// with what the run needs when others have the memory.
func (service *Service) admit(ctx context.Context, record execution.Record, wait *repository.Wait) (admitted admission, need int64, err error) {
	account := runmemory.From(ctx)
	admitted.input = inputBytes(record.Input)
	if wait == nil {
		if admitted.input == 0 {
			return admitted, 0, nil
		}
		if len(record.Input) <= lightRun {
			account.Hold(admitted.input)
			return admitted, 0, nil
		}
		err := account.Start(admitted.input)
		if errors.Is(err, runmemory.ErrBusy) {
			return admitted, runmemory.StartNeeds * admitted.input, errNotNow
		}
		admitted.refused = err
		return admitted, 0, nil
	}
	texts := wait.CheckpointBytes + int64(len(wait.ResumeOutput))
	light := texts <= lightRun && len(record.Input) <= lightRun
	held := readCopies * texts
	if known := service.shortage.need(record.ID); known > held {
		held, err = known, account.GoOn(runmemory.Ask{Data: known}, known)
	} else if light {
		account.Hold(held)
	} else {
		err = account.TryTake(runmemory.Ask{Data: held})
	}
	if errors.Is(err, runmemory.ErrBusy) {
		return admitted, held, errNotNow
	}
	if err != nil {
		admitted.refused = fmt.Errorf("node %q cannot go on: %w", wait.NodeID, err)
		return admitted, 0, nil
	}
	if admitted.checkpoint, err = service.executions.WaitCheckpoint(ctx, wait.ID); err != nil {
		account.Give(held)
		return admitted, 0, fmt.Errorf("load resume state: %w", err)
	}
	// Many small values take far more than their text. The node that waited copies
	// those it got, for its row and for the next node, which copies them again.
	values := runmemory.Unpacked(admitted.checkpoint)
	need = max(readCopies*texts, (readCopies-1)*int64(len(admitted.checkpoint))+int64(len(wait.ResumeOutput))+
		3*values+2*runmemory.Unpacked(wait.ResumeOutput)) + admitted.input
	most := max(need, texts+admitted.input+6*values)
	if light {
		account.Hold(need - held)
	} else if errors.Is(account.GoOn(runmemory.Ask{Data: need, Back: held}, most), runmemory.ErrBusy) {
		account.Give(held)
		return admission{}, most, errNotNow
	}
	admitted.taken = need - admitted.input
	return admitted, 0, nil
}

// putBack returns a claimed run that has not begun to the queue until there is
// room for it. It reports false when the run is to be cancelled instead.
func (service *Service) putBack(ctx context.Context, record execution.Record, need int64) (bool, error) {
	tenant := repository.TenantScope{ID: record.TenantID}
	back, err := service.executions.PutBack(ctx, tenant, record)
	if err != nil {
		return true, err
	}
	if !back {
		_, cancelling, err := service.executions.ExecutionState(ctx, tenant, record.ID)
		return !cancelling, err
	}
	service.log.Debug("a run waits in the queue for memory", "execution", record.ID, "workflow", record.WorkflowID)
	service.shortage.begin(record.ID, need)
	service.memory.WhenRoom(need, func() {
		service.shortage.end()
		service.Wake()
	})
	return true, nil
}
