package engine

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A run that other large runs leave no memory for (runmemory.ErrBusy) would go
// through later. One from the queue goes back there and starts again, unless it did
// something outside itself that would then happen twice (see effects.go). One that
// went on after a wait goes on from there again.
//
// It begins once there is room for all that it had and was refused, so two of them
// do not turn each other away again and again: at the latest each is alone.

// turnedAwayFor is for how long a run starts again, from the first time on. Then it
// fails: what is in its way may never end. It is a variable for tests.
var turnedAwayFor = 30 * time.Minute

// turnedAway has the runs that were turned away and are not over yet.
type turnedAway struct {
	mu   sync.Mutex
	runs map[string]turnedAwayRun
}

type turnedAwayRun struct {
	// first is when it was turned away first, and need what it takes to go through,
	// as far as it is known.
	first time.Time
	need  int64
}

// again notes that a run was turned away, and reports whether it may start again.
func (away *turnedAway) again(id string, need int64) bool {
	away.mu.Lock()
	defer away.mu.Unlock()
	now := time.Now()
	run, known := away.runs[id]
	if !known {
		for id, other := range away.runs {
			if now.Sub(other.first) > 2*turnedAwayFor {
				// Another process ended it, or it was cancelled in the queue.
				delete(away.runs, id)
			}
		}
		if away.runs == nil {
			away.runs = map[string]turnedAwayRun{}
		}
		run.first = now
	}
	run.need = max(run.need, need)
	away.runs[id] = run
	return now.Sub(run.first) < turnedAwayFor
}

// of is what is known of a run, or nothing.
func (away *turnedAway) of(id string) turnedAwayRun {
	away.mu.Lock()
	defer away.mu.Unlock()
	return away.runs[id]
}

// over forgets a run that has ended, or waits for something else now.
func (away *turnedAway) over(id string) {
	away.mu.Lock()
	defer away.mu.Unlock()
	delete(away.runs, id)
}

// startsAgain reports whether a run that ended with err goes back to the queue.
func (service *Service) startsAgain(ctx context.Context, record execution.Record, err error, acted *atomic.Bool) bool {
	return errors.Is(err, runmemory.ErrBusy) && !acted.Load() && ctx.Err() == nil &&
		service.turnedAway.again(record.ID, runmemory.From(ctx).Missed())
}

// wentBack tells who watches a run that it is in the queue again, and that they may
// drop what they saw of it.
func (service *Service) wentBack(record execution.Record) {
	service.log.Info("a run starts again once other large runs leave it the memory", "execution", record.ID, "workflow", record.WorkflowID)
	service.publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		Type: events.ExecutionStarted, Status: execution.StatusQueued, Data: events.RecoveredStartData(),
	})
}

// noting has acted set before the run does something that must not happen twice. An
// answer to a caller is that too.
func (request *Request) noting(acted *atomic.Bool) {
	act := func() { acted.Store(true) }
	request.BeforeEffects = func(context.Context) error { act(); return nil }
	if request.Binaries != nil {
		request.Binaries = &notingBinaries{BinaryStore: request.Binaries, act: act}
	}
	if next := request.Events; next != nil {
		request.Events = func(event NodeEvent) {
			if event.Name == ResponseEventName || event.Name == ChatMessageEventName {
				act()
			}
			next(event)
		}
	}
}

type notingBinaries struct {
	BinaryStore
	act func()
}

func (binaries *notingBinaries) Put(name, mediaType string, body io.Reader) (workflow.BinaryRef, error) {
	binaries.act()
	return binaries.BinaryStore.Put(name, mediaType, body)
}
