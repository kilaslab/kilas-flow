package engine

import (
	"context"
	"sync"
	"time"
)

// A run that is written after its answer would be missing from the history for
// a moment, and a script that calls a webhook and asks for its run next would
// not find it. So whoever reads the history has this process write down first
// what it has answered. With several processes, those of the others may still
// be up to fastFlushEvery behind.

// catchUpLimit bounds the wait of a reader. A database that is slower than that
// is read as it stands.
const catchUpLimit = 500 * time.Millisecond

// CatchUp returns once every run of the tenant that this process has answered
// is in the history, or catchUpLimit has passed.
func (service *Service) CatchUp(ctx context.Context, tenantID string) {
	if service.fast == nil && service.inline == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, catchUpLimit)
	defer cancel()
	for _, handedOver := range service.unwritten.answered(tenantID) {
		select {
		case <-handedOver:
		case <-ctx.Done():
			return
		}
	}
	if service.fast != nil {
		service.fast.recorder.catchUp(ctx)
	}
	if service.inline != nil {
		service.inline.recorder.catchUp(ctx)
	}
}

// unwrittenRuns are the runs that have no row and are not with a recorder yet.
type unwrittenRuns struct {
	mu   sync.Mutex
	runs map[*FastRun]unwrittenRun
}

type unwrittenRun struct {
	tenantID string
	// handedOver is closed once the run has its row, or a recorder has it.
	handedOver chan struct{}
}

func (unwritten *unwrittenRuns) add(run *FastRun, tenantID string) {
	unwritten.mu.Lock()
	defer unwritten.mu.Unlock()
	if unwritten.runs == nil {
		unwritten.runs = map[*FastRun]unwrittenRun{}
	}
	unwritten.runs[run] = unwrittenRun{tenantID: tenantID, handedOver: make(chan struct{})}
}

// handedOver may be called again for the same run.
func (unwritten *unwrittenRuns) handedOver(run *FastRun) {
	unwritten.mu.Lock()
	defer unwritten.mu.Unlock()
	if entry, found := unwritten.runs[run]; found {
		close(entry.handedOver)
		delete(unwritten.runs, run)
	}
}

// answered are those of the tenant whose caller has its answer.
func (unwritten *unwrittenRuns) answered(tenantID string) []<-chan struct{} {
	unwritten.mu.Lock()
	defer unwritten.mu.Unlock()
	var found []<-chan struct{}
	for run, entry := range unwritten.runs {
		if entry.tenantID == tenantID && run.callerKnows() {
			found = append(found, entry.handedOver)
		}
	}
	return found
}

// callerKnows reports whether whoever called has been answered.
func (run *FastRun) callerKnows() bool {
	select {
	case <-run.done:
		return true
	default:
		return run.hasAnswered()
	}
}

// catchUp writes what is pending now, and returns once it is stored or given
// up on, or ctx has ended.
func (recorder *fastRecorder) catchUp(ctx context.Context) {
	defer context.AfterFunc(ctx, func() {
		recorder.mu.Lock()
		defer recorder.mu.Unlock()
		recorder.room.Broadcast()
	})()
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	target := recorder.settled + uint64(len(recorder.pending))
	if recorder.settled == target || recorder.closed {
		return
	}
	recorder.wanted = max(recorder.wanted, target)
	recorder.wake()
	for recorder.settled < target && !recorder.closed && ctx.Err() == nil {
		recorder.room.Wait()
	}
}
