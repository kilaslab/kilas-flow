package hostevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Runner queues one triggered execution and wakes a worker. *engine.Service
// satisfies it.
type Runner interface {
	QueueHostEvent(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, input json.RawMessage) (execution.Record, error)
	Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
	// AdmitMonth answers with an *execution.MonthlyLimitError once the tenant has
	// used its runs for the month.
	AdmitMonth(ctx context.Context, tenantID string) error
	// TriggerContext is what a trigger's filter knows of its workflow.
	TriggerContext(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (expression.WorkflowContext, error)
}

// SubscriptionStore reads what the tenant's active workflows listen for: the
// subscriptions to one event type, and the types with any.
type SubscriptionStore interface {
	HostEventTypes(ctx context.Context, tenant repository.TenantScope) ([]string, error)
	HostEventSubscriptions(ctx context.Context, tenant repository.TenantScope, eventType string) ([]repository.HostEventTarget, error)
}

// DeliveryClaims dedupe a retried publish, per (event id, workflow).
type DeliveryClaims interface {
	ClaimEventDelivery(ctx context.Context, tenantID, eventID, workflowID, executionID string, window time.Duration) (string, bool, error)
}

// Service is the fan-out: one published event becomes one queued execution
// per active workflow listening for it.
type Service struct {
	subscriptions SubscriptionStore
	claims        DeliveryClaims
	runner        Runner
	window        time.Duration
	clock         func() time.Time
}

// NewService builds the fan-out. A non-positive window falls back to the
// repository's delivery window, so a caller that configures nothing gets the
// same five minutes a retried webhook delivery is remembered for.
func NewService(subscriptions SubscriptionStore, claims DeliveryClaims, runner Runner, window time.Duration) *Service {
	if window <= 0 {
		window = repository.DefaultDeliveryWindow
	}
	return &Service{subscriptions: subscriptions, claims: claims, runner: runner, window: window, clock: time.Now}
}

// Event is one published host event.
type Event struct {
	// ID is the host's own identifier for this event. When set it is the
	// dedupe key: publishing the same id again reaches each workflow once,
	// within the delivery window, no matter how many times it is retried.
	ID string
	// Type is the event type, exactly as triggers subscribe to it.
	Type string
	// Payload is the event's body, carried through to the workflow untouched.
	Payload json.RawMessage
	// OccurredAt is when the event happened on the host's clock. Zero means
	// the server stamps it at publish time.
	OccurredAt time.Time
	// RetryID stands in for a missing ID when a retry of this publish has to
	// reach only the workflows the first one did not: the event's own document
	// carries no trace of it. At most 128 characters, like ID.
	RetryID string
}

// Matched is one workflow the event reached, and the execution it queued.
type Matched struct {
	WorkflowID  string `json:"workflowId"`
	ExecutionID string `json:"executionId"`
	// Metadata is the workflow's host metadata, so a host can tell which of
	// its own records each execution belongs to without a second read. Nil
	// when the workflow carries none.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// FilteredReason names why a considered workflow did not run.
const (
	// FilteredDuplicate: this event id already reached this workflow inside
	// the delivery window, so the publish was collapsed with the first one.
	FilteredDuplicate = "duplicate"
	// FilteredInactive: the workflow was subscribed when the event was
	// published but no longer active when its execution was queued — the
	// race window between listing subscriptions and queueing.
	FilteredInactive = "inactive"
	// FilteredCondition: the workflow's trigger filter did not admit the
	// event, so no execution was queued for it.
	FilteredCondition = "filter"
)

// Filtered is one workflow the event considered but did not run, and why.
type Filtered struct {
	WorkflowID string `json:"workflowId"`
	// Reason is FilteredDuplicate, FilteredInactive or FilteredCondition.
	Reason string `json:"reason"`
	// Detail says why a FilteredCondition entry was dropped: the filter did
	// not match, or could not be evaluated and why. Empty for other reasons.
	Detail string `json:"detail,omitempty"`
	// ExecutionID is the execution a duplicate was collapsed with. Empty for
	// other reasons.
	ExecutionID string `json:"executionId,omitempty"`
	// Metadata is the workflow's host metadata, as on Matched.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Result is what publishing one event did.
type Result struct {
	// Matched is every workflow that queued an execution, one entry per
	// workflow.
	Matched []Matched `json:"matched"`
	// Filtered is every workflow that was considered and did not run, with
	// the reason.
	Filtered []Filtered `json:"filtered"`
}

// Types lists the event types the tenant's active workflows listen for, so a
// host can skip building and sending an event nobody would receive.
func (service *Service) Types(ctx context.Context, tenant repository.TenantScope) ([]string, error) {
	if tenant.ID == "" {
		return nil, repository.ErrTenantRequired
	}
	return service.subscriptions.HostEventTypes(ctx, tenant)
}

// Publish fans one event out to the tenant's active workflows.
//
// One execution is queued per workflow whose trigger lists the event's type,
// running the workflow's active revision: the queue step re-checks activation
// and the pinned version, so a workflow deactivated between the subscription
// listing and the queue is reported under FilteredInactive rather than run.
// A workflow with several triggers listening for the type queues one
// execution, started from the first of them.
//
// When the event carries an id, each (id, workflow) pair is claimed before
// its execution is queued, so a retried publish — a different idempotency
// key, another process, a request that timed out half way through the
// fan-out — collapses with the first one instead of running the workflow a
// second time. A queue failure is returned as an error rather than silently
// reported: the executions already queued stay queued, and the host's retry,
// deduped per workflow, finishes the fan-out.
//
// A tenant that has used its runs for the month gets an
// *execution.MonthlyLimitError for an event that would start one, and this call
// queues none. It is asked once for the whole event, before the first run, so that
// the limit is not reached between two of its workflows.
func (service *Service) Publish(ctx context.Context, tenant repository.TenantScope, event Event) (Result, error) {
	if tenant.ID == "" {
		return Result{}, repository.ErrTenantRequired
	}
	if strings.TrimSpace(event.Type) == "" {
		return Result{}, fmt.Errorf("event type is required")
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now().UTC()
	}

	targets, err := service.subscriptions.HostEventSubscriptions(ctx, tenant, event.Type)
	if err != nil {
		return Result{}, err
	}

	document, err := event.document()
	if err != nil {
		return Result{}, err
	}

	result := Result{Matched: []Matched{}, Filtered: []Filtered{}}
	reached := make(map[string]bool, len(targets))
	admitted := false
	for index, target := range targets {
		// One execution per workflow: the first trigger node listening for
		// the type, and admitting the event, starts the run; a later node of
		// the same workflow is not a second execution.
		if reached[target.WorkflowID] {
			continue
		}
		triggerItem := item(target.EventPath, document)
		// A trigger whose filter refuses the event hands it to the workflow's
		// next listening trigger, if any. Only when none admits it is the
		// workflow reported as filtered, once, with the last refusal's reason.
		check, err := service.admits(ctx, tenant, target, triggerItem)
		if err != nil {
			return Result{}, err
		}
		if !check.Matched {
			if !laterTriggerOf(targets, index) {
				reached[target.WorkflowID] = true
				result.Filtered = append(result.Filtered, Filtered{
					WorkflowID: target.WorkflowID, Reason: FilteredCondition, Detail: check.Reason,
					Metadata: target.Metadata,
				})
			}
			continue
		}
		reached[target.WorkflowID] = true
		if !admitted {
			if err := service.runner.AdmitMonth(ctx, tenant.ID); err != nil {
				return Result{}, err
			}
			admitted = true
		}

		record, duplicate, err := service.queue(ctx, tenant, event, target, triggerItem)
		if duplicate {
			result.Filtered = append(result.Filtered, Filtered{
				WorkflowID: target.WorkflowID, Reason: FilteredDuplicate, ExecutionID: record.ID,
				Metadata: target.Metadata,
			})
			continue
		}
		if errors.Is(err, repository.ErrNotFound) {
			// The subscription said active and the queue said otherwise: the
			// workflow was deactivated, or its active version replaced, in
			// the window between the two reads.
			result.Filtered = append(result.Filtered, Filtered{
				WorkflowID: target.WorkflowID, Reason: FilteredInactive, Metadata: target.Metadata,
			})
			continue
		}
		if err != nil {
			return Result{}, err
		}
		result.Matched = append(result.Matched, Matched{
			WorkflowID: target.WorkflowID, ExecutionID: record.ID, Metadata: target.Metadata,
		})
	}
	return result, nil
}

// claimAttempts is how often a publish reads its claim again after another
// publish of the same event had it meanwhile.
const claimAttempts = 3

// queue starts one workflow's run of an event, or reports the run an earlier
// publish of the event started.
//
// The claim names the run before it exists. Whatever ends a publish between
// the two (the publisher hangs up, the server or the database dies), its retry
// finds a claim that is still pending and queues the run under the same ID,
// which only one can.
func (service *Service) queue(ctx context.Context, tenant repository.TenantScope, event Event, target repository.HostEventTarget, item json.RawMessage) (record execution.Record, duplicate bool, err error) {
	claimID := event.ID
	if claimID == "" {
		claimID = event.RetryID
	}
	for attempt := 1; ; attempt++ {
		executionID, err := workflow.NewID("exec")
		if err != nil {
			return execution.Record{}, false, err
		}
		if claimID != "" {
			owner, claimed, err := service.claims.ClaimEventDelivery(ctx, tenant.ID, claimID, target.WorkflowID, repository.PendingDelivery(executionID), service.window)
			if err != nil {
				return execution.Record{}, false, err
			}
			if !claimed {
				ownerID, pending := repository.DeliveryExecution(owner)
				if !pending {
					return execution.Record{ID: ownerID}, true, nil
				}
				executionID = ownerID
			}
		}
		claim := repository.QueuedClaim{EventID: claimID, Window: service.window}
		record, err := service.runner.QueueHostEvent(ctx, tenant, claim, executionID, target.WorkflowID, target.WorkflowVersionID, target.NodeID, item)
		if errors.Is(err, repository.ErrClaimLost) && attempt < claimAttempts {
			continue
		}
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			// A retry that arrived meanwhile may have queued it, or the answer
			// to the write was lost on its way.
			if stored, getErr := service.runner.Get(ctx, tenant, executionID); getErr == nil {
				return stored, false, nil
			}
		}
		return record, false, err
	}
}

// admits checks one subscription's trigger filter against the item its
// trigger would emit. An error says that the workflow could not be read: the
// publish fails, and its retry finishes the fan-out.
func (service *Service) admits(ctx context.Context, tenant repository.TenantScope, target repository.HostEventTarget, encoded json.RawMessage) (triggerfilter.Result, error) {
	if target.Filter == nil {
		return triggerfilter.Result{Matched: true}, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return triggerfilter.Result{Reason: fmt.Sprintf("the trigger item could not be read: %v", err)}, nil
	}
	return triggerfilter.CheckFilter(target.Filter, workflow.Item{JSON: decoded}, triggerfilter.Clock{
		Now: service.clock(), Context: ctx,
		Workflow: func() (expression.WorkflowContext, error) {
			return service.runner.TriggerContext(ctx, tenant, target.WorkflowID, target.WorkflowVersionID)
		},
	})
}

// laterTriggerOf reports whether another subscription of the same workflow
// follows the one at index. Subscriptions are listed ordered by workflow, so
// the next entry is the only one to look at.
func laterTriggerOf(targets []repository.HostEventTarget, index int) bool {
	return index+1 < len(targets) && targets[index+1].WorkflowID == targets[index].WorkflowID
}

// document builds the trigger item every matched workflow starts from: the
// event's own type, payload, occurrence time and id.
//
// One shape for every trigger, so a workflow reading `{{ $json.payload }}` or
// branching on `{{ $json.type }}` means the same thing whichever trigger
// family heard the event. The payload passes through as it arrived; an absent
// one becomes an empty object, which is an empty payload rather than a JSON
// null the next node would have to guard against.
func (event Event) document() (map[string]any, error) {
	var payload any = map[string]any{}
	if len(event.Payload) > 0 {
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return nil, fmt.Errorf("event payload is not valid JSON: %w", err)
		}
		if payload == nil {
			payload = map[string]any{}
		}
	}
	document := map[string]any{
		"type":       event.Type,
		"payload":    payload,
		"occurredAt": event.OccurredAt.UTC().Format(time.RFC3339Nano),
	}
	if event.ID != "" {
		document["eventId"] = event.ID
	}
	return document, nil
}

// item is the trigger item for one target: the event document, with the
// event's type also placed at the target's event path.
//
// A pack trigger that opted into host events routes its item to the port
// matching the event, reading the type at the path its webhook deliveries
// use — `event`, for a WAHA-shaped pack. Placing the type there is what makes
// the same ports work for a published event without the pack shipping a
// second routing rule. An empty path, or the path already naming the type,
// needs no second copy.
func item(eventPath string, document map[string]any) json.RawMessage {
	if eventPath == "" || eventPath == "type" {
		encoded, err := json.Marshal(document)
		if err != nil {
			return json.RawMessage(`{}`)
		}
		return encoded
	}
	nested := make(map[string]any, len(document)+1)
	for key, value := range document {
		nested[key] = value
	}
	segments := strings.Split(eventPath, ".")
	cursor := nested
	for _, segment := range segments[:len(segments)-1] {
		next, ok := cursor[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			cursor[segment] = next
		}
		cursor = next
	}
	cursor[segments[len(segments)-1]] = document["type"]
	encoded, err := json.Marshal(nested)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return encoded
}
