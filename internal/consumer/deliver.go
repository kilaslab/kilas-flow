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
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// RememberedFor is how long a stored message is known when the broker
	// sends it again.
	RememberedFor = 24 * time.Hour
	// storeTimeout bounds storing one message. It is not cut short when the
	// consumer is told to stop.
	storeTimeout = 8 * time.Second
	// claimAttempts is how often a message's claim is read again after
	// somebody else had it meanwhile.
	claimAttempts = 3
)

// errNotActive reports a message for a version that no longer runs.
var errNotActive = errors.New("the workflow is not active in this version any more")

// Queue stores runs. The engine's Service implements it.
type Queue interface {
	QueueConsumed(ctx context.Context, tenant repository.TenantScope, claim repository.QueuedClaim, executionID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) (execution.Record, error)
	// AdmitWebhook answers with execution.ErrTenantQueueFull while a
	// workspace has as many runs waiting as it may.
	AdmitWebhook(ctx context.Context, tenantID string) error
}

// DeliveryClaims remembers messages, as it does the deliveries of webhooks.
type DeliveryClaims interface {
	ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error)
}

// deliver is the consumer's Deliver.
func (held *consumer) deliver(ctx context.Context, message Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := json.Marshal(message.JSON)
	if err != nil {
		return fmt.Errorf("encode the message: %w", err)
	}
	if err := held.service.queue.wait(ctx, held.row.TenantID, held.service.options.QueuePatience); err != nil {
		return err
	}
	// From here on the message is stored whoever wants this consumer to stop:
	// cut short, nobody would know whether it was.
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := held.store(store, message, payload); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return errNotActive
		}
		return fmt.Errorf("store the run of a message: %w", err)
	}
	held.stored.Add(1)
	return nil
}

// store queues a message's run, together with the claim that names the message
// if it has a key. Any error means that the message may not be stored and must
// come again; nothing here fails open.
func (held *consumer) store(ctx context.Context, message Message, payload json.RawMessage) error {
	for attempt := 1; ; attempt++ {
		executionID, err := workflow.NewID("exec")
		if err != nil {
			return err
		}
		var claim repository.QueuedClaim
		if message.Key != "" {
			// The row's ID is no route a webhook can have, and is stable for
			// as long as the workflow stays active.
			deliveryID := deliveryIDOf(message.Key)
			owner, claimed, err := held.service.options.Claims.ClaimDelivery(ctx, held.row.TenantID, held.row.ID, deliveryID,
				repository.PendingDelivery(executionID), RememberedFor)
			if err != nil {
				return err
			}
			claim = repository.QueuedClaim{Route: held.row.ID, DeliveryID: deliveryID, Window: RememberedFor}
			if !claimed {
				stored, pending := repository.DeliveryExecution(owner)
				switch {
				case !message.Repeat:
					// Another message of the same key: its publisher reuses
					// them. This one was never here, so it runs.
					claim = repository.QueuedClaim{}
				case !pending:
					return nil
				default:
					// Claimed, and never stored: whoever stores it first
					// under this ID has it.
					executionID = stored
				}
			}
		}
		_, err = held.service.options.Queue.QueueConsumed(ctx, repository.TenantScope{ID: held.row.TenantID}, claim,
			executionID, held.row.WorkflowID, held.row.VersionID, held.row.NodeID, payload)
		if errors.Is(err, repository.ErrClaimLost) && attempt < claimAttempts {
			continue
		}
		return err
	}
}

// deliveryIDOf fits a key of any length into the column.
func deliveryIDOf(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])
}

// queueGate asks whether a workspace's queue has room, for all its consumers
// together and about once a second. The answer in between is the last one, so
// a fast consumer can pass the limit by what it stores in that time.
type queueGate struct {
	ask   func(ctx context.Context, tenantID string) error
	every time.Duration

	mu      sync.Mutex
	tenants map[string]*queueAnswer
}

type queueAnswer struct {
	mu     sync.Mutex
	asked  time.Time
	answer error
}

func newQueueGate(ask func(context.Context, string) error, every time.Duration) *queueGate {
	return &queueGate{ask: ask, every: every, tenants: map[string]*queueAnswer{}}
}

// wait returns nil once there is room. A patience above zero ends the wait
// with the queue's own error.
func (gate *queueGate) wait(ctx context.Context, tenantID string, patience time.Duration) error {
	begun := time.Now()
	for {
		err := gate.current(ctx, tenantID)
		if !errors.Is(err, execution.ErrTenantQueueFull) {
			return err
		}
		if patience > 0 && time.Since(begun) >= patience {
			return err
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
