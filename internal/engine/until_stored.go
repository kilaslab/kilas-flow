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

// untilStored stores a part of what a run has done, again and again while the
// database is away, full or locked. Let go of instead, the run would do all of it
// once more as soon as its lease has run out.
//
// Every such write is fenced by the lease. One that comes late changes nothing of a
// run that another worker has taken over since, and is the last. What the run holds
// stays counted until then, and its worker takes no other run.
func (service *Service) untilStored(ctx context.Context, executionID string, write func() error) error {
	err := write()
	if err == nil {
		return nil
	}
	run, ok := ctx.Value(endOfRunKey{}).(endOfRun)
	pause := storePause
	for tries := 1; ok && err != nil && run.stop.Err() == nil; tries++ {
		if errors.Is(err, repository.ErrNotFound) || database.RowRefused(err) {
			return err
		}
		if tries >= storeTries && !database.Passing(err) && service.storeAnswers(ctx) {
			return err
		}
		if tries == 1 {
			service.log.Warn("what a run has done could not be stored yet and is tried again", "execution", executionID, "error", err)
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

// storeEnd stores how a run ended.
func (service *Service) storeEnd(ctx context.Context, tenant repository.TenantScope, record execution.Record) (updated execution.Record, err error) {
	err = service.untilStored(ctx, record.ID, func() (err error) {
		updated, err = service.executions.UpdateRuntime(ctx, tenant, record)
		return err
	})
	return updated, err
}
