package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// works starts so many workers, and stops them before the test ends.
func (setup *limited) works(t *testing.T, workers int) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	if err := setup.service.Start(ctx, workers); err != nil {
		t.Fatal(err)
	}
	service := setup.service
	t.Cleanup(func() {
		stop()
		drained, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := service.Drain(drained); err != nil {
			t.Errorf("Drain() error = %v", err)
		}
	})
}

// ends waits until the run is over, and is how long it was in the queue and at work.
func (setup *limited) ends(t *testing.T, run string, within time.Duration) time.Duration {
	t.Helper()
	for began := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		if record := setup.read(t, run); ended(record) {
			if record.Status != execution.StatusSucceeded {
				t.Errorf("the run is %s with %s", record.Status, record.Error)
			}
			return record.FinishedAt.Sub(record.StartedAt)
		} else if time.Since(began) > within {
			t.Fatalf("the run is still %s after %s", record.Status, within)
		}
	}
}

// A run that waits for memory holds up nobody else, whatever their input: they are
// claimed, and go back on their own if they have to.
func TestARunWithoutRoomHoldsUpNoOther(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Ordinary", "after test.little"))
	other := setup.pool.Account()
	other.Hold(50 * megabyte)
	_, much := largeInput(40_000)
	setup.works(t, 4)
	var large []string
	for range 6 {
		large = append(large, setup.queueWith(t, id, much))
	}
	for began := time.Now(); setup.service.PutBackForTest() < len(large); time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%d of %d large runs were put back", setup.service.PutBackForTest(), len(large))
		}
	}
	_, objects := largeInput(3000)
	inputs := []json.RawMessage{objects, json.RawMessage(`{"text":"` + strings.Repeat("x", 20_000) + `"}`), json.RawMessage(`{}`)}
	for index := range 30 {
		run := setup.queueWith(t, id, inputs[index%len(inputs)])
		if took := setup.ends(t, run, 5*time.Second); took > 2*time.Second {
			t.Errorf("run %d took %s", index, took)
		}
	}
	for _, run := range large {
		if record := setup.read(t, run); record.Status != execution.StatusQueued {
			t.Errorf("without room a large run is %s", record.Status)
		}
	}
	other.Close()
	for _, run := range large {
		setup.ends(t, run, 20*time.Second)
	}
	if known := setup.service.PutBackForTest(); known != 0 {
		t.Errorf("%d runs that are over are still known", known)
	}
}

// A large input is read once there is memory for it. Every worker takes a run at once,
// and what they read before they ask is counted nowhere.
func TestALargeInputIsReadOnceThereIsRoom(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Input", "after test.count"))
	other := setup.pool.Account()
	other.Hold(50 * megabyte)
	much := json.RawMessage(`{"text":"` + strings.Repeat("x", 3*megabyte) + `"}`)
	var runs []string
	for range 6 {
		runs = append(runs, setup.queueWith(t, id, much))
	}
	setup.works(t, 4)
	for began := time.Now(); setup.service.PutBackForTest() < len(runs); time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%d of %d runs were put back", setup.service.PutBackForTest(), len(runs))
		}
	}
	if read := setup.store.inputs.Load(); read != 0 {
		t.Errorf("%d inputs were read without room for them", read)
	}
	other.Close()
	for _, run := range runs {
		setup.ends(t, run, 20*time.Second)
		if record := setup.read(t, run); !strings.Contains(string(record.Output), fmt.Sprint(3*megabyte)) || len(record.Input) != len(much) {
			t.Errorf("the run gave %.200s and is stored with %d bytes of input, want what its input is long", record.Output, len(record.Input))
		}
	}
	// One goes back once more when others have grown while it read its input.
	if read := setup.store.inputs.Load(); read < int64(len(runs)) || read > 3*int64(len(runs)) {
		t.Errorf("%d inputs were read for %d runs, want each once and a few again", read, len(runs))
	}
	setup.idle(t)
}

// A read that the database does not answer is tried again, and not only once the lease
// of the run is over.
func TestALargeInputIsReadAgainAfterAnError(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.store.noInput.Store(2)
	run := setup.queueWith(t, setup.save(t, chainOf("Input", "after test.count")), json.RawMessage(`{"text":"`+strings.Repeat("x", 3*megabyte)+`"}`))
	setup.works(t, 1)
	setup.ends(t, run, 10*time.Second)
	if record := setup.read(t, run); record.Recovered || setup.store.inputs.Load() != 3 {
		t.Errorf("the run was taken over = %t, its input read %d times, want 3 by one worker", record.Recovered, setup.store.inputs.Load())
	}
	setup.idle(t)
}

// Large runs that wait for memory keep every worker busy and leave their places. A small
// run in the queue goes past them, and no other large one begins there.
func TestASmallRunInTheQueuePassesLargeOnesThatWait(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	other := setup.pool.Account()
	other.Hold(60 * megabyte)
	large, small := setup.save(t, chainOf("Large", "much test.fill 10", "after test.little")), setup.save(t, chainOf("Small", "little test.little"))
	setup.works(t, 2)
	var waiting []string
	for range 5 {
		waiting = append(waiting, setup.queue(t, large))
	}
	setup.until(t, waiting[1], func(execution.Record) bool { return setup.fills["much"].Load() == 2 })
	for index := range 10 {
		if took := setup.ends(t, setup.queue(t, small), 5*time.Second); took > 2*time.Second {
			t.Errorf("small run %d took %s", index, took)
		}
	}
	if begun := setup.fills["much"].Load(); begun != 2 {
		t.Errorf("%d large runs have begun, want no more than there are places", begun)
	}
	other.Close()
	for _, run := range waiting {
		setup.ends(t, run, 20*time.Second)
	}
}

// It passes many that are older too, all with much to begin with.
func TestASmallRunPassesALongQueueOfLargeOnes(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	other := setup.pool.Account()
	other.Hold(60 * megabyte)
	defer other.Close()
	large, small := setup.save(t, chainOf("Large", "much test.fill 10")), setup.save(t, chainOf("Small", "little test.little"))
	body := json.RawMessage(`{"text":"` + strings.Repeat("x", 900<<10) + `"}`)
	running := []string{setup.queue(t, large), setup.queue(t, large)}
	for range 200 {
		setup.queueWith(t, large, body)
	}
	setup.works(t, 2)
	setup.until(t, running[1], func(execution.Record) bool { return setup.fills["much"].Load() == 2 })
	for index := range 5 {
		took := setup.ends(t, setup.queue(t, small), 5*time.Second)
		t.Logf("small run %d took %s", index, took)
		if took > time.Second {
			t.Errorf("small run %d took %s", index, took)
		}
	}
	if begun := setup.fills["much"].Load(); begun != 2 {
		t.Errorf("%d large runs have begun, want no more than there are places", begun)
	}
}

// The run that room was made for gets a place although the only one is left by a run
// that waits for it. It would wait for that one otherwise, until there is no room again.
func TestTheRunThatRoomIsMadeForGetsAPlace(t *testing.T) {
	defer engine.RoomAfterForTest(500 * time.Millisecond)()
	setup := newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	other := setup.pool.Account()
	other.Hold(60 * megabyte)
	grows, large := setup.save(t, chainOf("Grows", "much test.fill 10", "hold test.little")), setup.save(t, chainOf("Large", "after test.little"))
	// Whether a run that was put back is still in the queue is asked when room is made.
	var run atomic.Value
	asked := make(chan bool, 100)
	setup.store.state = func(id string) {
		if id == run.Load() {
			asked <- true
		}
	}
	setup.works(t, 1)
	_, input := largeInput(40_000)
	run.Store(setup.queueWith(t, large, input))
	for began := time.Now(); setup.service.PutBackForTest() == 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("the large run was not put back")
		}
	}
	waits := setup.queue(t, grows)
	setup.until(t, waits, func(execution.Record) bool { return setup.fills["much"].Load() == 1 })
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Fatal("no room was made")
	}
	time.Sleep(20 * time.Millisecond)
	other.Close()
	setup.ends(t, run.Load().(string), 20*time.Second)
	setup.ends(t, waits, 20*time.Second)
	first, last := setup.read(t, run.Load().(string)).NodeRuns[0], setup.read(t, waits).NodeRuns[2]
	if first.NodeID != "manual" || last.NodeID != "hold" || !first.StartedAt.Before(last.StartedAt) {
		t.Errorf("%s of the run that room was made for began %s after %s of the other", first.NodeID, first.StartedAt.Sub(last.StartedAt), last.NodeID)
	}
}

// A small run goes before older large ones of its tenant when it has waited for a while.
// Small ones keep their order among themselves, and so do large ones.
func TestSmallRunsGoBeforeOlderLargeOnes(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	// Before a large one has run, nobody knows it as one.
	first := setup.queueAgo(t, large, time.Hour)
	setup.inOrder(t, 1, first+" first")
	names := []string{
		setup.queueAgo(t, large, 25*time.Second) + " large0",
		setup.queueAgo(t, small, 24*time.Second) + " small0",
		setup.queueAgo(t, large, 20*time.Second) + " large1",
		setup.queueAgo(t, small, 10*time.Second) + " small1",
	}
	// It has not waited yet.
	names = append(names, setup.queueAgo(t, small, -time.Minute)+" young")
	if got, want := setup.inOrder(t, len(names), names...), "small0 small1 large0 large1 young"; got != want {
		t.Errorf("the runs went %q, want %q", got, want)
	}
}

func TestNothingIsLargeBeforeItRan(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	names := []string{setup.queueAgo(t, large, 30*time.Second) + " large", setup.queueAgo(t, small, 20*time.Second) + " small"}
	if got := setup.inOrder(t, len(names), names...); got != "large small" {
		t.Errorf("the runs went %q, want the order in which they came", got)
	}
}

// Once a large run has been in the queue for a minute, it is next.
func TestLargeRunsDoNotFallBehind(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	setup.queue(t, large)
	setup.inOrder(t, 1)
	names := []string{
		setup.queueAgo(t, large, 62*time.Second) + " late0",
		setup.queueAgo(t, large, 61*time.Second) + " late1",
		setup.queueAgo(t, large, 25*time.Second) + " large",
		setup.queueAgo(t, small, 20*time.Second) + " small0",
		setup.queueAgo(t, small, 10*time.Second) + " small1",
	}
	if got, want := setup.inOrder(t, len(names), names...), "late0 late1 small0 small1 large"; got != want {
		t.Errorf("the runs went %q, want %q", got, want)
	}
}

// However many small runs of a tenant go before its large ones, the runs of another
// tenant are claimed when they would be without that.
func TestSmallRunsHoldNoOtherTenantUp(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	setup.queue(t, large)
	setup.inOrder(t, 1)
	mine, theirs := setup.tenant, repository.TenantScope{ID: setup.tenant.ID + "-2"}
	setup.tenant = theirs
	others := setup.save(t, chainOf("Theirs", "other test.little"))

	var names []string
	ago := 25 * time.Second
	for index, what := range strings.Fields("large small small theirs large small theirs theirs small small large theirs small") {
		setup.tenant = mine
		if what == "theirs" {
			setup.tenant = theirs
		}
		run := setup.queueAgo(t, map[string]string{"small": small, "large": large, "theirs": others}[what], ago)
		names, ago = append(names, fmt.Sprint(run, " ", what, index)), ago-time.Second
	}
	setup.tenant = mine
	// Each of theirs is where it was. Between them the small ones go first.
	want := "small1 small2 large0 theirs3 small5 large4 theirs6 theirs7 small8 small9 large10 theirs11 small12"
	if got := setup.inOrder(t, len(names), names...); got != want {
		t.Errorf("the runs went %q, want %q", got, want)
	}
}

// The runs of a tenant at its limit cannot begin, so however old they are, they do not
// keep the small ones of another tenant from going first.
func TestATenantAtItsLimitLeavesTheOrderOfOthersAlone(t *testing.T) {
	setup, small, large := newSmallAndLarge(t)
	setup.queue(t, large)
	setup.inOrder(t, 1)
	mine := setup.tenant
	setup.tenant = repository.TenantScope{ID: mine.ID + "-2"}
	theirs := setup.save(t, chainOf("Theirs", "other test.little"))
	setup.limit(t, 1)
	setup.queueAgo(t, theirs, 50*time.Second)
	setup.queueAgo(t, theirs, 40*time.Second)
	begins := func() string {
		t.Helper()
		record, _, claimed, err := setup.executions.ClaimNext(t.Context(), "another", time.Now().Add(time.Minute))
		if err != nil || !claimed {
			t.Fatalf("ClaimNext() = %v, %v", claimed, err)
		}
		return record.TenantID
	}
	begins()
	setup.tenant = mine
	// Both tenants have one run in progress then, so the other's old one is looked at
	// first.
	setup.queueAgo(t, large, 50*time.Second)
	if tenant := begins(); tenant != mine.ID {
		t.Fatalf("a run of %q began", tenant)
	}
	names := []string{setup.queueAgo(t, large, 20*time.Second) + " large", setup.queueAgo(t, small, 10*time.Second) + " small"}
	if got := setup.inOrder(t, len(names), names...); got != "small large" {
		t.Errorf("the runs went %q, want the small one first", got)
	}
}

// newSmallAndLarge has a workflow with small runs and one with large runs. None ran yet.
func newSmallAndLarge(t *testing.T) (setup *limited, small, large string) {
	t.Helper()
	setup = newLimited(t, 64*megabyte)
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	return setup, setup.save(t, chainOf("Small", "little test.little")), setup.save(t, chainOf("Large", "much test.fill 10"))
}

// Many runs that begin with little and then hold much could keep a large one waiting
// for good. Once it has waited for a while they wait for it.
func TestALargeRunBeginsAmongManyThatGrow(t *testing.T) {
	const roomAfter = time.Second
	defer engine.RoomAfterForTest(roomAfter)()
	setup := newLimited(t, 64*megabyte)
	// Each of these keeps its 3 MB until the next one has its own, so that at every moment
	// one has them, however slow the machine is. Once room may be made for the large run,
	// the last of them ends too, in less time than is given to that at first.
	var holding atomic.Int64
	var over atomic.Bool
	setup.between = func(ctx context.Context) error {
		mine, began := holding.Add(1), time.Now()
		for ctx.Err() == nil && !over.Load() && holding.Load() == mine && (setup.service.WaitedForRoomForTest() < roomAfter || time.Since(began) < roomAfter/4) {
			time.Sleep(5 * time.Millisecond)
		}
		return nil
	}
	grows, large := setup.save(t, chainOf("Grows", "some test.fill 3", "hold test.pause")), setup.save(t, chainOf("Large", "after test.little"))
	setup.works(t, 4)
	stop, stopped, queued := make(chan struct{}), make(chan struct{}), 0
	go func() {
		defer close(stopped)
		for ; ; queued++ {
			select {
			case <-stop:
				return
			case <-time.After(40 * time.Millisecond):
				setup.queue(t, grows)
			}
		}
	}()
	end := sync.OnceFunc(func() {
		over.Store(true)
		close(stop)
		<-stopped
	})
	defer end()
	for began := time.Now(); holding.Load() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 15*time.Second {
			t.Fatal("none of the others began")
		}
	}
	_, much := largeInput(40_000)
	run := setup.queueWith(t, large, much)
	took := setup.ends(t, run, 30*time.Second)
	end()
	t.Logf("it took %s, beside %d others", took, queued)
	if took < roomAfter {
		t.Error("the run did not have to wait, so this test says little")
	}
	// All of them, or the next test on this database finds them in the queue.
	for began, left := time.Now(), int64(1); left > 0; time.Sleep(10 * time.Millisecond) {
		if err := setup.db.Raw("SELECT count(*) FROM executions WHERE tenant_id = ? AND status IN ('queued', 'running')", setup.tenant.ID).Scan(&left).Error; err != nil {
			t.Fatal(err)
		}
		if time.Since(began) > 30*time.Second {
			t.Fatalf("%d of the others do not end", left)
		}
	}
}

// A run is this worker's while its data is read, however long that takes.
func TestARunIsNotTakenOverWhileItsDataIsRead(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.lease = 300 * time.Millisecond
	first := setup.serve(t, setup.pool, "slow")
	second := setup.serve(t, nil, "other")
	setup.service = first
	var after atomic.Int64
	setup.between = func(context.Context) error { after.Add(1); return nil }
	run := setup.queue(t, setup.save(t, chainOf("Waits", "hold test.hold", "send test.pause")))
	setup.together(t, 1)
	time.Sleep(100 * time.Millisecond)
	if _, err := first.SweepWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	setup.store.checkpoint = func(uint) error {
		if reads.Add(1) == 1 {
			time.Sleep(4 * setup.lease)
		}
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := first.RunOnce(context.Background()); err != nil {
			t.Errorf("RunOnce() error = %v", err)
		}
	}()
	for reads.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	for waiting := true; waiting; {
		select {
		case <-done:
			waiting = false
		case <-time.After(20 * time.Millisecond):
			if _, err := second.RunOnce(t.Context()); err != nil {
				t.Errorf("RunOnce() error = %v", err)
			}
		}
	}
	setup.ends(t, run, time.Second)
	if after.Load() != 1 {
		t.Errorf("the step after the wait ran %d times", after.Load())
	}
}

// A run that has lost its lease while its data was read does nothing more.
func TestARunThatWasTakenOverWhileItsDataWasReadDoesNothing(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	var after atomic.Int64
	setup.between = func(context.Context) error { after.Add(1); return nil }
	run := setup.queue(t, setup.save(t, chainOf("Waits", "hold test.hold", "send test.pause")))
	setup.together(t, 1)
	time.Sleep(100 * time.Millisecond)
	if _, err := setup.service.SweepWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.store.checkpoint = func(uint) error {
		defer time.Sleep(2 * setup.lease)
		return setup.db.Exec("UPDATE executions SET lease_owner = 'somebody', lease_expires_at = ? WHERE id = ?", time.Now().UTC().Add(time.Hour), run).Error
	}
	setup.lease = 100 * time.Millisecond
	setup.serve(t, setup.pool, "slow")
	if _, err := setup.service.RunOnce(t.Context()); err != nil {
		t.Errorf("RunOnce() error = %v", err)
	}
	if after.Load() != 0 {
		t.Error("a step ran though another worker has the run")
	}
	setup.idle(t)
	// Nor is it left to the next test, or to the next package on this database.
	if err := setup.db.Exec("UPDATE executions SET status = 'cancelled', finished_at = ? WHERE id = ?", time.Now().UTC(), run).Error; err != nil {
		t.Fatal(err)
	}
}

// Whoever is told that there is room gets it. A run that goes on with more than fits
// beside a body was told so again and again.
func TestARunThatIsToldOfRoomGetsIt(t *testing.T) {
	setup := newLimited(t, 256*megabyte)
	text := json.RawMessage(`{"text":"` + strings.Repeat("x", 14*megabyte) + `"}`)
	run := setup.queueWith(t, setup.save(t, chainOf("Goes on", "hold test.hold", "after test.little")), text)
	setup.together(t, 1)
	time.Sleep(100 * time.Millisecond)
	if _, err := setup.service.SweepWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	setup.pool = runmemory.New(64*megabyte, true)
	setup.serve(t, setup.pool, "smaller")
	body := setup.pool.Body("others", nil)
	if err := body.Read(t.Context(), 8*megabyte); err != nil {
		t.Fatal(err)
	}
	var back atomic.Int64
	setup.store.checkpoint = func(uint) error { body.Close(); return nil }
	setup.store.putBack = func(execution.Record) error { back.Add(1); return nil }
	setup.works(t, 1)
	// Its next step may be too much for this server. This is about it getting there.
	for began := time.Now(); !ended(setup.read(t, run)); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > time.Minute {
			t.Fatalf("the run was put back %d times", back.Load())
		}
	}
	if back.Load() > 1 {
		t.Errorf("the run was put back %d times", back.Load())
	}
}

// A worker that ends between the claim and putting the run back leaves it to the
// next, as at any other time.
func TestARunWhoseWorkerEndsBeforePuttingItBackIsTakenOver(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	// An idle server looks four times a second, and takes over nothing after half a
	// lease of silence.
	setup.lease = time.Second
	setup.serve(t, setup.pool, "ends")
	var ran atomic.Int64
	setup.between = func(context.Context) error { ran.Add(1); return nil }
	_, much := largeInput(40_000)
	run := setup.queueWith(t, setup.save(t, chainOf("Large", "once test.pause")), much)
	other := setup.pool.Account()
	other.Hold(50 * megabyte)
	gone := errors.New("the worker is gone")
	setup.store.putBack = func(execution.Record) error { return gone }
	if _, err := setup.service.RunOnce(t.Context()); !errors.Is(err, gone) {
		t.Fatalf("RunOnce() error = %v", err)
	}
	setup.store.putBack = nil
	setup.serve(t, setup.pool, "next")
	setup.works(t, 2)
	time.Sleep(3 * setup.lease)
	if record := setup.read(t, run); ended(record) || ran.Load() != 0 {
		t.Errorf("without room the run is %s and did %d steps", record.Status, ran.Load())
	}
	other.Close()
	setup.ends(t, run, 10*time.Second)
	if ran.Load() != 1 {
		t.Errorf("its step ran %d times", ran.Load())
	}
}

// Who cancels a run that waits for memory has it cancelled at once.
func TestARunThatWaitsForMemoryIsCancelled(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	_, much := largeInput(40_000)
	run := setup.queueWith(t, setup.save(t, chainOf("Large", "after test.little")), much)
	other := setup.pool.Account()
	other.Hold(50 * megabyte)
	defer other.Close()
	setup.together(t, 1)
	if record, err := setup.service.Cancel(t.Context(), setup.tenant, run); err != nil || record.Status != execution.StatusCancelled {
		t.Errorf("the run is %s, %v", record.Status, err)
	}
	// While it is claimed the worker that puts it back sees to it.
	again := setup.queueWith(t, setup.save(t, chainOf("Large again", "after test.little")), much)
	setup.store.putBack = func(record execution.Record) error {
		_, err := setup.executions.Cancel(t.Context(), setup.tenant, record.ID)
		return err
	}
	setup.together(t, 1)
	if record := setup.read(t, again); record.Status != execution.StatusCancelled {
		t.Errorf("the run that was cancelled meanwhile is %s", record.Status)
	}
}

// The time to queue a run can be up before or after it was stored. Whoever sent it is
// not told that it was refused when it is there.
func TestARunIsQueuedAfterItsTimeWasUp(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	id := setup.save(t, chainOf("Late", "after test.little"))
	stored, err := setup.workflows.Get(t.Context(), setup.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	binding := repository.WebhookBinding{TenantID: setup.tenant.ID, WorkflowID: id, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: "manual"}
	for _, late := range []bool{false, true} {
		// To store the run takes as long as it takes on this machine, so the sender of the
		// late one goes when it is stored, not after a time.
		limit := 100 * time.Millisecond
		if late {
			limit = time.Minute
		}
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		setup.store.queued = func(stored bool) error {
			if stored != late {
				return nil
			}
			if late {
				cancel()
			}
			<-ctx.Done()
			return errors.New("interrupted")
		}
		record, err := setup.service.QueueWebhook(ctx, binding, json.RawMessage(`{}`))
		cancel()
		if late && (err != nil || record.ID == "" || record.TenantID != setup.tenant.ID) {
			t.Errorf("a run that is stored was refused: %+v, %v", record, err)
		} else if !late && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("QueueWebhook() = %q, %v, want that the time was up", record.ID, err)
		}
	}
	setup.together(t, 1)
	page, err := setup.executions.List(t.Context(), setup.tenant, repository.ExecutionFilter{WorkflowID: id})
	if err != nil || len(page.Records) != 1 {
		t.Errorf("%d runs are queued, want one, %v", len(page.Records), err)
	}
}

// Who waits for a run that is over gets its answer while room is made for another run.
func TestAnswersGoOnWhileRoomIsMadeForARun(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.pool.MakeRoom("another", 40*megabyte)
	defer setup.pool.MakeRoom("", 0)
	for name, first := range map[string]bool{"the first caller": true, "a reader": false} {
		soon, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if _, held, err := setup.service.RoomToAnswer(soon, 2*megabyte, first); err != nil {
			t.Errorf("%s: %v", name, err)
		} else {
			held.Close()
		}
		cancel()
	}
	setup.idle(t)
}

// limit has the tenant run no more than so many at once.
func (setup *limited) limit(t *testing.T, runs int) {
	t.Helper()
	settings := fmt.Sprintf(`{"limits":{"maxConcurrentExecutions":%d}}`, runs)
	done := setup.db.Exec("UPDATE tenants SET settings = ? WHERE id = ?", settings, setup.tenant.ID)
	if done.Error == nil && done.RowsAffected == 0 {
		now := time.Now().UTC()
		done = setup.db.Exec("INSERT INTO tenants (id, name, settings, created_at, updated_at) VALUES (?, 'Limited', ?, ?, ?)", setup.tenant.ID, settings, now, now)
	}
	if done.Error != nil {
		t.Fatal(done.Error)
	}
}

// queueAgo queues a run as if it had been a while ago.
func (setup *limited) queueAgo(t *testing.T, workflow string, ago time.Duration) (run string) {
	t.Helper()
	run = setup.queue(t, workflow)
	if err := setup.db.Exec("UPDATE executions SET started_at = ? WHERE id = ?", time.Now().UTC().Add(-ago), run).Error; err != nil {
		t.Fatal(err)
	}
	return run
}

// inOrder has the next runs of the queue run, and says in which order they went by their
// names, "id name" each.
func (setup *limited) inOrder(t *testing.T, count int, names ...string) string {
	t.Helper()
	var order []string
	over := map[string]bool{}
	for range count {
		if worked, err := setup.service.RunOnce(t.Context()); err != nil || !worked {
			t.Fatalf("RunOnce() = %v, %v", worked, err)
		}
		for _, line := range names {
			run, name, _ := strings.Cut(line, " ")
			var left int64
			if err := setup.db.Raw("SELECT count(*) FROM executions WHERE id = ? AND finished_at IS NULL", run).Scan(&left).Error; err != nil {
				t.Fatal(err)
			}
			if !over[run] && left == 0 {
				over[run], order = true, append(order, name)
			}
		}
	}
	return strings.Join(order, " ")
}

// Long runs of one tenant that have all places held up the queued runs of every other
// until one of them was over.
func TestLongRunsOfOneTenantDoNotHoldUpAnothersQueue(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.waitingRuns = 8
	setup.serve(t, setup.pool, "busy-worker")
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 4}); err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	var begun atomic.Int64
	setup.between = func(ctx context.Context) error {
		begun.Add(1)
		select {
		case <-over:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	one := setup.tenant
	long := setup.save(t, chainOf("Long", "waits test.pause"))
	var runs []string
	for range 6 {
		runs = append(runs, setup.queue(t, long))
	}
	setup.works(t, 4)
	for began := time.Now(); begun.Load() < 4; time.Sleep(time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%d of the long runs have begun", begun.Load())
		}
	}
	setup.tenant.ID += "-other"
	small := setup.save(t, chainOf("Small", "little test.little"))
	for index := range 5 {
		if took := setup.ends(t, setup.queue(t, small), 10*time.Second); took > 3*time.Second {
			t.Errorf("run %d of the other tenant took %s", index, took)
		}
	}
	if begun.Load() != 4 {
		t.Errorf("%d long runs have begun, want no more than there are places", begun.Load())
	}
	close(over)
	setup.tenant = one
	for _, run := range runs {
		setup.ends(t, run, 10*time.Second)
	}
}

// However many callers of one tenant wait in the line, the queue has its turns meanwhile,
// that tenant's own older runs included, and so do other tenants' callers.
func TestCallersInTheLineLeaveTheOthersTheirTurns(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	setup.waitingRuns = 8
	setup.serve(t, setup.pool, "busy-worker")
	if err := setup.service.EnableInline(engine.InlineOptions{Concurrency: 4}); err != nil {
		t.Fatal(err)
	}
	setup.between = func(context.Context) error { time.Sleep(5 * time.Millisecond); return nil }
	one, other := setup.tenant, setup.tenant
	other.ID += "-other"
	type small struct {
		binding repository.WebhookBinding
		runs    []string
	}
	flows := map[string]*small{}
	for _, tenant := range []repository.TenantScope{one, other} {
		setup.tenant = tenant
		id := setup.save(t, chainOf("Small", "waits test.pause"))
		stored, err := setup.workflows.Get(t.Context(), tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		flow := &small{binding: repository.WebhookBinding{TenantID: tenant.ID, WorkflowID: id, WorkflowVersionID: stored.ActiveVersion.ID, NodeID: stored.ActiveVersion.Document.Nodes[0].ID}}
		for range 30 {
			flow.runs = append(flow.runs, setup.queue(t, id))
		}
		flows[tenant.ID] = flow
	}
	ask := func(flow *small) error {
		run, err := setup.service.StartInline(t.Context(), flow.binding, engine.Payload{Text: []byte(`{}`)}, false)
		if err == nil {
			<-run.Done()
		}
		return err
	}
	ended := make(chan struct{})
	var callers sync.WaitGroup
	var answered, queued atomic.Int64
	for range 300 {
		callers.Go(func() {
			for {
				select {
				case <-ended:
					return
				default:
				}
				if err := ask(flows[one.ID]); err == nil {
					answered.Add(1)
				} else {
					queued.Add(1)
				}
			}
		})
	}
	setup.works(t, 4)
	for range 10 {
		began := time.Now()
		if err := ask(flows[other.ID]); err != nil || time.Since(began) > time.Second {
			t.Errorf("another tenant's caller waited %s: %v", time.Since(began), err)
		}
	}
	for _, tenant := range []repository.TenantScope{one, other} {
		setup.tenant = tenant
		for _, run := range flows[tenant.ID].runs {
			setup.ends(t, run, 10*time.Second)
		}
	}
	during := answered.Load()
	close(ended)
	callers.Wait()
	if during < 30 || queued.Load() != 0 {
		t.Errorf("%d callers were answered meanwhile, and %d left the line", during, queued.Load())
	}
	setup.tenant = one
}
