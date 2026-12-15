package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// ExecutionDeleter removes one finished execution with everything it owns in
// the database. It is an optional interface on the history store, as the
// evaluator is on the controller, so the fakes existing execution tests supply
// keep compiling: a store that cannot delete answers 503.
type ExecutionDeleter interface {
	DeleteFinished(ctx context.Context, tenant repository.TenantScope, executionID string, discard func(tenantID, executionID string) error) error
}

// BinaryDiscarder removes the payloads one execution stored outside the
// database. The runtime is the one that knows where they are.
type BinaryDiscarder interface {
	DiscardBinaries(tenantID, executionID string) error
}

type deleteExecutionOutput struct {
	Status int `status:"204"`
}

// Delete permanently removes one finished execution.
//
// What goes is what the retention sweep removes, through the same repository
// path: the execution, its node-run trace, the waits it paused on and the
// binary payloads it stored — and then the live event buffer, which nothing
// else would release for a run that no longer exists.
//
// The execution is read under the caller's tenant first, so another tenant's
// id answers exactly what a missing id answers. The routing gate has already
// refused every confined caller (an embed session, a scoped API key) before
// this runs; ownsExecutionToAct is repeated here anyway, so the handler does not
// rest on the gate for which workflow's history a caller may destroy.
//
// A run that has not finished is refused with 409 and told to cancel first.
// Deleting queued or running work would be a cancellation nobody recorded,
// and deleting a waiting run would leave its approval link pointing at
// nothing.
func (handler *Executions) Delete(ctx context.Context, input *executionPathInput) (*deleteExecutionOutput, error) {
	deleter, canDelete := handler.history.(ExecutionDeleter)
	discarder, canDiscard := handler.controller.(BinaryDiscarder)
	if handler.controller == nil || !canDelete || !canDiscard {
		// Without the runtime the stored payloads cannot be found, and a
		// delete that removed the rows alone would leave them on disk with
		// nothing left to say whose they were.
		return nil, huma.Error503ServiceUnavailable("execution deletion unavailable")
	}
	tenant := handler.tenants.Resolve(ctx)
	record, err := handler.controller.Get(ctx, tenant, input.ID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, huma.Error404NotFound("execution not found")
	}
	if err != nil {
		return nil, serverProblem(ctx, "execution lookup failed", err)
	}
	if err := handler.ownsExecutionToAct(ctx, record); err != nil {
		return nil, err
	}
	if !finishedExecution(record.Status) {
		return nil, unfinishedDeleteProblem(record.Status)
	}

	err = deleter.DeleteFinished(ctx, tenant, record.ID, discarder.DiscardBinaries)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		// Removed between the read and the delete, by another request or by
		// the retention sweep: gone is what the caller asked for, but it was
		// not this call that did it.
		return nil, huma.Error404NotFound("execution not found")
	case errors.Is(err, repository.ErrExecutionActive):
		return nil, unfinishedDeleteProblem("")
	case err != nil:
		return nil, serverProblem(ctx, "execution deletion failed", err)
	}
	if handler.events != nil {
		handler.events.Forget(tenant.ID, record.ID)
	}
	return &deleteExecutionOutput{Status: http.StatusNoContent}, nil
}

// unfinishedDeleteProblem is the 409 a delete of unfinished work answers. The
// status is named when it is known, because "cancel it first" reads differently
// for a run on a worker than for one parked on an approval.
func unfinishedDeleteProblem(status execution.Status) error {
	detail := "this execution has not finished: cancel it, and wait for it to stop, before deleting it"
	if status != "" {
		detail = "this execution is still " + string(status) + ": cancel it, and wait for it to stop, before deleting it"
	}
	return &huma.ErrorModel{Status: http.StatusConflict, Title: "Conflict", Detail: detail}
}
