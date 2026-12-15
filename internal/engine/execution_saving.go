package engine

import (
	"context"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// DefaultUnsavedGrace is how long a finished run that its workflow's settings
// say not to keep stays readable before the sweep deletes it.
//
// It is not zero because "not kept" cannot mean "deleted as it ends": every
// reader of a finished run that is not inside the worker comes for it after
// it ends. `kilasflow run --wait` polls the API every half second by default;
// the editor fetches the trace when its live feed reports the end; a webhook
// whose run is held by a worker in another process answers its caller from
// the record within its response timeout (30 seconds by default); a person
// retries a failed run from its page. Five minutes covers all of them with a
// wide margin and is still short enough that a high-volume workflow with
// saving off holds a few minutes of runs, not its whole history.
const DefaultUnsavedGrace = 5 * time.Minute

// unsavedMarker is the half of a store that can schedule a finished run for
// deletion (repository.GORMExecutionStore.MarkUnsaved). It is optional, like
// crashSettlements: a store without it (a test fake) keeps every run, which
// is the safe direction to fail in.
type unsavedMarker interface {
	MarkUnsaved(context.Context, repository.TenantScope, string, time.Time) (bool, error)
}

// keepsRun decides whether a finished run is kept under n8n's rules
// (FEAT-5xp08w).
//
// A manual run is decided by saveManualExecutions alone, whatever its status:
// that is n8n's order, and it is what lets an author keep every production
// failure while not filling the history with the editor's trials (or the
// reverse). A retry is not a manual run even when it repeats one — n8n runs a
// retry in its own "retry" mode — so it follows the success and error
// settings like a webhook or a schedule. A sub-workflow and an error workflow
// run follow their own workflow's success and error settings.
//
// Every status other than success counts as an error, a cancellation and a
// crash included, as n8n counts them. A run that has not finished — queued,
// running, cancelling, or waiting on an approval, a timer or a webhook — is
// always kept: a waiting run's checkpoint is what its resume continues from.
func keepsRun(record execution.Record, saving workflow.ExecutionSaving) bool {
	switch record.Status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
	default:
		return true
	}
	if record.Trigger == execution.TriggerManual && record.RetryOf == "" {
		return saving.Manual
	}
	if record.Status == execution.StatusSucceeded {
		return saving.Success
	}
	return saving.Error
}

// applySaving schedules a run its workflow's save settings say not to keep for
// deletion once the grace period has passed.
//
// Every path that ends an execution calls it after its terminal write and
// after everything in the process that needs the result has had it: the
// terminal event, the error workflow, a waiting parent's items, and the usage
// ledger, which the terminal transaction already wrote. The run itself was
// stored as usual while it ran, so every in-flight reader — the live view, a
// Respond to Webhook answer, a resume link — worked as it always does.
//
// document is the one the run executed, when the caller holds it; nil reads it
// back (a run cancelled while queued or waiting, an expired wait, a crash).
// Nothing here can change the outcome of the run: a document that cannot be
// read, or a mark that cannot be written, keeps the run and is logged — the
// failure mode of a save setting must be a run that was kept, never one that
// was lost.
func (service *Service) applySaving(ctx context.Context, record execution.Record, document *workflow.Document) {
	marker, ok := service.executions.(unsavedMarker)
	if !ok {
		return
	}
	switch record.Status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
	default:
		return
	}
	tenant := repository.TenantScope{ID: record.TenantID}
	if document == nil {
		ran, err := service.executions.RanDocument(ctx, tenant, record)
		if err != nil {
			service.log.Warn("could not read the document a finished run executed; keeping the run",
				"execution", record.ID, "error", err)
			return
		}
		document = &ran
	}
	if keepsRun(record, workflow.ReadExecutionSaving(document.Settings)) {
		return
	}
	finished := service.clock().UTC()
	if record.FinishedAt != nil {
		finished = record.FinishedAt.UTC()
	}
	if _, err := marker.MarkUnsaved(ctx, tenant, record.ID, finished.Add(service.unsavedGrace)); err != nil {
		service.log.Error("could not mark a run its settings do not keep; keeping it",
			"execution", record.ID, "error", err)
	}
}
