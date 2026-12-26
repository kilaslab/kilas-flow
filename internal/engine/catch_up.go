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

const (
	// catchUpLimit bounds the wait of a reader. A database that is slower than
	// that is read as it stands.
	catchUpLimit = 500 * time.Millisecond
	// catchUpAnswered bounds its wait for runs that go on after their answer.
	// Most end at once; one that works on is not waited for.
	catchUpAnswered = 50 * time.Millisecond
)

// CatchUp returns once every run of the tenant that this process has answered
// is in the history, or catchUpLimit has passed. A run that still works after
// its answer is not waited for longer than catchUpAnswered.
func (service *Service) CatchUp(ctx context.Context, tenantID string) {
	if service.fast == nil && service.inline == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, catchUpLimit)
	defer cancel()
	ended, going := service.unwritten.answered(tenantID)
	await(ctx, ended)
	if len(going) > 0 {
		briefly, cancel := context.WithTimeout(ctx, catchUpAnswered)
		defer cancel()
		await(briefly, going)
	}
	if service.fast != nil {
		service.fast.recorder.catchUp(ctx)
	}
	if service.inline != nil {
		service.inline.recorder.catchUp(ctx)
	}
}

func await(ctx context.Context, signals []<-chan struct{}) {
	for _, signal := range signals {
		select {
		case <-signal:
		case <-ctx.Done():
			return
		}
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

// each names the tenant's runs that have no row and are not with a recorder yet.
func (unwritten *unwrittenRuns) each(tenantID string, name func(executionID string)) {
	unwritten.mu.Lock()
	defer unwritten.mu.Unlock()
	for run, entry := range unwritten.runs {
		if entry.tenantID == tenantID {
			name(run.ID)
		}
	}
}

// each names the tenant's runs that wait to be written and have no row until then.
// Those being written now may be in the database's count already, so they are left
// out: a tenant is not refused for a run that was counted twice.
func (recorder *fastRecorder) each(tenantID string, name func(executionID string)) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	for _, entry := range recorder.pending[recorder.writing:] {
		if record := entry.run.Record; record.TenantID == tenantID && !entry.prompt() && !entry.run.Withdrawn {
			name(record.ID)
		}
	}
}

// answered are those of the tenant whose caller has its answer: the ones that
// have ended, and the ones that go on.
func (unwritten *unwrittenRuns) answered(tenantID string) (ended, going []<-chan struct{}) {
	unwritten.mu.Lock()
	defer unwritten.mu.Unlock()
	for run, entry := range unwritten.runs {
		if entry.tenantID != tenantID {
			continue
		}
		select {
		case <-run.done:
			ended = append(ended, entry.handedOver)
		default:
			if run.hasAnswered() {
				going = append(going, entry.handedOver)
			}
		}
	}
	return ended, going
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
