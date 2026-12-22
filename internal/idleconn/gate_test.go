package idleconn_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/idleconn"
)

func TestAGateLetsNoMoreInThanItsLimitWhileTheyComeBack(t *testing.T) {
	t.Parallel()
	var gate idleconn.Gate[string]
	var inside, most, late atomic.Int64
	var group sync.WaitGroup
	for range 40 {
		group.Go(func() {
			for range 5 {
				began := time.Now()
				gate.Enter(context.Background(), "a", 4)
				if time.Since(began) >= idleconn.Patience {
					late.Add(1)
				}
				now := inside.Add(1)
				for {
					seen := most.Load()
					if now <= seen || most.CompareAndSwap(seen, now) {
						break
					}
				}
				time.Sleep(200 * time.Microsecond)
				inside.Add(-1)
				gate.Leave("a")
			}
		})
	}
	group.Wait()
	// One that lost its patience on a slow machine may be inside as well.
	if most.Load() > 4+late.Load() {
		t.Errorf("%d were inside at once with a limit of 4 and %d out of patience", most.Load(), late.Load())
	}
}

// Statements slower than the patience must not make runs queue for one
// another: each goes ahead, as it did before connections were shared.
func TestAGateIsNotALimit(t *testing.T) {
	t.Parallel()
	var gate idleconn.Gate[string]
	gate.Enter(context.Background(), "a", 1)
	began := time.Now()
	gate.Enter(context.Background(), "a", 1)
	if waited := time.Since(began); waited < idleconn.Patience || waited > 20*idleconn.Patience {
		t.Errorf("waited %s, want about %s", waited, idleconn.Patience)
	}
	// With both back the gate is as new, whatever the count was meanwhile.
	gate.Leave("a")
	gate.Leave("a")
	began = time.Now()
	gate.Enter(context.Background(), "a", 1)
	if waited := time.Since(began); waited >= idleconn.Patience {
		t.Errorf("waited %s at a free gate", waited)
	}
}

func TestAGateKeepsLoginsApartAndFollowsTheContext(t *testing.T) {
	t.Parallel()
	var gate idleconn.Gate[string]
	gate.Enter(context.Background(), "a", 1)
	began := time.Now()
	gate.Enter(context.Background(), "b", 1)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	gate.Enter(ended, "a", 1)
	if waited := time.Since(began); waited >= idleconn.Patience {
		t.Errorf("waited %s for another login's connection, or past the end of the context", waited)
	}
	// Two are inside "a" now; one leaving makes no room, the second does.
	entered := make(chan struct{})
	go func() {
		gate.Enter(context.Background(), "a", 1)
		close(entered)
	}()
	time.Sleep(20 * time.Millisecond)
	gate.Leave("a")
	select {
	case <-entered:
		t.Error("a run got in while another still used the only connection")
	case <-time.After(20 * time.Millisecond):
	}
	gate.Leave("a")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Error("nobody told the waiting run")
	}
}
