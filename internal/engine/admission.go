package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A run from the queue gets the memory for what it starts with before it begins:
// for its input, and after a wait for its checkpoint. Whoever queued it was told
// that it is accepted, so it does not fail because others have the memory just
// then. It goes back to where it was in the queue, and this process passes over it
// until there is room for it. Whatever else is in the queue goes on. One that is
// turned away later on goes back as well, if it may start again (see startsAgain).
//
// Runs that begin meanwhile could keep the memory taken for good. So room is made
// for a run that has waited for long (see makeRoom).

const (
	// lightRun is how much text a run may start with that never goes back. Whatever
	// is in it, it takes about what a small run may have.
	lightRun = 16 << 10
	// smallRun is what a run may take that asks nobody.
	smallRun = 1 << 20
	// mostWaiting is how many runs are known to wait. With more, only light runs are
	// claimed, so that those in the queue are not all read again and again.
	mostWaiting = 1000
	// toldFor is how long a run is known after it was told that there is room.
	// Another process may have claimed it.
	toldFor = time.Minute
)

// They are variables for tests, which would wait for them.
var (
	// roomAfter is how long a run waits before room is made for it, and roomFor how
	// long that lasts at most.
	roomAfter = 30 * time.Second
	roomFor   = 30 * time.Second
)

// errNotNow is a run that goes back to the queue.
var errNotNow = errors.New("other large runs hold the memory that this one starts with")

// shortage has the runs that this process put back.
type shortage struct {
	mu   sync.Mutex
	runs map[string]*putBackRun
}

type putBackRun struct {
	id        string
	tenant    repository.TenantScope
	recovered bool
	// need is what it takes to start it, which takes reading its data, and since is
	// when it was put back first.
	need  int64
	since time.Time
	// told is when there was room for it.
	told time.Time
	// room is sent to then, and over is closed when it is known no more.
	room chan struct{}
	over chan struct{}
}

// claimOf is which runs to claim: all but those that wait.
func (shortage *shortage) claimOf() (of repository.ClaimOf) {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	for id, run := range shortage.runs {
		if run.told.IsZero() {
			of.Except = append(of.Except, id)
		}
	}
	if len(of.Except) >= mostWaiting {
		return repository.ClaimOf{Text: lightRun}
	}
	return of
}

// add notes that a run was put back. since is when it was before, if it began since.
func (shortage *shortage) add(record execution.Record, need int64, since time.Time) *putBackRun {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	now := time.Now()
	for id, run := range shortage.runs {
		if !run.told.IsZero() && now.Sub(run.told) > toldFor {
			shortage.forget(id)
		}
	}
	run := shortage.runs[record.ID]
	if run == nil {
		if since.IsZero() {
			since = now
		}
		run = &putBackRun{id: record.ID, tenant: repository.TenantScope{ID: record.TenantID}, since: since, room: make(chan struct{}, 1), over: make(chan struct{})}
		if shortage.runs == nil {
			shortage.runs = map[string]*putBackRun{}
		}
		shortage.runs[record.ID] = run
	}
	run.need, run.recovered, run.told = need, record.Recovered, time.Time{}
	return run
}

// tell notes that there is room for a run, if it still waits. It may have begun and have
// been put back once more since the caller noted it, and what is known of it then counts.
func (shortage *shortage) tell(id string) {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	run := shortage.runs[id]
	if run == nil {
		return
	}
	run.told = time.Now()
	select {
	case run.room <- struct{}{}:
	default:
	}
}

// done forgets a run that began, or that is over.
func (shortage *shortage) done(id string) {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	shortage.forget(id)
}

func (shortage *shortage) forget(id string) {
	if run := shortage.runs[id]; run != nil {
		close(run.over)
		delete(shortage.runs, id)
	}
}

// need is what a run needed when it was put back, or 0.
func (shortage *shortage) need(id string) int64 {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	if run := shortage.runs[id]; run != nil {
		return run.need
	}
	return 0
}

// longest is the run that waits for longest, and for how long, or nil.
func (shortage *shortage) longest() (longest *putBackRun, waited time.Duration) {
	shortage.mu.Lock()
	defer shortage.mu.Unlock()
	for _, run := range shortage.runs {
		if run.told.IsZero() && (longest == nil || run.since.Before(longest.since)) {
			longest = run
		}
	}
	if longest != nil {
		waited = time.Since(longest.since)
	}
	return longest, waited
}

// makeRoom sees to it that every run that was put back begins at some time, however
// many others come. Once one has waited for a while, those that begin to hold much
// wait instead: for a third of the time that it has waited, and roomFor at most. Then
// they go on for twice as long, since a run that has the memory may take hours.
func (service *Service) makeRoom(claimCtx, runCtx context.Context) {
	look := time.NewTicker(min(time.Second, roomAfter/4))
	defer look.Stop()
	var worker atomic.Bool
	var next time.Time
	for {
		select {
		case <-claimCtx.Done():
			return
		case <-look.C:
		}
		run, waited := service.shortage.longest()
		if run == nil || waited < roomAfter || time.Now().Before(next) {
			continue
		}
		// Another process may have it by now.
		status, cancelling, err := service.executions.ExecutionState(claimCtx, run.tenant, run.id)
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			continue
		}
		if waits := status == execution.StatusQueued || run.recovered && status == execution.StatusRunning; err != nil || cancelling || !waits {
			service.memory.NoRoom(run.id)
			service.shortage.done(run.id)
			continue
		}
		began := time.Now()
		service.log.Debug("room is made for a run that waits in the queue for memory", "execution", run.id, "waited", waited)
		service.memory.MakeRoom(run.id, service.shortage.need(run.id))
		enough := time.NewTimer(min(waited/3, roomFor))
		for made := false; !made; {
			select {
			case <-run.room:
				// Every worker may have one of those that wait meanwhile.
				if worker.CompareAndSwap(false, true) {
					service.workers.Add(1)
					go func() {
						defer service.workers.Done()
						defer worker.Store(false)
						if _, err := service.runOnce(claimCtx, runCtx, service.workerID+"-room", roomyRun, repository.ClaimOf{Only: run.id}); err != nil && claimCtx.Err() == nil {
							service.log.Error("worker iteration failed", "worker", service.workerID+"-room", "error", err)
						}
					}()
				}
			case <-run.over:
				made = true
			case <-enough.C:
				made = true
			case <-claimCtx.Done():
				made = true
			}
		}
		enough.Stop()
		service.memory.MakeRoom("", 0)
		next = time.Now().Add(2 * time.Since(began))
	}
}

// admission is what a run got before it began.
type admission struct {
	// text is the input that was left out of the claim (execution.Record.InputLeftOut).
	text json.RawMessage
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
	account.Run(record.ID)
	if left := record.InputLeftOut; left > 0 {
		if err := account.TooMuch(left); err != nil {
			admitted.refused = err
			return admitted, 0, nil
		}
		// Its text is no more than a guess of what it takes, and less than that. What is
		// known of a run that came back is better.
		need := max(runmemory.StartNeeds*left, service.shortage.need(record.ID))
		if account.GoOn(runmemory.Ask{Data: left}, need) != nil {
			return admitted, need, errNotNow
		}
		// Given back once the run has what it takes, so that nobody comes between.
		defer account.Give(left)
		if err := service.beforeSteps(ctx, record, func() (err error) {
			admitted.text, err = service.executions.LoadData(ctx, repository.TenantScope{ID: record.TenantID}, record.ID, "", repository.RunInput, left)
			return err
		}); err != nil {
			return admitted, 0, fmt.Errorf("load the run's input: %w", err)
		}
		record.Input = admitted.text
	}
	admitted.input = inputBytes(record.Input)
	before := service.turnedAway.of(record.ID).need
	if wait == nil {
		if before > smallRun {
			before = max(before, runmemory.StartNeeds*admitted.input)
			if account.GoOn(runmemory.Ask{Data: admitted.input}, before) != nil {
				return admitted, before, errNotNow
			}
			return admitted, 0, nil
		}
		if admitted.input == 0 {
			return admitted, 0, nil
		}
		if len(record.Input) <= lightRun || runmemory.StartNeeds*admitted.input <= smallRun {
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
	light := texts <= lightRun && len(record.Input) <= lightRun && before <= smallRun
	held := readCopies * texts
	if err := account.TooMuch(held); err != nil {
		admitted.refused = fmt.Errorf("node %q cannot go on: %w", wait.NodeID, err)
		return admitted, 0, nil
	}
	if known := service.shortage.need(record.ID); known > held {
		held = known
	}
	if light || held <= smallRun {
		account.Hold(held)
	} else if err := account.GoOn(runmemory.Ask{Data: held}, held); err != nil {
		return admitted, held, errNotNow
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
	most := max(need, texts+admitted.input+6*values, before)
	if light || most <= smallRun {
		account.Hold(need - held)
	} else if errors.Is(account.GoOn(runmemory.Ask{Data: need, Back: held}, most), runmemory.ErrBusy) {
		account.Give(held)
		return admission{}, most, errNotNow
	}
	admitted.taken = need - admitted.input
	return admitted, 0, nil
}

// whatBecame is what putBack did with a run.
type whatBecame int

const (
	// anothers is a run that is not this worker's any more.
	anothers whatBecame = iota
	queuedAgain
	toBeCancelled
)

// putBack returns a claimed run to the queue until there is room for it, with nothing
// of what it did.
func (service *Service) putBack(ctx context.Context, record execution.Record, need int64, account *runmemory.Account) (whatBecame, error) {
	tenant := repository.TenantScope{ID: record.TenantID}
	back, err := service.executions.PutBack(ctx, tenant, record)
	if err != nil {
		return anothers, err
	}
	if !back {
		_, cancelling, err := service.executions.ExecutionState(ctx, tenant, record.ID)
		if cancelling {
			return toBeCancelled, err
		}
		return anothers, err
	}
	service.log.Debug("a run waits in the queue for memory", "execution", record.ID, "workflow", record.WorkflowID)
	account.Close()
	service.awaited.putBack(record.TenantID, record.ID)
	run := service.shortage.add(record, need, service.turnedAway.of(record.ID).first)
	service.memory.WhenRoom(run.id, need, run.since, func() {
		service.shortage.tell(run.id)
		service.Wake()
	})
	return queuedAgain, nil
}
