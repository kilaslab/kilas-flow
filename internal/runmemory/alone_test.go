package runmemory

import (
	"errors"
	"testing"
)

// A run that starts again alone is alone, also one that starts with no data of its own.
func TestARunThatStartsWithNothingIsAlone(t *testing.T) {
	pool := New(160*mb, true)
	first, second := pool.Account(), pool.Account()
	if err := first.GoOn(Ask{}, 160*mb); err != nil {
		t.Fatal(err)
	}
	if err := second.GoOn(Ask{}, 160*mb); !errors.Is(err, ErrBusy) {
		t.Errorf("a second one begins beside it: %v", err)
	}
	first.Close()
	if err := second.GoOn(Ask{}, 160*mb); err != nil {
		t.Errorf("the second one, once the first is over: %v", err)
	}
	second.Close()
	if len(pool.large) != 0 {
		t.Errorf("%d are counted after the end", len(pool.large))
	}
}

// What the run itself has, its steps and sub-workflows included, nobody gives back while
// it waits. What others have may be given back.
func TestOthersHoldMemory(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) { othersHold(t, New(160*mb, false)) })
	t.Run("PostgreSQL", func(t *testing.T) { othersHold(t, New(160*mb, true)) })
}

func othersHold(t *testing.T, pool *Pool) {
	t.Helper()
	mine := pool.Account()
	defer mine.Close()
	ctx, step := Begin(t.Context(), mine)
	defer step.End()
	inside, sub := Begin(ctx, mine)
	defer sub.End()
	holds := func(when string, want bool) {
		t.Helper()
		if OthersHold(ctx) != want || OthersHold(inside) != want {
			t.Errorf("%s: %t, and %t for a sub-workflow, want %t", when, OthersHold(ctx), OthersHold(inside), want)
		}
	}
	if !OthersHold(t.Context()) {
		t.Error("it is known without a step")
	}
	if err := take(t, mine, 40*mb, 0); err != nil {
		t.Fatal(err)
	}
	if err := Gather(inside, 5*mb); err != nil {
		t.Fatal(err)
	}
	holds("alone", false)

	other := pool.Account()
	if err := take(t, other, 20*mb, 0); err != nil {
		t.Fatal(err)
	}
	holds("beside another run", true)
	other.Close()
	holds("after the other run", false)

	saved := mine.Save(20 * mb)
	holds("while it is saved", true)
	saved()
	holds("once it is saved", false)

	copied := Elsewhere(20 * mb)
	holds("while SQLite copies", true)
	copied()
	script := &Meter{}
	defer script.Close()
	script.Set(20 * mb)
	holds("with a process for scripts", false)
}
