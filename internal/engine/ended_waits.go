package engine

import (
	"context"
	"errors"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// endedWaits is what a store offers to take the data of a run that is over out of its
// last wait.
type endedWaits interface {
	FindEndedWait(context.Context, repository.TenantScope, string) (repository.Wait, error)
	EndWait(context.Context, repository.TenantScope, string, execution.EndedWait) error
}

const (
	// smallEndedWait is up to where a checkpoint stays as it is once its run is over.
	smallEndedWait = 4 << 10
	// endingWait bounds how long one waits for its turn and for memory.
	endingWait = 30 * time.Minute
)

// endLastWait takes the run's data out of the last wait of a run that ended without going
// on from it: one that was cancelled or settled by somebody other than its worker. What
// its link shows is in the checkpoint, so that is read once more, one at a time and when
// there is memory for it. One that is too large for the server stays until its run goes,
// and so does one whose turn had not come when the process ended.
func (service *Service) endLastWait(ctx context.Context, record execution.Record) {
	store, ok := service.executions.(endedWaits)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endingWait)
	go func() {
		defer cancel()
		err := panics.Catch(service.log, "emptying the last wait of a run", func() error {
			select {
			case service.endingWaits <- struct{}{}:
				defer func() { <-service.endingWaits }()
			case <-ctx.Done():
				return ctx.Err()
			}
			tenant := repository.TenantScope{ID: record.TenantID}
			wait, err := store.FindEndedWait(ctx, tenant, record.ID)
			if errors.Is(err, repository.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if wait.CheckpointBytes <= smallEndedWait {
				return nil
			}
			account, err := service.takeToRead(ctx, service.memory.Reader(), dataCopies*wait.CheckpointBytes, endingWait)
			if err != nil {
				return err
			}
			defer account.Close()
			if wait.Checkpoint, err = service.executions.WaitCheckpoint(ctx, wait.ID); err != nil {
				return err
			}
			left, err := endedCheckpoint(wait)
			if err != nil {
				return err
			}
			return store.EndWait(ctx, tenant, record.ID, execution.EndedWait{ID: wait.ID, Left: left})
		})
		if err != nil {
			service.log.Warn("the last wait of a run that is over keeps its data until the run is deleted", "execution", record.ID, "error", err)
		}
	}()
}
