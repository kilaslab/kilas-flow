package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRunsWhoseCallersWaitTakeTurns(t *testing.T) {
	var callers callers
	anybody := func(*caller) bool { return true }
	// Between them goes what else is in the queue, after it waited that long.
	take := func(count int, may func(*caller) bool, waited time.Duration) string {
		var runs []string
		for range count {
			next := caller{run: "-"}
			if callers.turnBeforeTheRest() {
				if first := callers.next(may); first.run != "" {
					next = first
				}
			}
			if next.run == "-" {
				callers.restHadItsTurn("another", waited)
			} else {
				callers.went(next.run)
			}
			runs = append(runs, next.run)
		}
		return strings.Join(runs, " ")
	}
	if got := take(1, anybody, 0); got != "-" {
		t.Fatalf("nobody waits, and %q is next", got)
	}
	var want []string
	for index := range callersAhead + 2 {
		want = append(want, fmt.Sprint("a", index))
		callers.add("a", want[index], "small")
	}
	callers.add("b", "b0", "small")
	callers.add("c", "c0", "small")
	callers.add("b", "b1", "small")
	// The tenants take turns, and so does the rest of the queue.
	want = append([]string{"a0", "b0", "c0", "a1", "b1"}, want[2:]...)
	want = append(slices.Insert(want, callersAhead, "-"), "-")
	if got, want := take(len(want), anybody, othersWait-1), strings.Join(want, " "); got != want {
		t.Errorf("the turns are %q, want %q", got, want)
	}

	// Once the rest waited for too long, it goes until it did not.
	callers.add("a", "late", "small")
	callers.restHadItsTurn("another", othersWait)
	if got := take(3, anybody, othersWait) + " " + take(1, anybody, othersWait-1) + " " + take(2, anybody, 0); got != "- - - - late -" {
		t.Errorf("the turns are %q, want the rest to go first", got)
	}
	// So it does if it is one that somebody waits for.
	callers.restHadItsTurn("another", othersWait)
	leave := callers.add("a", "large", "big")
	callers.add("a", "next", "small")
	callers.restHadItsTurn("large", othersWait+1)
	if callers.turnBeforeTheRest() {
		t.Error("a caller goes first, while the rest waits for too long")
	}
	callers.restHadItsTurn("large", othersWait-1)
	if got := take(2, anybody, 0); got != "next -" {
		t.Errorf("the turns are %q, want none of the run that went", got)
	}
	leave()

	callers.waiting = nil
	leave = callers.add("a", "large", "big")
	callers.add("a", "gone", "small")()
	here := callers.add("a", "here", "small")
	small := func(waits *caller) bool { return waits.workflow == "small" }
	if got := take(3, small, 0); got != "here - -" {
		t.Errorf("the turns are %q, want only the small one whose caller is here", got)
	}
	leave()
	here()
	if len(callers.waiting) != 0 || callers.turns != nil {
		t.Errorf("after everybody left there are %d callers and the turns of %d tenants", len(callers.waiting), len(callers.turns))
	}
}
