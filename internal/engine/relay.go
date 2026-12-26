package engine

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// relayQueueBytes bounds the notices waiting to be sent. A run's notices are a
// few hundred bytes, so this is only reached after the database has not answered
// for a while. Past it a reader misses steps and words of a run, but never how
// it ended: a notice somebody waits for is kept whatever is waiting.
const relayQueueBytes = 4 << 20

// relayPause is how long a notice waits for others to leave with it. Somebody
// watching a run does not see it. A notice somebody waits for, how a run ended
// or what it answers its caller with, does not wait, and takes the others along.
const relayPause = 10 * time.Millisecond

// eventRelay sends the notices of live events to the other processes, in the
// order they were published and without holding up the run that published them.
//
// Every statement that notifies is a transaction of its own, and commits of
// those stand in one line for the whole database server. A run publishes five
// or six times, so sent one by one they were a tenth of everything a request to
// an API endpoint asked of the database. Here what is published within a moment,
// by any run, goes out together.
type eventRelay struct {
	mu      sync.Mutex
	waiting []string
	bytes   int
	sending bool
	dropped int
	// hurry holds a token once something waiting must not wait.
	hurry chan struct{}
	// idle is closed when the last notice has been sent.
	idle chan struct{}
}

// add queues payloads and reports whether the caller has to start sending.
func (relay *eventRelay) add(payloads []string, urgent bool) bool {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	if relay.hurry == nil {
		relay.hurry = make(chan struct{}, 1)
	}
	if urgent {
		relay.rush()
	}
	size := 0
	for _, payload := range payloads {
		size += len(payload)
	}
	if !urgent && relay.bytes+size > relayQueueBytes {
		relay.dropped += len(payloads)
		return false
	}
	relay.waiting = append(relay.waiting, payloads...)
	relay.bytes += size
	if relay.sending {
		return false
	}
	relay.sending, relay.idle = true, make(chan struct{})
	return true
}

// rush sends what is waiting now. The caller holds mu.
func (relay *eventRelay) rush() {
	select {
	case relay.hurry <- struct{}{}:
	default:
	}
}

// pause waits for more to send, unless something cannot wait.
func (relay *eventRelay) pause() {
	timer := time.NewTimer(relayPause)
	defer timer.Stop()
	select {
	case <-relay.hurry:
	case <-timer.C:
	}
}

// take hands over what is waiting; nothing ends the sending.
func (relay *eventRelay) take() (payloads []string, dropped int) {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	payloads, dropped = relay.waiting, relay.dropped
	relay.waiting, relay.bytes, relay.dropped = nil, 0, 0
	if len(payloads) == 0 && dropped == 0 {
		relay.sending = false
		close(relay.idle)
	}
	return payloads, dropped
}

// wait returns once every notice published before it has been sent, or ctx ends.
func (relay *eventRelay) wait(ctx context.Context) {
	relay.mu.Lock()
	idle, sending := relay.idle, relay.sending
	if sending {
		relay.rush()
	}
	relay.mu.Unlock()
	if !sending {
		return
	}
	select {
	case <-idle:
	case <-ctx.Done():
	}
}

// relayEvents sends until nothing is waiting.
func (service *Service) relayEvents() {
	for {
		service.relay.pause()
		payloads, dropped := service.relay.take()
		if dropped > 0 {
			service.log.Error("live events of runs were not relayed to other processes: the database is too far behind", "events", dropped)
		}
		if len(payloads) == 0 {
			if dropped > 0 {
				continue
			}
			return
		}
		if err := service.relaySend(ExecutionEventsChannel(service.relayPrefix), payloads); err != nil {
			service.log.Error("relay cross-process execution event", "error", err)
		}
	}
}

// ownRunsRemembered is how long a process remembers a run it queued itself.
const ownRunsRemembered = 10 * time.Second

// ownRuns are the runs this process queued a moment ago. The database tells
// every listening process about a queued run, the one that queued it included,
// which has woken a worker for it already: the second worker found it taken.
type ownRuns struct {
	mu     sync.Mutex
	queued map[string]time.Time
	swept  time.Time
}

func (own *ownRuns) add(executionID string) {
	now := time.Now()
	own.mu.Lock()
	defer own.mu.Unlock()
	if own.queued == nil {
		own.queued = map[string]time.Time{}
	}
	if now.Sub(own.swept) > ownRunsRemembered {
		own.swept = now
		for id, at := range own.queued {
			if now.Sub(at) > ownRunsRemembered {
				delete(own.queued, id)
			}
		}
	}
	own.queued[executionID] = now
}

// forget reports whether this process queued the run, once.
func (own *ownRuns) forget(executionID string) bool {
	own.mu.Lock()
	defer own.mu.Unlock()
	_, found := own.queued[executionID]
	delete(own.queued, executionID)
	return found
}

// queueTriggered persists one queued execution and wakes a worker for it.
func (service *Service) queueTriggered(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return execution.Record{}, err
	}
	return service.queueTriggeredAs(ctx, tenant, executionID, workflowID, versionID, trigger, triggerNodeID, input)
}

// queueTriggeredAs is queueTriggered under an ID the caller minted.
func (service *Service) queueTriggeredAs(ctx context.Context, tenant repository.TenantScope, executionID, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	record, err := service.queueOwn(executionID, func() (execution.Record, error) {
		return service.executions.QueueTriggeredAs(ctx, tenant, executionID, workflowID, versionID, trigger, triggerNodeID, input)
	})
	if err == nil {
		service.months.started(tenant.ID)
	}
	return record, err
}

// queueClaimed is queueTriggeredAs for a delivery whose claim names the run.
func (service *Service) queueClaimed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID string, trigger execution.Trigger, triggerNodeID string, input json.RawMessage) (execution.Record, error) {
	record, err := service.queueOwn(executionID, func() (execution.Record, error) {
		return service.executions.QueueClaimed(ctx, tenant, claim, executionID, workflowID, versionID, trigger, triggerNodeID, input)
	})
	if err == nil {
		service.months.started(tenant.ID)
	}
	return record, err
}

// queueOwn stores a run and wakes a worker for it. The run is remembered before
// it is stored: its notice can be here before the call that stored it has
// returned.
func (service *Service) queueOwn(executionID string, store func() (execution.Record, error)) (execution.Record, error) {
	service.own.add(executionID)
	record, err := store()
	if err != nil {
		service.own.forget(executionID)
		return execution.Record{}, err
	}
	service.Wake()
	return record, nil
}
