package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// HostEventPublisher is the fan-out behind the events API: internal/hostevents'
// service. Taken as an interface so the handler can be built and tested
// without the repository and engine the real one holds, the same seam the
// webhook surface's Runner is.
type HostEventPublisher interface {
	Publish(ctx context.Context, tenant repository.TenantScope, event hostevents.Event) (hostevents.Result, error)
	Types(ctx context.Context, tenant repository.TenantScope) ([]string, error)
}

// Events serves the host → workflow path.
type Events struct {
	publisher   HostEventPublisher
	tenants     TenantResolver
	idempotency *idempotency.Service
	// rateLimiter bounds how many events one tenant may publish per minute.
	// Optional: nil leaves the events API unlimited.
	rateLimiter RateLimiter
}

// NewEvents builds the events handler. A nil publisher leaves the endpoint
// answering 503 rather than half-working, which is what an instance without
// the fan-out wired should say.
func NewEvents(publisher HostEventPublisher, tenants TenantResolver) *Events {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Events{publisher: publisher, tenants: tenants}
}

// WithIdempotency enables request-level replay on Idempotency-Key. Nil leaves
// a request carrying the key answered 503 rather than silently unprotected,
// the same contract the run and datastore handlers hold.
func (handler *Events) WithIdempotency(service *idempotency.Service) *Events {
	handler.idempotency = service
	return handler
}

// WithRateLimiter bounds the events API per tenant. A nil limiter is ignored.
func (handler *Events) WithRateLimiter(limiter RateLimiter) *Events {
	if limiter != nil {
		handler.rateLimiter = limiter
	}
	return handler
}

// Register mounts the events operations.
func (handler *Events) Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:   "publish-event",
		Method:        http.MethodPost,
		Path:          "/events",
		DefaultStatus: http.StatusAccepted,
		Summary:       "Publish a host event",
		Description: "Publishes one event and queues an execution for every active workflow whose event trigger " +
			"lists the event's type, running each workflow's active revision. This is the recommended host → workflow path: " +
			"one request reaches every listening workflow, where a webhook route is per workflow and POST /workflows/{id}/run " +
			"runs the latest revision and ignores activation. The response names what ran. An event nobody listens for is " +
			"accepted and matches nothing. Send Idempotency-Key to make a retry safe; without one, an eventId in the body is " +
			"the idempotency key, and deduplicates per workflow either way. " + monthlyLimitDoc + " " + idempotencyKeyDoc,
		Tags: []string{"Events"},
	}, handler.Publish)
	huma.Register(api, huma.Operation{
		OperationID: "list-event-subscriptions",
		Method:      http.MethodGet,
		Path:        "/events/subscriptions",
		Summary:     "List the event types workflows listen for",
		Description: "Lists the event types at least one active workflow of the workspace listens for. A host that raises " +
			"many events, or whose events carry its customers' data, can keep this list for a short while and publish only what " +
			"is on it. A type that is not listed would match nothing. A trigger filter can still drop an event of a listed type.",
		Tags: []string{"Events"},
	}, handler.Subscriptions)
}

// EventSubscriptionsResource is what the tenant's active workflows listen for.
type EventSubscriptionsResource struct {
	Types []string `json:"types" nullable:"false" doc:"The event types with at least one listening workflow, each once, in alphabetical order."`
}

type eventSubscriptionsOutput struct {
	Body EventSubscriptionsResource
}

// Subscriptions answers with the types a publish would reach somebody with.
func (handler *Events) Subscriptions(ctx context.Context, _ *struct{}) (*eventSubscriptionsOutput, error) {
	if handler.publisher == nil {
		return nil, unavailableProblem(ctx, "the host event surface is not available on this instance",
			errors.New("no host event publisher was wired at composition"))
	}
	types, err := handler.publisher.Types(ctx, handler.tenants.Resolve(ctx))
	if err != nil {
		return nil, serverProblem(ctx, "the event subscriptions could not be read", err)
	}
	if types == nil {
		types = []string{}
	}
	return &eventSubscriptionsOutput{Body: EventSubscriptionsResource{Types: types}}, nil
}

// publishEventInput is one published event. eventId is optional: without it
// there is nothing to dedupe a retry against, which is a choice the host makes
// when every publish is a new event.
type publishEventInput struct {
	IdempotencyKey string `header:"Idempotency-Key" minLength:"1" maxLength:"255" pattern:"^[!-~]+$" doc:"1-255 printable ASCII characters. A retry carrying the same key and the same request is answered with the first request's outcome and repeats no side effect, marked with Idempotent-Replayed: true. The same key with a different request or resource is refused with 409. Keys are per tenant and are remembered for idempotency.retention. An empty header means the body's eventId is used, when there is one."`
	Body           *struct {
		EventID    string            `json:"eventId,omitempty" maxLength:"128" doc:"The host's own identifier for this event. When Idempotency-Key is absent it is the idempotency key, and it deduplicates per workflow either way: publishing the same eventId again reaches each workflow once within a five-minute window."`
		Type       string            `json:"type" required:"true" minLength:"1" maxLength:"255" doc:"The event type, exactly as triggers subscribe to it."`
		Payload    json.RawMessage   `json:"payload,omitempty" doc:"The event's body, carried through to each workflow as the trigger item's payload."`
		OccurredAt *time.Time        `json:"occurredAt,omitempty" doc:"When the event happened on the host's clock. Absent means the server stamps the publish time."`
		CustomData map[string]string `json:"customData,omitempty" doc:"Labels for each run this event starts, such as the customer it is about: at most 10, with keys of 1 to 50 characters from A-Z, a-z, 0-9 and _, and values cut to 255 characters. They are the run's customData: the run history shows them and GET /executions filters by them. The workflow does not see them. Absent when there is nothing to say."`
	} `required:"true"`
}

// publishEventOutput carries what publishing did, and is the recorded form an
// idempotent replay answers with.
type publishEventOutput struct {
	Status   int    `status:"202"`
	Replayed string `header:"Idempotent-Replayed" doc:"true when this response replays an earlier request with the same Idempotency-Key; absent on a first response."`
	Body     PublishEventResult
}

// PublishEventResult is what publishing one event did: the workflows that
// queued an execution, and the ones that were considered and did not run.
type PublishEventResult struct {
	Matched  []PublishEventMatch  `json:"matched" doc:"One entry per workflow that queued an execution."`
	Filtered []PublishEventFilter `json:"filtered" doc:"Workflows that were considered and did not run, with the reason."`
}

// PublishEventMatch is one workflow the event reached.
type PublishEventMatch struct {
	WorkflowID  string            `json:"workflowId" doc:"The workflow that queued an execution."`
	ExecutionID string            `json:"executionId" doc:"The queued execution, followable on the event stream."`
	Metadata    map[string]string `json:"metadata,omitempty" doc:"The workflow's host metadata, as set with the tenant key. Absent when the workflow carries none."`
}

// PublishEventFilter is one workflow the event considered but did not run.
type PublishEventFilter struct {
	WorkflowID string `json:"workflowId" doc:"The workflow that was considered."`
	// Reason is why it did not run: duplicate (this eventId already reached
	// this workflow inside the delivery window), inactive (the workflow was
	// deactivated between the subscription listing and the queue) or filter
	// (no listening trigger's filter admitted the event).
	Reason      string            `json:"reason" enum:"duplicate,inactive,filter"`
	Detail      string            `json:"detail,omitempty" doc:"Why a filter entry was dropped: the event did not match the trigger filter, or the filter could not be evaluated and why."`
	ExecutionID string            `json:"executionId,omitempty" doc:"The execution a duplicate was collapsed with, when it is known."`
	Metadata    map[string]string `json:"metadata,omitempty" doc:"The workflow's host metadata, as set with the tenant key. Absent when the workflow carries none."`
}

// publish is the side effect, and the recorded form of its outcome is the
// response body, so a replayed publish answers with what the first one did.
func (handler *Events) Publish(ctx context.Context, input *publishEventInput) (*publishEventOutput, error) {
	if handler.publisher == nil {
		return nil, unavailableProblem(ctx, "the host event surface is not available on this instance",
			errors.New("no host event publisher was wired at composition"))
	}
	// Spent before the fan-out reads a subscription or claims a delivery: a
	// refused publish queues nothing, and the host's retry — deduplicated per
	// workflow by the eventId — finishes what the first one started.
	if handler.rateLimiter != nil {
		allowed, retryAfter, err := handler.rateLimiter.Allow(ctx, handler.tenants.Resolve(ctx).ID, ratelimit.BucketEvents)
		if err != nil {
			return nil, serverProblem(ctx, "the events rate limiter could not be read", err)
		}
		if !allowed {
			return nil, rateLimitedProblem(retryAfter)
		}
	}
	body := input.Body
	// The publisher refuses a blank type too, but with an error that reads as a
	// fault of the server.
	if strings.TrimSpace(body.Type) == "" {
		return nil, fieldProblem(http.StatusUnprocessableEntity, "type", "An event needs a type.")
	}
	if problem := startCustomDataProblem(body.CustomData); problem != nil {
		return nil, problem
	}
	ctx = repository.WithStartCustomData(ctx, body.CustomData)
	event := hostevents.Event{
		ID:      body.EventID,
		Type:    body.Type,
		Payload: body.Payload,
	}
	if body.OccurredAt != nil {
		event.OccurredAt = *body.OccurredAt
	}

	// The header wins; an eventId stands in for it when no header was sent,
	// which is the idempotency the events API promises on the field alone.
	key := input.IdempotencyKey
	if key == "" {
		key = body.EventID
	}

	request := idempotency.Request{
		Operation: "publish-event",
		Target:    body.Type,
		Body: struct {
			EventID    string          `json:"eventId"`
			Type       string          `json:"type"`
			Payload    json.RawMessage `json:"payload"`
			OccurredAt *time.Time      `json:"occurredAt"`
			// Left out when absent, so that a key from before the field was
			// there still names the same request.
			CustomData map[string]string `json:"customData,omitempty"`
		}{EventID: body.EventID, Type: body.Type, Payload: body.Payload, OccurredAt: body.OccurredAt, CustomData: body.CustomData},
	}
	tenantID := handler.tenants.Resolve(ctx).ID
	if key != "" {
		if handler.idempotency == nil {
			return nil, idempotencyUnavailable()
		}
		if event.ID == "" {
			// A publish starts one run per workflow, each in a transaction of
			// its own. If it ends halfway, the retry must reach the rest alone:
			// the same request by the measure the key itself is held to.
			fingerprint, err := handler.idempotency.Hash(tenantID, key, request)
			if err != nil {
				return nil, serverProblem(ctx, "the event could not be fingerprinted", err)
			}
			event.RetryID = "key:" + fingerprint
		}
	}

	publish := func(ctx context.Context) (idempotency.Response, error) {
		result, err := handler.publisher.Publish(ctx, handler.tenants.Resolve(ctx), event)
		if err != nil {
			return idempotency.Response{}, err
		}
		return idempotency.Response{
			Status: http.StatusAccepted,
			Body:   publishEventResult(result),
		}, nil
	}

	if key == "" {
		response, err := publish(ctx)
		if err != nil {
			return nil, handler.problem(ctx, err)
		}
		return &publishEventOutput{Status: response.Status, Body: response.Body.(PublishEventResult)}, nil
	}
	result, err := handler.idempotency.Do(ctx, tenantID, key, request, publish)
	if err != nil {
		if problem, ok := idempotencyProblem(ctx, err); ok {
			return nil, problem
		}
		return nil, handler.problem(ctx, err)
	}
	var resource PublishEventResult
	if err := result.Outcome.Decode(&resource); err != nil {
		return nil, serverProblem(ctx, "the recorded publish outcome could not be read", err)
	}
	return &publishEventOutput{Status: result.Outcome.Status, Replayed: replayedHeader(result.Replayed), Body: resource}, nil
}

// publishEventResult converts the fan-out's answer into the API's own shapes,
// so the served document names these types rather than the service's.
func publishEventResult(result hostevents.Result) PublishEventResult {
	converted := PublishEventResult{
		Matched:  make([]PublishEventMatch, 0, len(result.Matched)),
		Filtered: make([]PublishEventFilter, 0, len(result.Filtered)),
	}
	for _, matched := range result.Matched {
		converted.Matched = append(converted.Matched, PublishEventMatch{
			WorkflowID: matched.WorkflowID, ExecutionID: matched.ExecutionID, Metadata: matched.Metadata,
		})
	}
	for _, filtered := range result.Filtered {
		converted.Filtered = append(converted.Filtered, PublishEventFilter{
			WorkflowID: filtered.WorkflowID, Reason: filtered.Reason,
			Detail: filtered.Detail, ExecutionID: filtered.ExecutionID, Metadata: filtered.Metadata,
		})
	}
	return converted
}

// problem maps the fan-out's failures onto what a caller sees. The store's
// own refusals are already the API's vocabulary; everything else is the
// server's, not the caller's.
//
// A listening workflow the database did not answer for is worth another try,
// and says when, as a webhook does. The workflows before it may have their run
// already, so the answer does not say that nothing ran.
func (handler *Events) problem(ctx context.Context, err error) error {
	if problem := monthlyLimitProblem(err); problem != nil {
		return problem
	}
	if errors.Is(err, repository.ErrUnavailable) {
		return huma.ErrorWithHeaders(
			unavailableProblem(ctx, "A workflow that listens for this event could not be read. Send the event again with the same eventId or Idempotency-Key.", err),
			http.Header{"Retry-After": {strconv.Itoa(int(shutdown.RetryAfter / time.Second))}},
		)
	}
	if database.Refused(err) {
		// Workflows before this one may have started. Only the same key keeps them
		// from starting again.
		return huma.ErrorWithHeaders(
			unavailableProblem(ctx, "The server could not store a run for every workflow that listens for this event. Send the event again with the same eventId or Idempotency-Key.", err),
			http.Header{"Retry-After": {strconv.Itoa(int(shutdown.RetryAfter / time.Second))}},
		)
	}
	return serverProblem(ctx, "publishing the event failed", err)
}
