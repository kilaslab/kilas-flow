package engine_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/nodes"
)

// aService is one that answers nobody before it is told to.
type aService struct {
	asked, answer chan struct{}
}

var errAnswered = errors.New("the service answered")

func (setup *limited) aService() *aService {
	service := &aService{make(chan struct{}, 100), make(chan struct{})}
	setup.between = func(ctx context.Context) error {
		service.asked <- struct{}{}
		waits, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		go func() { <-service.answer; stop(errAnswered) }()
		if _ = awaiting.Pause(waits, time.Hour); errors.Is(context.Cause(waits), errAnswered) {
			return nil
		}
		return ctx.Err()
	}
	return service
}

// hears waits until so many runs ask, and reports whether they do.
func (service *aService) hears(runs int, within time.Duration) bool {
	end := time.After(within)
	for range runs {
		select {
		case <-service.asked:
		case <-end:
			return false
		}
	}
	return true
}

// Many more runs of the queue than there are workers wait for a service at once, and
// others go on beside them. Each has a worker of its own meanwhile, and in the end only
// those of the pool are left.
func TestRunsOfTheQueueWaitBeside(t *testing.T) {
	for _, kind := range []string{"requests", "workers"} {
		t.Run(kind, func(t *testing.T) {
			setup := newLimited(t, 64*megabyte)
			setup.waitingRuns = 40
			setup.serve(t, setup.pool, "worker")
			if kind == "requests" {
				if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
					t.Fatal(err)
				}
			}
			slow, small := setup.save(t, chainOf("Slow", "ask test.pause", "after test.little")), setup.save(t, chainOf("Small", "little test.little"))
			service := setup.aService()
			setup.works(t, 2)
			var waiting, owners []string
			for range 20 {
				waiting = append(waiting, setup.queue(t, slow))
			}
			if !service.hears(20, 10*time.Second) {
				t.Fatal("not all runs that only wait are under way at once")
			}
			for index := range 5 {
				if took := setup.ends(t, setup.queue(t, small), 5*time.Second); took > 2*time.Second {
					t.Errorf("small run %d took %s", index, took)
				}
			}
			for _, run := range waiting {
				owners = append(owners, setup.read(t, run).LeaseOwner)
			}
			slices.Sort(owners)
			if len(slices.Compact(owners)) != 20 {
				t.Errorf("two runs have one worker: %q", owners)
			}
			close(service.answer)
			for _, run := range waiting {
				setup.ends(t, run, 10*time.Second)
			}
			if len(service.asked) != 0 {
				t.Errorf("%d runs asked twice", len(service.asked))
			}
			for began := time.Now(); setup.service.StandInsForTest() != 0; time.Sleep(5 * time.Millisecond) {
				if time.Since(began) > 5*time.Second {
					t.Fatalf("%d workers too many are left", setup.service.StandInsForTest())
				}
			}
		})
	}
}

// Where a number of runs was set, those that wait count for it.
func TestTheNumberOfRunsThatWasSetHolds(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	slow := setup.save(t, chainOf("Slow", "ask test.pause", "after test.little"))
	service := setup.aService()
	setup.works(t, 2)
	var runs []string
	for range 5 {
		runs = append(runs, setup.queue(t, slow))
	}
	if !service.hears(2, 10*time.Second) || service.hears(1, 300*time.Millisecond) {
		t.Error("not two runs are under way at once")
	}
	close(service.answer)
	for _, run := range runs {
		setup.ends(t, run, 10*time.Second)
	}
}

// A run that waits for a service without a place can be cancelled, and a server that
// stops waits for it.
func TestRunsThatWaitCancelledAndDrained(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.waitingRuns = 40
	setup.serve(t, setup.pool, "worker")
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	slow := setup.save(t, chainOf("Slow", "ask test.pause", "after test.little"))
	service := setup.aService()
	setup.works(t, 1)
	var runs []string
	for range 8 {
		runs = append(runs, setup.queue(t, slow))
	}
	if !service.hears(8, 10*time.Second) {
		t.Fatal("not all runs that only wait are under way at once")
	}
	if _, err := setup.service.Cancel(t.Context(), setup.tenant, runs[3]); err != nil {
		t.Fatal(err)
	}
	setup.until(t, runs[3], func(record execution.Record) bool { return record.Status == execution.StatusCancelled })
	var stopped sync.WaitGroup
	stopped.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := setup.service.Drain(ctx); err != nil {
			t.Errorf("Drain() error = %v", err)
		}
	})
	<-setup.service.DrainBegunForTest()
	late := setup.queue(t, slow)
	time.Sleep(100 * time.Millisecond)
	close(service.answer)
	stopped.Wait()
	for index, run := range runs {
		want := execution.StatusSucceeded
		if index == 3 {
			want = execution.StatusCancelled
		}
		if record := setup.read(t, run); record.Status != want {
			t.Errorf("run %d is %s", index, record.Status)
		}
	}
	if record := setup.read(t, late); record.Status != execution.StatusQueued {
		t.Errorf("a run that came after the stop is %s", record.Status)
	}
}

// Runs whose time is up while they wait for a service without a place wait for one before
// their error workflows, which work as any run does.
func TestErrorWorkflowsHavePlaces(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.waitingRuns = 100
	setup.serve(t, setup.pool, "worker")
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	var working, most, told atomic.Int64
	setup.between = func(ctx context.Context) error {
		if until, ok := ctx.Deadline(); ok && time.Until(until) < 2*time.Second {
			return awaiting.Pause(ctx, time.Hour)
		}
		now := working.Add(1)
		for before := most.Load(); now > before && !most.CompareAndSwap(before, now); before = most.Load() {
		}
		time.Sleep(100 * time.Millisecond)
		working.Add(-1)
		told.Add(1)
		return nil
	}
	alert := chainOf("Alert", "tell test.pause")
	alert.Nodes[0].Type = nodes.ErrorTriggerNodeType
	document := chainOf("Slow", "ask test.pause")
	document.Settings["errorWorkflow"], document.Settings["executionTimeout"] = setup.save(t, alert), 1.0
	slow := setup.save(t, document)
	for range 12 {
		setup.queue(t, slow)
	}
	setup.works(t, 2)
	for began := time.Now(); told.Load() < 12; time.Sleep(10 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatalf("%d of 12 error workflows ran", told.Load())
		}
	}
	if most.Load() > 2 {
		t.Errorf("%d error workflows work at once in 2 places", most.Load())
	}
}

// Runs whose service answers them all at once wait for their places as they would have
// waited in the queue, where their time does not count.
func TestTheTimeOfRunsThatWaitForTheirPlacesDoesNotCount(t *testing.T) {
	for _, of := range []string{"run", "node"} {
		t.Run(of, func(t *testing.T) { timeStandsStill(t, of == "node") })
	}
}

func timeStandsStill(t *testing.T, ofNode bool) {
	setup := newLimited(t, 64*megabyte)
	setup.waitingRuns = 100
	setup.serve(t, setup.pool, "worker")
	setup.between = func(ctx context.Context) error {
		for range 3 {
			if err := awaiting.Pause(ctx, 150*time.Millisecond); err != nil {
				return err
			}
		}
		return nil
	}
	document := chainOf("Slow", "ask test.pause", "after test.work")
	if ofNode {
		document.Nodes[1].Settings = map[string]any{"timeoutSeconds": 1.0}
	} else {
		document.Settings["executionTimeout"] = 3.0
	}
	slow := setup.save(t, document)
	var runs []string
	for range 24 {
		runs = append(runs, setup.queue(t, slow))
	}
	setup.works(t, 2)
	for _, run := range runs {
		setup.until(t, run, func(record execution.Record) bool { return record.FinishedAt != nil })
		if record := setup.read(t, run); record.Status != execution.StatusSucceeded {
			t.Errorf("a run ended as %s: %s", record.Status, record.Error)
		}
	}
}
