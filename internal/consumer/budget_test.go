package consumer_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/consumer"
)

// asked is a request for bytes that may have to wait.
type asked struct {
	release func()
	err     error
	done    chan struct{}
}

func ask(ctx context.Context, budget *consumer.Budget, tenantID string, bytes int64) *asked {
	request := &asked{done: make(chan struct{})}
	started := make(chan struct{})
	go func() {
		close(started)
		request.release, request.err = budget.Acquire(ctx, tenantID, bytes)
		close(request.done)
	}()
	<-started
	return request
}

func (request *asked) waits(t *testing.T, what string) {
	t.Helper()
	select {
	case <-request.done:
		t.Fatalf("%s did not wait (%v)", what, request.err)
	case <-time.After(50 * time.Millisecond):
	}
}

func (request *asked) granted(t *testing.T, what string) func() {
	t.Helper()
	select {
	case <-request.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s still waits", what)
	}
	if request.err != nil {
		t.Fatalf("%s: %v", what, request.err)
	}
	return request.release
}

func TestABudgetIsSharedInTheOrderItWasAskedFor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	budget := consumer.NewBudget(400)
	first := ask(ctx, budget, "a", 60).granted(t, "the first message")
	second := ask(ctx, budget, "a", 40).granted(t, "the second message")
	large := ask(ctx, budget, "a", 90)
	large.waits(t, "a message past the workspace's quarter")
	small := ask(ctx, budget, "a", 1)
	small.waits(t, "a small message behind the one that waits")
	elsewhere := []func(){}
	for _, tenant := range []string{"b", "c", "d"} {
		elsewhere = append(elsewhere, ask(ctx, budget, tenant, 100).granted(t, "another workspace"))
	}
	fifth := ask(ctx, budget, "e", 100)
	fifth.waits(t, "a message past the whole budget")
	sixth := ask(ctx, budget, "f", 1)
	sixth.waits(t, "a message behind one that waits for the whole budget")

	first()
	first()
	large.waits(t, "the large message with a part of its room free")
	fifth.waits(t, "the fifth workspace with a part of its room free")
	second()
	releaseLarge := large.granted(t, "the large message")
	small.granted(t, "the small one behind it")()
	fifth.waits(t, "the fifth workspace, which asked later")
	elsewhere[0]()
	fifth.granted(t, "the fifth workspace")()
	sixth.granted(t, "the sixth workspace")()
	releaseLarge()

	// More than a quarter gets its turn when the workspace holds nothing.
	huge := ask(ctx, budget, "a", 5000).granted(t, "a message larger than the budget")
	next := ask(ctx, budget, "a", 1)
	next.waits(t, "the next message")
	huge()
	next.granted(t, "the next message")()

	var none *consumer.Budget
	ask(ctx, none, "a", 1<<40).granted(t, "no budget")()
}

func TestAWaitForABudgetThatIsGivenUpHoldsNothing(t *testing.T) {
	t.Parallel()
	budget := consumer.NewBudget(400)
	held := ask(context.Background(), budget, "a", 50).granted(t, "the first message")
	ctx, cancel := context.WithCancel(context.Background())
	large := ask(ctx, budget, "a", 100)
	behind := ask(context.Background(), budget, "a", 50)
	large.waits(t, "the large message")
	cancel()
	<-large.done
	if !errors.Is(large.err, context.Canceled) {
		t.Errorf("error = %v, want the context's", large.err)
	}
	behind.granted(t, "the message behind the one that gave up")()
	held()
	ask(context.Background(), budget, "a", 100).granted(t, "the whole share")()
}

func TestABudgetIsNeverOverdrawn(t *testing.T) {
	t.Parallel()
	const total = 1000
	budget := consumer.NewBudget(total)
	var all atomic.Int64
	var each [6]atomic.Int64
	var working sync.WaitGroup
	for worker := range 48 {
		working.Go(func() {
			tenant := worker % len(each)
			for range 300 {
				bytes := 1 + rand.Int64N(total/4)
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rand.Int64N(int64(2*time.Millisecond))))
				release, err := budget.Acquire(ctx, strconv.Itoa(tenant), bytes)
				cancel()
				if err != nil {
					continue
				}
				if held, own := all.Add(bytes), each[tenant].Add(bytes); held > total || own > total/4 {
					t.Errorf("%d bytes are held, %d by one workspace", held, own)
				}
				each[tenant].Add(-bytes)
				all.Add(-bytes)
				release()
			}
		})
	}
	working.Wait()
	for tenant := range 4 {
		ask(context.Background(), budget, strconv.Itoa(tenant), total/4).granted(t, "what was given back")
	}
}
