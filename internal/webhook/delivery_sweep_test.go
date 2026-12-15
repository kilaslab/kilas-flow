package webhook_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

type deliveryPruner struct {
	mu    sync.Mutex
	nows  []time.Time
	batch int
	err   error
}

func (p *deliveryPruner) PruneExpiredDeliveries(_ context.Context, now time.Time, batch int) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nows = append(p.nows, now)
	p.batch = batch
	return 0, p.err
}

func (p *deliveryPruner) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.nows)
}

// The store the server wires in is the one that holds the claims.
var _ webhook.DeliveryPruner = (*repository.GORMWorkflowStore)(nil)

// The sweep runs once at start, at the time it is given, keeps going after a
// failed sweep, and stops with its context.
func TestSweepDeliveriesPrunesAtOnceAndStopsWithItsContext(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	p := &deliveryPruner{err: errors.New("the database is busy")}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		webhook.SweepDeliveries(ctx, p, 5*time.Millisecond, nil, func() time.Time { return now })
	}()
	deadline := time.Now().Add(2 * time.Second)
	for p.calls() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("SweepDeliveries did not stop with its context")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.nows) < 2 {
		t.Fatalf("swept %d times, want a first sweep and another after it failed", len(p.nows))
	}
	if !p.nows[0].Equal(now) || p.batch <= 0 {
		t.Errorf("first sweep at %v with batch %d, want %v and a positive batch", p.nows[0], p.batch, now)
	}
}
