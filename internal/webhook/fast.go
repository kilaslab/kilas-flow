package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// FastRunner runs a fast endpoint's workflow in this process. The engine's
// Service implements it.
type FastRunner interface {
	FastEnabled() bool
	StartFast(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage) (*engine.FastRun, error)
}

var _ FastRunner = (*engine.Service)(nil)

// fastRunner is what runs binding's workflow when its author chose the fast
// path and this process has it. An API process with no workers of its own does
// not, and queues the request as it does every other.
func (handler *Handler) fastRunner(binding repository.WebhookBinding) (FastRunner, bool) {
	if binding.Endpoint == nil || !workflow.EndpointRunsFast(binding.Parameters) {
		return nil, false
	}
	switch responseMode(binding) {
	case modeImmediate, modeStreaming:
		return nil, false
	}
	runner, ok := handler.runner.(FastRunner)
	return runner, ok && runner.FastEnabled()
}

// serveFast starts the run and answers from it. The request has passed every
// gate; the claim of its delivery identifier is taken as for a queued run, so
// a repeated delivery does not run twice.
func (handler *Handler) serveFast(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, payload json.RawMessage, runner FastRunner) {
	if handler.refuseEnded(w, released, binding.TenantID) {
		return
	}
	var run *engine.FastRun
	if _, accepted := handler.acceptRun(w, r, binding, nil, true, func(ctx context.Context) (execution.Record, error) {
		started, err := runner.StartFast(ctx, binding, payload)
		if err != nil {
			return execution.Record{}, err
		}
		run = started
		return execution.Record{ID: started.ID, TenantID: binding.TenantID}, nil
	}); accepted {
		handler.awaitFast(w, released, binding, run)
	}
}

// awaitFast holds a request until its run answers or ends. It owes the caller
// what awaitRun does; there is no event to miss and no record to poll.
func (handler *Handler) awaitFast(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, run *engine.FastRun) {
	timer := time.NewTimer(handler.limits.ResponseTimeout)
	defer timer.Stop()
	ctx, held := r.Context(), false
	for {
		select {
		case <-run.Answered():
			handler.answerFast(w, binding, run)
			return
		case <-run.Done():
			select {
			case <-run.Answered():
				handler.answerFast(w, binding, run)
				return
			default:
			}
			record := run.Record()
			if held && record.Status == execution.StatusCancelled {
				problem(w, http.StatusServiceUnavailable, shutdownCancelledDetail)
				return
			}
			handler.respondFromExecution(w, binding, record)
			return
		case <-timer.C:
			problem(w, http.StatusGatewayTimeout, "The workflow did not finish before the response timeout.")
			return
		case <-ctx.Done():
		}
		if !held {
			if hold, release, ok := shutdown.Hold(ctx); ok {
				defer release()
				ctx, held = hold, true
				continue
			}
		}
		select {
		case <-run.Answered():
			if shutdown.WindowClosed(ctx) {
				handler.answerFast(w, binding, run)
				return
			}
		default:
		}
		// The window closed on a run that has not answered, or the client is
		// gone and would read nothing.
		if shutdown.WindowClosed(ctx) {
			problem(w, http.StatusServiceUnavailable, shutdownDetail)
		}
		return
	}
}

func (handler *Handler) answerFast(w http.ResponseWriter, binding repository.WebhookBinding, run *engine.FastRun) {
	response, ok := parseResponse(run.Answer())
	if !ok {
		writeWorkflowError(w)
		return
	}
	writeResponse(w, handler.withFile(response, binding.TenantID, run.ID))
}

// notStarted reports a run that was refused before it began, which is the
// server's state and not a fault of the workflow.
func notStarted(err error) bool {
	return errors.Is(err, engine.ErrFastBusy) || errors.Is(err, engine.ErrStopping) || errors.Is(err, repository.ErrUnavailable)
}

// answerNotStarted tells the caller to come back. Nothing ran, so trying again
// repeats nothing.
func answerNotStarted(w http.ResponseWriter, err error) {
	if errors.Is(err, engine.ErrStopping) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, shutdown.NotAcceptedDetail)
		return
	}
	if errors.Is(err, repository.ErrUnavailable) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, "The workflow could not be read. Nothing was run. Try again.")
		return
	}
	w.Header().Set("Retry-After", "1")
	problem(w, http.StatusServiceUnavailable, "This server is at its limit of requests at once. Nothing was run. Try again.")
}
