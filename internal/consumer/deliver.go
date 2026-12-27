package consumer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// RememberedFor is how long a stored message is known when the broker
	// sends it again.
	RememberedFor = 24 * time.Hour
	// storeTimeout bounds storing one message. It is not cut short when the
	// consumer is told to stop.
	storeTimeout = 8 * time.Second
)

// errNotOurs reports a message this consumer may not store any more.
var errNotOurs = errors.New("the workflow is not active in this version any more, or another process consumes for its trigger")

// Queue stores runs. The engine's Service implements it.
type Queue interface {
	// QueueConsumed stores a run under claim.Lease, or answers with
	// repository.ErrLeaseLost, ErrNotFound or ErrAlreadyQueued.
	QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error)
	// AdmitWebhook answers with execution.ErrTenantQueueFull while a
	// workspace has as many runs waiting as it may.
	AdmitWebhook(ctx context.Context, tenantID string) error
	// AdmitMonth answers with an *execution.MonthlyLimitError once a workspace
	// has used its runs for the month.
	AdmitMonth(ctx context.Context, tenantID string) error
}

// deliver is the consumer's Deliver.
func (held *consumer) deliver(ctx context.Context, message Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !held.admitted.Swap(false) {
		if err := held.service.queue.wait(ctx, held.row.TenantID, held.service.options.QueuePatience, func(triggerproblem.Code) {}); err != nil {
			return err
		}
	}
	release, err := held.service.storing.Acquire(ctx, held.row.TenantID, storingCopies*encodedSize(message.Item()))
	if err != nil {
		return err
	}
	defer release()
	payload, err := json.Marshal(message.Item())
	if err != nil {
		return fmt.Errorf("encode the message: %w", err)
	}
	// The waits can have been long, and the lease can have ended in them.
	if err := ctx.Err(); err != nil {
		return err
	}
	// From here on the message is stored whoever wants this consumer to stop:
	// cut short, nobody would know whether it was.
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	err = held.store(store, message, payload)
	switch {
	case err == nil, errors.Is(err, repository.ErrAlreadyQueued):
		held.stored.Add(1)
		return nil
	case errors.Is(err, repository.ErrLeaseLost), errors.Is(err, repository.ErrNotFound):
		return errNotOurs
	default:
		return ownTrouble(fmt.Errorf("store the run of a message: %w", err))
	}
}

// store queues a message's run, in one transaction with the claim that names
// the message, if it has a key, and with a look at whether the trigger is still
// this process's: what this process believes about its lease can be old by now.
// Any error but ErrAlreadyQueued means that the message may not be stored and
// must come again; nothing here fails open.
func (held *consumer) store(ctx context.Context, message Message, payload json.RawMessage) error {
	executionID, err := workflow.NewID("exec")
	if err != nil {
		return err
	}
	claim := repository.QueuedClaim{
		Lease:  repository.ConsumerLease{TriggerID: held.row.ID, Owner: held.service.owner},
		Repeat: message.Repeat, Window: RememberedFor,
	}
	if message.Key != "" {
		// The row's ID is no route a webhook can have, and is stable for
		// as long as the workflow stays active.
		claim.Route, claim.DeliveryID = held.row.ID, deliveryIDOf(message.Key)
	}
	_, err = held.service.options.Queue.QueueConsumed(ctx, repository.TenantScope{ID: held.row.TenantID}, claim,
		executionID, held.row.WorkflowID, held.row.VersionID, held.row.NodeID, payload)
	return err
}

// deliveryIDOf fits a key of any length into the column.
func deliveryIDOf(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])
}

// queueGate asks whether a workspace's queue has room, for all its consumers
// together and about once a second. The answer in between is the last one, so
// a fast consumer can pass the limit by what it stores in that time. Whether the
// workspace has runs left for the month is asked for every message, which costs
// next to nothing.
type queueGate struct {
	ask   func(ctx context.Context, tenantID string) error
	month func(ctx context.Context, tenantID string) error
	every time.Duration

	mu      sync.Mutex
	tenants map[string]*queueAnswer
}

type queueAnswer struct {
	mu     sync.Mutex
	asked  time.Time
	answer error
}

func newQueueGate(queue Queue, every time.Duration) *queueGate {
	return &queueGate{ask: queue.AdmitWebhook, month: queue.AdmitMonth, every: every, tenants: map[string]*queueAnswer{}}
}

// wait returns nil once there is room, and calls full with what is in the way when
// there is none, and again when that changes. A patience above zero ends the wait
// with the queue's own error.
func (gate *queueGate) wait(ctx context.Context, tenantID string, patience time.Duration, full func(triggerproblem.Code)) error {
	begun, told := time.Now(), triggerproblem.None
	for {
		err := gate.current(ctx, tenantID)
		if err == nil {
			return nil
		}
		problem := triggerproblem.QueueFull
		if _, limited := errors.AsType[*execution.MonthlyLimitError](err); limited {
			problem = triggerproblem.MonthlyLimit
		} else if !errors.Is(err, execution.ErrTenantQueueFull) {
			return ownTrouble(err)
		}
		if patience > 0 && time.Since(begun) >= patience {
			return triggerproblem.As(problem, err)
		}
		if problem != told {
			told = problem
			full(problem)
		}
		pause := time.NewTimer(gate.every)
		select {
		case <-ctx.Done():
			pause.Stop()
			return ctx.Err()
		case <-pause.C:
		}
	}
}

func (gate *queueGate) current(ctx context.Context, tenantID string) error {
	if err := gate.month(ctx, tenantID); err != nil {
		return err
	}
	gate.mu.Lock()
	last := gate.tenants[tenantID]
	if last == nil {
		last = &queueAnswer{}
		gate.tenants[tenantID] = last
	}
	gate.mu.Unlock()

	last.mu.Lock()
	defer last.mu.Unlock()
	if !last.asked.IsZero() && time.Since(last.asked) < gate.every {
		return last.answer
	}
	// The answer is every consumer's, so it is not cut short with this one.
	question, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	last.answer, last.asked = gate.ask(question, tenantID), time.Now()
	return last.answer
}

// forget drops the workspaces nobody consumes for.
func (gate *queueGate) forget(held map[string]*consumer) {
	consuming := make(map[string]struct{}, len(held))
	for _, consumer := range held {
		consuming[consumer.row.TenantID] = struct{}{}
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	for tenantID := range gate.tenants {
		if _, found := consuming[tenantID]; !found {
			delete(gate.tenants, tenantID)
		}
	}
}
