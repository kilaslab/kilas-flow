package webhook

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// FastRunner runs a fast endpoint's workflow in this process. The engine's
// Service implements it.
type FastRunner interface {
	FastEnabled() bool
	StartFast(ctx context.Context, binding repository.WebhookBinding, payload engine.Payload) (*engine.FastRun, error)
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

// InlineRunner runs a workflow somebody waits for in this process, as durably
// as the queue does. The engine's Service implements it.
type InlineRunner interface {
	InlineEnabled() bool
	StartInline(ctx context.Context, binding repository.WebhookBinding, payload engine.Payload, accepted bool) (*engine.FastRun, error)
}

var _ InlineRunner = (*engine.Service)(nil)

// inlineRunner is what runs binding's workflow in this process, when its
// author left the choice to the server and this process can. A form goes on
// with the pages of a queued run, and a stream reads one's events.
func (handler *Handler) inlineRunner(r *http.Request, binding repository.WebhookBinding, kind TriggerKind) (InlineRunner, bool) {
	if kind.Page != nil || responseMode(binding) == modeStreaming ||
		(binding.Endpoint != nil && !workflow.EndpointRunsInline(binding.Parameters)) {
		return nil, false
	}
	// A delivery that names itself is refused when it comes again, so its run
	// may not be lost before it had an effect either: the queue stores it with
	// its claim.
	if _, signed := signedDeliveryFrom(r); signed || deliveryIdentifier(r, binding) != "" {
		return nil, false
	}
	runner, ok := handler.runner.(InlineRunner)
	return runner, ok && runner.InlineEnabled()
}

// serveInline starts the run and answers, from the run or as soon as it is
// taken, and reports false, with nothing done, when the run has to be queued.
func (handler *Handler) serveInline(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, kind TriggerKind, payload engine.Payload, runner InlineRunner) bool {
	if handler.refuseEnded(w, released, binding.TenantID) || !handler.admitMonth(w, r, binding) {
		return true
	}
	immediate := responseMode(binding) == modeImmediate
	for attempt := 1; ; attempt++ {
		run, err := handler.startInline(r, binding, payload, runner, immediate)
		switch {
		case errors.Is(err, engine.ErrNotInline):
			return false
		case err == nil:
			noteEndpointExecution(r, run.ID)
			if attempt == 1 {
				handler.count(binding.TenantID, metrics.WebhookAccepted)
			}
			if immediate {
				handler.respondImmediate(w, r, binding, kind)
				return true
			}
			if handler.awaitFast(w, released, binding, run) {
				return true
			}
			err = errRouteChanged
		case errors.Is(err, engine.ErrReplaced), errors.Is(err, repository.ErrNotFound):
			err = errRouteChanged
		}
		if errors.Is(err, errRouteChanged) && attempt < publishedAttempts {
			if current, found := handler.published(r.Context(), binding); found {
				// What was made of the request is the first run's. The next one
				// reads it again, as a worker would.
				binding, payload = current, engine.Payload{Text: payload.Text}
				continue
			}
		}
		if unexpected(err) {
			handler.logger.Error("a webhook delivery could not be started",
				"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
		}
		handler.count(binding.TenantID, metrics.WebhookRefused)
		if notStarted(err) {
			answerNotStarted(w, err)
		} else {
			problem(w, http.StatusInternalServerError, "The workflow could not be started.")
		}
		return true
	}
}

func (handler *Handler) startInline(r *http.Request, binding repository.WebhookBinding, payload engine.Payload, runner InlineRunner, immediate bool) (*engine.FastRun, error) {
	accept, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	return runner.StartInline(accept, binding, payload, immediate)
}

// serveFast starts the run and answers from it. The request has passed every
// gate; the claim of its delivery identifier is taken as for a queued run, so
// a repeated delivery does not run twice.
func (handler *Handler) serveFast(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, payload engine.Payload, runner FastRunner) {
	if handler.refuseEnded(w, released, binding.TenantID) || !handler.admitMonth(w, r, binding) {
		return
	}
	var run *engine.FastRun
	if _, accepted := handler.acceptRun(w, r, binding, acceptance{fast: true, start: func(ctx context.Context) (execution.Record, error) {
		started, err := runner.StartFast(ctx, binding, payload)
		if err != nil {
			return execution.Record{}, err
		}
		run = started
		return execution.Record{ID: started.ID, TenantID: binding.TenantID}, nil
	}}); accepted {
		if !handler.awaitFast(w, released, binding, run) {
			answerNotStarted(w, errRouteChanged)
		}
	}
}

// awaitFast holds a request until its run answers or ends. It owes the caller
// what awaitRun does; there is no event to miss and no record to poll.
//
// It reports false, with nothing written, for a run that changed nothing because
// its version was replaced meanwhile.
func (handler *Handler) awaitFast(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, run *engine.FastRun) bool {
	timer := time.NewTimer(handler.limits.ResponseTimeout)
	defer timer.Stop()
	ctx, held := r.Context(), false
	for {
		select {
		case <-run.Answered():
			handler.answerFast(w, r, binding, run)
			return true
		case <-run.Done():
			select {
			case <-run.Answered():
				handler.answerFast(w, r, binding, run)
				return true
			default:
			}
			if run.Replaced() {
				return false
			}
			if run.Refused() {
				handler.count(binding.TenantID, metrics.WebhookRefused)
				answerNotStarted(w, engine.ErrNotStored)
				return true
			}
			if run.Parked() {
				handler.awaitResponse(w, r, binding, execution.Record{ID: run.ID, TenantID: binding.TenantID})
				return true
			}
			record := run.Record()
			if held && record.Status == execution.StatusCancelled {
				problem(w, http.StatusServiceUnavailable, shutdownCancelledDetail)
				return true
			}
			answerHeld(w, handler.holdAnswer(largestText(record)), func(w http.ResponseWriter) {
				handler.respondFromExecution(w, r, binding, record)
			})
			return true
		case <-timer.C:
			problem(w, http.StatusGatewayTimeout, "The workflow did not finish before the response timeout.")
			return true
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
				handler.answerFast(w, r, binding, run)
				return true
			}
		default:
		}
		// The window closed on a run that has not answered, or the client is
		// gone and would read nothing.
		if shutdown.WindowClosed(ctx) {
			problem(w, http.StatusServiceUnavailable, shutdownDetail)
		}
		return true
	}
}

func (handler *Handler) answerFast(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, run *engine.FastRun) {
	response, ok := parseResponse(run.Answer())
	if !ok {
		writeWorkflowError(w)
		return
	}
	handler.answerNow(w, handler.bound(r, response, binding, run.ID))
}

// notStarted reports a run that was refused before it began, which is the
// server's state and not a fault of the workflow.
func notStarted(err error) bool {
	return errors.Is(err, engine.ErrFastBusy) || errors.Is(err, engine.ErrStopping) || errors.Is(err, repository.ErrUnavailable) ||
		errors.Is(err, errRouteChanged) || errors.Is(err, engine.ErrNotStored) || errors.Is(err, context.DeadlineExceeded) || database.Refused(err)
}

// unexpected reports a refusal that whoever runs the server should hear of.
func unexpected(err error) bool {
	return !notStarted(err) || errors.Is(err, repository.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded) || database.Refused(err)
}

// errRouteChanged is a request that found its endpoint by a route another
// process has replaced since.
var errRouteChanged = errors.New("the endpoint has just changed")

// answerNotStarted tells the caller to come back. Nothing ran, so trying again
// repeats nothing. Only where the time ran out while the run was being stored is that
// not certain, and not said.
func answerNotStarted(w http.ResponseWriter, err error) {
	if errors.Is(err, engine.ErrStopping) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, shutdown.NotAcceptedDetail)
		return
	}
	if errors.Is(err, repository.ErrUnavailable) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, "The database did not answer. Nothing was run. Try again.")
		return
	}
	if errors.Is(err, engine.ErrNotStored) || database.Refused(err) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "The run could not be stored. Nothing was changed. Try again.")
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		w.Header().Set("Retry-After", strconv.Itoa(int(acceptTimeout/time.Second)))
		problem(w, http.StatusServiceUnavailable, "This server is too busy: it could not take the request in time. Try again shortly.")
		return
	}
	w.Header().Set("Retry-After", "1")
	if errors.Is(err, errRouteChanged) {
		problem(w, http.StatusServiceUnavailable, "This endpoint has just changed. Nothing was run. Try again.")
		return
	}
	problem(w, http.StatusServiceUnavailable, "This server is at its limit of requests at once. Nothing was run. Try again.")
}
