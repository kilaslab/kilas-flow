package engine

import (
	"context"
	"errors"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// endOfRun is what a run brings along for storing how it ended.
type endOfRun struct {
	// stop ends when the process waits no longer for a database that does not write.
	stop context.Context
	// waits is called when the first try has failed, if it is set.
	waits func()
}

type endOfRunKey struct{}

// storesUntil has the run of ctx store how it ended for as long as ctx lasts, however
// long the database takes no writes (see untilStored). A context without the end of
// ctx keeps this.
func storesUntil(ctx context.Context, waits func()) context.Context {
	return context.WithValue(ctx, endOfRunKey{}, endOfRun{stop: ctx, waits: waits})
}

const (
	// storeTries is how often a write is tried that a working database refuses.
	storeTries = 3
	// storePause is the time between two tries. It doubles up to storePauseMost.
	storePause     = 100 * time.Millisecond
	storePauseMost = 2 * time.Second
)

// storeKeeps is for how long a write is tried that alone fails, for a reason that
// passes: a disk may take a small row for good and none that is larger. The time the
// database takes nothing at all is not counted. It is a variable for tests.
var storeKeeps = 5 * time.Minute

// untilStored stores a part of what a run has done, again and again while the
// database is away, full or locked. Let go of instead, the run would do all of it
// once more as soon as its lease has run out.
//
// Every such write is fenced by the lease. One that comes late changes nothing of a
// run that another worker has taken over since, and is the last. What the run holds
// stays counted until then, and its worker takes no other run.
func (service *Service) untilStored(ctx context.Context, record execution.Record, write func() error) error {
	err := write()
	if err == nil {
		return nil
	}
	run, ok := ctx.Value(endOfRunKey{}).(endOfRun)
	pause, refused := storePause, 0
	var alone time.Duration
	var last time.Time
	for tries := 1; ok && err != nil && run.stop.Err() == nil; tries++ {
		if errors.Is(err, repository.ErrNotFound) || database.RowRefused(err) {
			return err
		}
		// Both are counted apart from the tries of an outage, which may have ended
		// since the write.
		if now := time.Now(); !service.takesWrites(ctx, record) {
			last = time.Time{}
		} else {
			if !last.IsZero() {
				alone += now.Sub(last)
			}
			if last = now; !database.Passing(err) {
				refused++
			}
			if refused >= storeTries || alone >= storeKeeps {
				service.log.Error("what a run has done could not be stored, though the database takes other writes", "execution", record.ID, "error", err)
				return err
			}
		}
		if tries == 1 {
			service.log.Warn("what a run has done could not be stored yet and is tried again", "execution", record.ID, "error", err)
			if run.waits != nil {
				run.waits()
			}
		}
		select {
		case <-time.After(pause):
		case <-run.stop.Done():
			// Once more, and no longer.
		}
		pause = min(2*pause, storePauseMost)
		err = write()
	}
	return err
}

// takesWrites reports whether the database takes a small write, which is that of the
// run's own lease.
func (service *Service) takesWrites(ctx context.Context, record execution.Record) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	until := time.Now().Add(service.leaseDurationOrDefault())
	_, err := service.executions.ExtendLease(ctx, repository.TenantScope{ID: record.TenantID}, record.ID, record.LeaseOwner, until.UTC())
	return err == nil
}

// storeEnd stores how a run ended.
func (service *Service) storeEnd(ctx context.Context, tenant repository.TenantScope, record execution.Record) (updated execution.Record, err error) {
	err = service.untilStored(ctx, record, func() (err error) {
		updated, err = service.executions.UpdateRuntime(ctx, tenant, record)
		return err
	})
	return updated, err
}
