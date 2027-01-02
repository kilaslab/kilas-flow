package engine

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A server that stops cuts off the runs that are not done in time. One that did nothing
// yet that would then happen twice goes back to the queue, for another worker or for the
// next start: it was taken on, and whoever sent it does not send it again.
//
// A run that somebody waits for here is cancelled as before. Its caller is told that the
// server stopped and may well ask again, which would be a second run beside this one.

// leftToNext reports whether the end of the server cut off a run that another worker may
// start from the beginning. ctx is the one that the server's end ends.
func (service *Service) leftToNext(ctx context.Context, record execution.Record, err error, acted *atomic.Bool) bool {
	return ctx.Err() != nil && errors.Is(err, context.Canceled) && !acted.Load() && !service.awaited.waitedFor(record.TenantID, record.ID)
}

// leaveToNext puts such a run back into the queue. It reports false for a run that is
// being cancelled by somebody, which is over then.
func (service *Service) leaveToNext(ctx context.Context, record execution.Record) (bool, error) {
	tenant := repository.TenantScope{ID: record.TenantID}
	back, err := service.executions.PutBack(ctx, tenant, record)
	if err != nil {
		// The run stays this server's until its lease is over, and is another's then.
		return true, err
	}
	if !back {
		_, cancelling, err := service.executions.ExecutionState(ctx, tenant, record.ID)
		return !cancelling, err
	}
	service.log.Info("a run starts again elsewhere because this server stops", "execution", record.ID, "workflow", record.WorkflowID)
	service.publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		Type: events.ExecutionStarted, Status: execution.StatusQueued, Data: events.RecoveredStartData(),
	})
	return true, nil
}
