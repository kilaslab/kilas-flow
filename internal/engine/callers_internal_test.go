package engine

import (
	"strings"
	"testing"
)

func TestRunsWhoseCallersWaitTakeTurns(t *testing.T) {
	var callers callers
	any := func(string, string) bool { return true }
	take := func(count int, may func(run, workflow string) bool) string {
		var runs []string
		for range count {
			runs = append(runs, callers.next(may))
		}
		return strings.Join(runs, " ")
	}
	if next := callers.next(any); next != "" {
		t.Fatalf("nobody waits, and %q is next", next)
	}
	for _, run := range []string{"a1", "a2", "a3", "a4", "b1", "b2", "c1"} {
		callers.add(run[:1], run, "small")
	}
	// Three of them, then one of the rest of the queue. The tenants take turns.
	if got, want := take(10, any), "a1 b1 c1  a2 b2 a3  a4 "; got != want {
		t.Errorf("the turns are %q, want %q", got, want)
	}
	if len(callers.waiting) != 0 {
		t.Errorf("%d are left", len(callers.waiting))
	}

	callers.ahead = 0
	leave := callers.add("a", "large", "big")
	callers.add("a", "gone", "small")()
	callers.add("a", "here", "small")
	small := func(_, workflow string) bool { return workflow == "small" }
	if got := take(3, small); got != "here  " {
		t.Errorf("the turns are %q, want only the small one whose caller is here", got)
	}
	leave()
	if len(callers.waiting) != 0 || callers.turns != nil {
		t.Errorf("after everybody left there are %d callers and the turns of %d tenants", len(callers.waiting), len(callers.turns))
	}
}
