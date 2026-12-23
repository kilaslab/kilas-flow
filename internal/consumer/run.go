package consumer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	firstRetry   = time.Second
	maximumRetry = time.Minute
	// steadyAfter is how long a subscription has to stand, if it stored
	// nothing, for the next failure to be a first one again. A broker that
	// takes the subscription and drops it is not asked every second.
	steadyAfter = time.Minute
)

// consumer keeps the subscription of one trigger open for one version.
type consumer struct {
	service *Service
	row     repository.ConsumerRow
	log     *slog.Logger

	// ending ends when the consumer is to stop, and done once it has.
	ending context.Context
	stop   context.CancelFunc
	done   chan struct{}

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
}

func newConsumer(service *Service, row repository.ConsumerRow) *consumer {
	held := &consumer{
		service: service, row: row, done: make(chan struct{}),
		log: service.log.With("tenant", row.TenantID, "workflow", row.WorkflowID, "node", row.NodeID, "type", row.NodeType),
	}
	held.ending, held.stop = context.WithCancel(context.Background())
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

func (held *consumer) reconnect() {
	held.mu.Lock()
	defer held.mu.Unlock()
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
		close(held.done)
		// Whoever takes its place need not wait for the next tick.
		held.service.poke()
	}()
	var failing failureLog
	var version *workflow.Version
	// dropped says the last subscription failed after it stood.
	dropped := false
	for failures := 0; ; {
		attempt, forget := held.newAttempt()
		before := held.stored.Load()
		var stands atomic.Pointer[time.Time]
		err := panics.Catch(held.log, "consuming", func() error {
			return held.subscribe(attempt, &version, func() {
				now := time.Now()
				stands.Store(&now)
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
			failures = 0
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
			failures = 0
		}
		if errors.Is(err, errNotActive) {
			// The service has not looked since. It stops this consumer, and
			// starts one for the version that is active now.
			held.service.poke()
		} else if failing.due(err, time.Now()) {
			held.log.Warn("a trigger cannot consume; it tries again", "failures", failures+1, "error", clipped(err))
		}
		wait := time.NewTimer(retryAfter(failures))
		failures++
		select {
		case <-attempt.Done():
			// Stopped, or a credential changed: no reason left to wait.
			failures = 0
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
			return fmt.Errorf("read the active version: %w", err)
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
		return err
	}
	// Asked before connecting, and without an end to the patience: a queue
	// that stays full would otherwise have the broker hand out the same
	// messages every minute, and a broker may drop one it handed out too often.
	if err := service.queue.wait(ctx, held.row.TenantID, 0); err != nil {
		return err
	}
	return handler.Consume(ctx, Claim{
		TriggerID: held.row.ID, TenantID: held.row.TenantID, WorkflowID: held.row.WorkflowID, VersionID: held.row.VersionID,
		Node: node, Document: document, Request: service.options.Request(held.row.TenantID),
		Logger: held.log, Connected: connected,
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
	held.credentials = used
	held.mu.Unlock()
	return nil
}

// retryAfter doubles from a second to a minute and takes off up to half, so
// that the consumers of a broker that went away do not come back together.
func retryAfter(failures int) time.Duration {
	delay := maximumRetry
	if failures < 6 {
		delay = min(maximumRetry, firstRetry<<failures)
	}
	return delay/2 + rand.N(delay/2)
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
