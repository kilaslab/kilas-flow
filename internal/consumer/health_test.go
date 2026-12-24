package consumer

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// reports is a store that takes a second for each write.
type reports struct {
	mu   sync.Mutex
	got  []string
	fail error
}

func (reports *reports) store(ctx context.Context, state repository.ConsumerState) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
	}
	reports.mu.Lock()
	defer reports.mu.Unlock()
	if reports.fail != nil {
		return reports.fail
	}
	text := string(state.Problem)
	if state.Connected {
		text = strings.TrimSpace("connected " + text)
	}
	reports.got = append(reports.got, text)
	return nil
}

func (reports *reports) failing(err error) {
	reports.mu.Lock()
	defer reports.mu.Unlock()
	reports.fail = err
}

// since are the states stored since the last call, once none is on its way.
func (reports *reports) since(wait time.Duration) []string {
	time.Sleep(wait)
	synctest.Wait()
	reports.mu.Lock()
	defer reports.mu.Unlock()
	got := reports.got
	reports.got = nil
	return got
}

func followed(t *testing.T, run func(t *testing.T, health *health, stored *reports)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		stored := &reports{}
		health := newHealth(stored.store, slog.New(slog.DiscardHandler))
		run(t, health, stored)
		health.close()
	})
}

func wants(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: stored %q, want %q", what, got, want)
	}
}

func TestOnlyAChangeOfATriggersStateIsStored(t *testing.T) {
	t.Parallel()
	followed(t, func(t *testing.T, health *health, stored *reports) {
		health.connected()
		wants(t, "connected", stored.since(3*time.Second), "connected")
		time.Sleep(steadyAfter)
		health.failed(triggerproblem.Unreachable)
		wants(t, "lost", stored.since(3*time.Second), "unreachable")
		for range 20 {
			health.failed(triggerproblem.Unreachable)
			time.Sleep(2 * time.Second)
		}
		wants(t, "still away", stored.since(0))
		health.failed(triggerproblem.LoginRefused)
		wants(t, "something else", stored.since(3*time.Second), "login_refused")
		health.connected()
		wants(t, "connected again", stored.since(3*time.Second), "connected")
		health.failed(triggerproblem.Unreachable)
		time.Sleep(time.Millisecond)
		health.failed(triggerproblem.Timeout)
		health.connected()
		wants(t, "a blip while the first of it was written", stored.since(5*time.Second), "unreachable", "connected")
	})
}

// A broker that takes the subscription and drops it again looks well in between.
func TestATriggerThatKeepsBeingDroppedIsNotShownAsWell(t *testing.T) {
	t.Parallel()
	followed(t, func(t *testing.T, health *health, stored *reports) {
		for range 10 {
			health.connected()
			time.Sleep(5 * time.Second)
			health.failed(triggerproblem.NotFound)
			time.Sleep(5 * time.Second)
		}
		wants(t, "dropped ten times", stored.since(0), "connected", "not_found", "connected", "not_found")
		health.connected()
		health.impair(triggerproblem.PartitionOffline)
		wants(t, "not steady yet", stored.since(steadyAfter-time.Second))
		wants(t, "steady", stored.since(4*time.Second), "connected partition_offline")
		health.failed(triggerproblem.Unreachable)
		time.Sleep(time.Millisecond)
		health.connected()
		wants(t, "one drop later", stored.since(4*time.Second), "unreachable", "connected")

		// What somebody changed may have ended it, so it is not held against it.
		health.failed(triggerproblem.NotFound)
		health.connected()
		health.failed(triggerproblem.NotFound)
		_ = stored.since(5 * time.Second)
		health.restarts()
		health.connected()
		wants(t, "after a change", stored.since(4*time.Second), "connected")
	})
}

func TestWhatIsWrongWithAStandingSubscriptionEndsWithIt(t *testing.T) {
	t.Parallel()
	followed(t, func(t *testing.T, health *health, stored *reports) {
		health.impair(triggerproblem.PartitionOffline)
		wants(t, "before it stands", stored.since(3*time.Second))
		health.connected()
		wants(t, "standing", stored.since(3*time.Second), "connected partition_offline")
		health.impair(triggerproblem.None)
		wants(t, "whole again", stored.since(3*time.Second), "connected")
		health.impair(triggerproblem.PartitionOffline)
		health.failed(triggerproblem.Unreachable)
		wants(t, "over", stored.since(3*time.Second), "unreachable")
		health.waits(triggerproblem.QueueFull)
		wants(t, "waiting", stored.since(3*time.Second), "queue_full")
		health.connected()
		wants(t, "a new one", stored.since(3*time.Second), "connected")
	})
}

func TestAStateThatCouldNotBeStoredIsStoredLater(t *testing.T) {
	t.Parallel()
	followed(t, func(t *testing.T, health *health, stored *reports) {
		stored.failing(errors.New("the database is away"))
		health.failed(triggerproblem.Unreachable)
		wants(t, "the database is away", stored.since(time.Minute))
		health.connected()
		stored.failing(nil)
		// The write that failed may have been stored: the state that was known
		// before it is written again.
		if got := stored.since(reportAgainAfter + 3*time.Second); len(got) == 0 || got[len(got)-1] != "connected" {
			t.Errorf("stored %q once the database was back, want the newest state last", got)
		}
	})
}

// A write whose answer is lost was stored, and what the row says is then not
// known any more.
func TestAWriteWhoseAnswerIsLostIsNotTakenForNone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stored := &reports{}
		lost := false
		health := newHealth(func(ctx context.Context, state repository.ConsumerState) error {
			err := stored.store(ctx, state)
			if lost {
				lost = false
				return errors.New("the connection was lost")
			}
			return err
		}, slog.New(slog.DiscardHandler))
		defer health.close()
		health.connected()
		wants(t, "connected", stored.since(3*time.Second), "connected")
		time.Sleep(steadyAfter)
		lost = true
		health.failed(triggerproblem.Unreachable)
		time.Sleep(1500 * time.Millisecond)
		health.connected()
		wants(t, "back before the next try", stored.since(reportAgainAfter+3*time.Second), "unreachable", "connected")
	})
}

func TestAFullQueueIsNotHeldAgainstTheBroker(t *testing.T) {
	t.Parallel()
	followed(t, func(t *testing.T, health *health, stored *reports) {
		for range 3 {
			health.connected()
			health.failed(triggerproblem.QueueFull)
		}
		health.waits(triggerproblem.QueueFull)
		health.connected()
		wants(t, "room again", stored.since(3*time.Second), "connected")
	})
}

// The lease can go to another consumer of this process next, under the same name.
func TestNothingIsStoredOnceTheConsumerEnded(t *testing.T) {
	t.Parallel()
	for name, begin := range map[string]func(*health, *reports){
		"a write in hand": func(health *health, _ *reports) { health.failed(triggerproblem.Unreachable) },
		"a write to repeat": func(health *health, stored *reports) {
			stored.failing(errors.New("away"))
			health.connected()
			_ = stored.since(3 * time.Second)
		},
		"not known as steady": func(health *health, stored *reports) {
			for range 3 {
				health.connected()
				health.failed(triggerproblem.NotFound)
			}
			health.connected()
			_ = stored.since(5 * time.Second)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				stored := &reports{}
				health := newHealth(stored.store, slog.New(slog.DiscardHandler))
				begin(health, stored)
				began := time.Now()
				health.close()
				if took := time.Since(began); took > 0 {
					t.Errorf("closing took %s", took)
				}
				stored.failing(nil)
				health.connected()
				health.impair(triggerproblem.PartitionOffline)
				wants(t, "after the end", stored.since(2*steadyAfter))
			})
		})
	}
}
