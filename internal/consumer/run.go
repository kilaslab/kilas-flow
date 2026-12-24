package consumer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// steadyAfter is how long a subscription has to stand, if it stored nothing,
// for the next failure to be a first one again. A broker that takes the
// subscription and drops it is not asked every second.
const steadyAfter = time.Minute

// consumer keeps the subscription of one trigger open for one version.
type consumer struct {
	service *Service
	row     repository.ConsumerRow
	log     *slog.Logger

	// ending ends when the consumer is to stop, and done once it has.
	ending context.Context
	stop   context.CancelFunc
	done   chan struct{}
	health *health

	mu sync.Mutex
	// lapse stops the consumer shortly before its lease runs out.
	lapse *time.Timer
	// attempt ends the current subscription, for a new one with the
	// credentials as they are now.
	attempt context.CancelFunc
	// credentials holds when each credential in use had last changed as the
	// subscription was opened.
	credentials map[string]time.Time

	stored atomic.Int64
	// admitted says the queue had room when the subscription was opened, and
	// that nothing was stored for it yet. Its first message is not made to wait
	// again: in a workspace whose queue is always about full, one message could
	// be handed out and given back until its broker drops it.
	admitted atomic.Bool
}

func newConsumer(service *Service, row repository.ConsumerRow) *consumer {
	held := &consumer{
		service: service, row: row, done: make(chan struct{}),
		log: service.log.With("tenant", row.TenantID, "workflow", row.WorkflowID, "node", row.NodeID, "type", row.NodeType),
	}
	held.ending, held.stop = context.WithCancel(context.Background())
	held.health = newHealth(func(ctx context.Context, state repository.ConsumerState) error {
		return service.options.Store.ReportConsumer(ctx, service.owner, row.ID, state)
	}, held.log)
	return held
}

func (held *consumer) ended() bool {
	select {
	case <-held.done:
		return true
	default:
		return false
	}
}

// extend moves the moment the consumer stops by itself. The lease runs at
// least from asked, a reading of this process's monotonic clock from before
// the database was asked for it.
func (held *consumer) extend(asked time.Time, lease time.Duration) {
	held.mu.Lock()
	defer held.mu.Unlock()
	left := time.Until(asked.Add(lease - lease/leaveShare))
	if held.lapse == nil {
		held.lapse = time.AfterFunc(left, func() {
			held.log.Warn("a consumer stops because its lease could not be renewed")
			held.stop()
		})
		return
	}
	// A timer that has fired has stopped the consumer for good.
	if held.lapse.Stop() {
		held.lapse.Reset(left)
	}
}

// follow opens the subscription anew if a credential it was opened with has
// changed. used is what credentialsUsed said before the database was asked, and
// changed the answer. A consumer that has read its credentials again since is
// left alone: the answer may be older than what it read, or not about them, and
// the next look compares anew. The times count as noted from here on, because
// that look can come before the consumer has read them itself.
func (held *consumer) follow(used, changed map[string]time.Time) {
	held.mu.Lock()
	defer held.mu.Unlock()
	if !maps.EqualFunc(used, held.credentials, time.Time.Equal) {
		return
	}
	now := make(map[string]time.Time, len(used))
	for id := range used {
		now[id] = changed[id]
	}
	if maps.EqualFunc(used, now, time.Time.Equal) {
		return
	}
	held.credentials = now
	if held.attempt != nil {
		held.attempt()
	}
}

func (held *consumer) credentialsUsed() map[string]time.Time {
	held.mu.Lock()
	defer held.mu.Unlock()
	return held.credentials
}

// run subscribes again and again until the consumer is stopped.
func (held *consumer) run() {
	defer func() {
		held.mu.Lock()
		held.lapse.Stop()
		held.mu.Unlock()
		held.stop()
		held.health.close()
		close(held.done)
		// Whoever takes its place need not wait for the next tick.
		held.service.poke()
	}()
	var failing failureLog
	var version *workflow.Version
	// dropped says the last subscription failed after it stood.
	dropped := false
	// lasting counts the failures that wait for a person.
	for failures, lasting := 0, 0; ; {
		attempt, forget := held.newAttempt()
		before := held.stored.Load()
		var stands atomic.Pointer[time.Time]
		err := panics.Catch(held.log, "consuming", func() error {
			return held.subscribe(attempt, &version, func() {
				now := time.Now()
				stands.Store(&now)
				held.health.connected()
				if failing.failed() && !dropped {
					held.log.Info("a trigger consumes again")
				}
			})
		})
		if held.ending.Err() != nil {
			forget()
			return
		}
		if attempt.Err() != nil {
			// A credential changed.
			forget()
			held.health.restarts()
			failures, lasting = 0, 0
			continue
		}
		if err == nil {
			err = errors.New("the subscription ended")
		}
		since := stands.Load()
		dropped = since != nil
		steady := dropped && time.Since(*since) >= steadyAfter
		if steady {
			failing = failureLog{}
		}
		if steady || held.stored.Load() > before {
			failures, lasting = 0, 0
		}
		retry := spread(held.service.options.Retry.after(failures))
		if IsLasting(err) {
			retry = held.service.options.LastingRetry.after(lasting)
			lasting++
		}
		if errors.Is(err, errNotOurs) {
			// The service has not looked since. It stops this consumer, and
			// starts one for the version that is active now.
			held.service.poke()
		} else {
			held.health.failed(triggerproblem.Of(err))
			if failing.due(err, time.Now()) {
				held.log.Warn("a trigger cannot consume; it tries again", "failures", failures+1, "next_try", retry.Round(time.Second), "error", clipped(err))
			}
		}
		wait := time.NewTimer(retry)
		failures++
		select {
		case <-attempt.Done():
			// Stopped, or a credential changed: no reason left to wait.
			held.health.restarts()
			failures, lasting = 0, 0
		case <-wait.C:
		}
		wait.Stop()
		forget()
	}
}

// newAttempt is a context that reconnect ends.
func (held *consumer) newAttempt() (context.Context, context.CancelFunc) {
	attempt, cancel := context.WithCancel(held.ending)
	held.mu.Lock()
	defer held.mu.Unlock()
	held.attempt = cancel
	return attempt, cancel
}

// subscribe holds one subscription open.
func (held *consumer) subscribe(ctx context.Context, loaded **workflow.Version, connected func()) error {
	service, tenant := held.service, repository.TenantScope{ID: held.row.TenantID}
	if *loaded == nil {
		question, cancel := context.WithTimeout(ctx, databaseTimeout)
		version, err := service.options.Versions.GetVersionByID(question, tenant, held.row.WorkflowID, held.row.VersionID)
		cancel()
		if err != nil {
			return ownTrouble(fmt.Errorf("read the active version: %w", err))
		}
		*loaded = &version
	}
	document := (*loaded).Document
	node, found := findNode(document, held.row.NodeID)
	if !found {
		return fmt.Errorf("the trigger is not in the active version")
	}
	handler := service.options.Handlers[node.Type]
	if handler == nil {
		return fmt.Errorf("nothing here consumes for a node of type %s", node.Type)
	}
	if err := held.noteCredentials(ctx, node); err != nil {
		return ownTrouble(err)
	}
	// Asked before connecting, and without an end to the patience: a queue
	// that stays full would otherwise have the broker hand out the same
	// messages every minute, and a broker may drop one it handed out too often.
	if err := service.queue.wait(ctx, held.row.TenantID, 0, func() { held.health.waits(triggerproblem.QueueFull) }); err != nil {
		return err
	}
	held.admitted.Store(true)
	return handler.Consume(ctx, Claim{
		TriggerID: held.row.ID, TenantID: held.row.TenantID, WorkflowID: held.row.WorkflowID, VersionID: held.row.VersionID,
		Node: node, Document: document, Request: service.options.Request(held.row.TenantID),
		Logger: held.log, Connected: connected, Impaired: held.health.impair, MaxMessageBytes: service.options.MaxMessageBytes, Budget: service.options.Budget,
	}, held.deliver)
}

// noteCredentials remembers the state of the credentials the subscription is
// about to be opened with. It is read before the credentials are, so an edit in
// between is noticed and not missed.
func (held *consumer) noteCredentials(ctx context.Context, node workflow.Node) error {
	ids := make([]string, 0, len(node.Credentials))
	for _, id := range node.Credentials {
		ids = append(ids, id)
	}
	question, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	changed, err := held.service.options.Store.CredentialsChangedAt(question, ids)
	if err != nil {
		return err
	}
	used := make(map[string]time.Time, len(ids))
	for _, id := range ids {
		used[id] = changed[id]
	}
	held.mu.Lock()
	defer held.mu.Unlock()
	if err := ctx.Err(); err != nil {
		// Ended meanwhile for newer ones, which are noted already.
		return err
	}
	held.credentials = used
	return nil
}

func findNode(document workflow.Document, nodeID string) (workflow.Node, bool) {
	for _, node := range document.Nodes {
		if node.ID == nodeID {
			return node, true
		}
	}
	return workflow.Node{}, false
}

const (
	// sameFailureEvery is how often a failure that goes on is logged, and
	// otherFailureEvery how often one that says something else each time is.
	sameFailureEvery  = 10 * time.Minute
	otherFailureEvery = time.Minute
	loggedErrorBytes  = 500
)

// failureLog decides which failures in a row are worth a line.
type failureLog struct {
	at   time.Time
	text string
}

func (log *failureLog) due(err error, now time.Time) bool {
	text := err.Error()
	quiet := sameFailureEvery
	if text != log.text {
		quiet = otherFailureEvery
	}
	if !log.at.IsZero() && now.Sub(log.at) < quiet {
		return false
	}
	log.at, log.text = now, text
	return true
}

func (log *failureLog) failed() bool { return !log.at.IsZero() }

// clipped bounds what a broker can write into the log with its answers.
func clipped(err error) string {
	text := err.Error()
	if len(text) > loggedErrorBytes {
		return text[:loggedErrorBytes] + "…"
	}
	return text
}
