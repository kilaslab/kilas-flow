package consumer

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// reportAgainAfter is the longest pause after a state that could not be stored.
const reportAgainAfter = 5 * time.Second

// health follows how a trigger's subscription is doing and has that stored, for
// the editor to show. Nothing waits for it: it stores in the background, only
// what differs from what it stored last, and no state in between that is old by
// the time its turn comes.
type health struct {
	store func(ctx context.Context, state repository.ConsumerState) error
	log   *slog.Logger

	// ending ends with close, and idle waits for the write in hand.
	ending context.Context
	end    context.CancelFunc
	idle   sync.WaitGroup

	mu sync.Mutex
	// now is the state to store, and stored the one that is, nil while that is
	// not known.
	now     repository.ConsumerState
	stored  *repository.ConsumerState
	writing bool
	closed  bool

	// since is when the subscription was opened, zero while there is none, and
	// impaired what is wrong with it although it stands.
	since    time.Time
	impaired triggerproblem.Code
	// drops counts the subscriptions in a row that did not stand for
	// steadyAfter. From the second on, the problem stays shown until one does:
	// a broker that takes the subscription and drops it every few seconds would
	// otherwise look well to whoever looks at the right moment.
	drops  int
	steady *time.Timer
}

func newHealth(store func(context.Context, repository.ConsumerState) error, log *slog.Logger) *health {
	health := &health{store: store, log: log}
	health.ending, health.end = context.WithCancel(context.Background())
	return health
}

// connected says that a subscription stands.
func (health *health) connected() {
	health.mu.Lock()
	defer health.mu.Unlock()
	health.since = time.Now()
	if health.drops < 2 {
		health.show(repository.ConsumerState{Connected: true, Problem: health.impaired})
		return
	}
	opened := health.since
	health.steady = time.AfterFunc(steadyAfter, func() {
		health.mu.Lock()
		defer health.mu.Unlock()
		if health.since.Equal(opened) {
			health.drops = 0
			health.show(repository.ConsumerState{Connected: true, Problem: health.impaired})
		}
	})
}

// impair says what is wrong with a subscription that stands, or is about to, and
// None that nothing is any more. It holds until the subscription ends.
func (health *health) impair(problem triggerproblem.Code) {
	health.mu.Lock()
	defer health.mu.Unlock()
	health.impaired = problem
	if health.now.Connected {
		health.show(repository.ConsumerState{Connected: true, Problem: problem})
	}
}

// waits says what keeps the trigger from subscribing at all.
func (health *health) waits(problem triggerproblem.Code) {
	health.mu.Lock()
	defer health.mu.Unlock()
	// Not the broker's doing, and over as soon as a subscription stands.
	health.drops = 0
	health.show(repository.ConsumerState{Problem: problem})
}

// failed says why the subscription ended, or could not be opened.
func (health *health) failed(problem triggerproblem.Code) {
	health.mu.Lock()
	defer health.mu.Unlock()
	if !health.since.IsZero() {
		health.drops++
		if time.Since(health.since) >= steadyAfter {
			health.drops = 0
		}
	}
	health.over()
	health.show(repository.ConsumerState{Problem: problem})
}

// restarts says that the subscription is opened anew because something was
// changed. What is shown stays until it is known how that went.
func (health *health) restarts() {
	health.mu.Lock()
	defer health.mu.Unlock()
	health.over()
	health.drops = 0
}

func (health *health) over() {
	health.since, health.impaired = time.Time{}, triggerproblem.None
	if health.steady != nil {
		health.steady.Stop()
		health.steady = nil
	}
}

// close stops storing. The write in hand is cut short and waited for, so that
// none comes after the lease went to somebody else in this process.
func (health *health) close() {
	health.mu.Lock()
	health.over()
	health.closed = true
	health.mu.Unlock()
	health.end()
	health.idle.Wait()
}

// show has a state stored. The caller holds mu.
func (health *health) show(state repository.ConsumerState) {
	health.now = state
	if health.writing || health.closed || health.stored != nil && *health.stored == state {
		return
	}
	health.writing = true
	health.idle.Go(health.write)
}

// write stores the newest state until that is stored.
func (health *health) write() {
	var failing failureLog
	for {
		health.mu.Lock()
		state := health.now
		if health.stored != nil && *health.stored == state {
			health.writing = false
			health.mu.Unlock()
			return
		}
		health.mu.Unlock()

		ctx, cancel := context.WithTimeout(health.ending, databaseTimeout)
		err := panics.Catch(health.log, "storing how a trigger is doing", func() error { return health.store(ctx, state) })
		cancel()
		if health.ending.Err() != nil {
			return
		}
		health.mu.Lock()
		if health.stored = &state; err != nil {
			// It may have been stored all the same, and only the answer lost.
			health.stored = nil
		}
		health.mu.Unlock()
		switch {
		case err == nil:
			continue
		case errors.Is(err, repository.ErrLeaseLost):
			// The service notices at its next look and stops this consumer.
			// Whoever has the lease now tells its own state.
		case failing.due(err, time.Now()):
			health.log.Warn("how a trigger is doing could not be stored; it is tried again", "error", clipped(err))
		}
		select {
		case <-health.ending.Done():
			return
		case <-time.After(spread(reportAgainAfter)):
		}
	}
}

// ownTrouble names a failure of this server's own, such as its database, which
// is not to be told as one of the broker.
func ownTrouble(err error) error { return triggerproblem.As(triggerproblem.Other, err) }
