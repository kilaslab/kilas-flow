package runmemory

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Those that wait for room are told in the order in which they came, and only as many
// as fit.
func TestWhoWaitsForRoomIsToldInTurn(t *testing.T) {
	pool := New(160*mb, true)
	holder := pool.Account()
	holder.Hold(150 * mb)
	told := make(chan string, 9)
	now := time.Now()
	for _, waits := range []struct {
		run  string
		most int64
		ago  time.Duration
	}{{"third", 60 * mb, 1}, {"first", 60 * mb, 3}, {"small", 20 * mb, 0}, {"second", 90 * mb, 2}, {"gone", 5 * mb, 9}} {
		pool.WhenRoom(waits.run, waits.most, now.Add(-waits.ago*time.Second), func() { told <- waits.run })
	}
	pool.NoRoom("gone")
	next := func(count int) (runs []string) {
		t.Helper()
		for range count {
			select {
			case run := <-told:
				runs = append(runs, run)
			case <-time.After(5 * time.Second):
				t.Fatalf("only %v were told", runs)
			}
		}
		select {
		case run := <-told:
			t.Errorf("%s was told after %v", run, runs)
		case <-time.After(20 * time.Millisecond):
		}
		slices.Sort(runs)
		return runs
	}
	// 150 of the 160 MB: the first two, or the first, the third and the small one.
	holder.Close()
	if runs := next(2); !slices.Equal(runs, []string{"first", "second"}) {
		t.Errorf("%v were told", runs)
	}
}

// While room is made for a run, those with little data go on as ever, and the large
// ones to their end. The others wait, and no longer than that.
func TestRoomIsMadeForOne(t *testing.T) {
	pool := New(160*mb, true)
	large, small, grows := pool.Account(), pool.Account(), pool.Account()
	if err := large.Take(t.Context(), Ask{Data: 40 * mb}); err != nil {
		t.Fatal(err)
	}
	small.Hold(1000)
	grows.Hold(1000)
	started := make(chan struct{})
	pool.WhenRoom("it", 150*mb, time.Now(), func() { close(started) })
	pool.MakeRoom("it")

	if err := small.TryTake(Ask{Data: mb / 2}); err != nil {
		t.Errorf("a small run was refused: %v", err)
	}
	if err := large.TryTake(Ask{Data: 20 * mb}); err != nil {
		t.Errorf("a large run that is under way was refused: %v", err)
	}
	if err := pool.Account().Start(2 * mb); !errors.Is(err, ErrBusy) {
		t.Errorf("another run started with much: %v", err)
	}
	if err := grows.TryTake(Ask{Data: 3 * mb}); !errors.Is(err, ErrBusy) {
		t.Errorf("a run that had little got much: %v", err)
	}
	alert := large.ForErrorWorkflow()
	if err := alert.TryTake(Ask{Data: 3 * mb}); err != nil {
		t.Errorf("the error workflow of a large run was refused: %v", err)
	}
	alert.Close()
	grown := make(chan error, 1)
	go func() { grown <- grows.Take(context.Background(), Ask{Data: 3 * mb}) }()
	large.Close()
	<-started
	it := pool.Account()
	it.Run("it")
	if err := it.Start(25 * mb); err != nil {
		t.Errorf("there was no room for the run it was made for: %v", err)
	}
	select {
	case err := <-grown:
		t.Errorf("the other did not wait: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	pool.MakeRoom("")
	if err := <-grown; err != nil {
		t.Errorf("the other got %v afterwards", err)
	}
	it.Close()
	grows.Close()
	small.Close()
	pool.idle(t)
}
