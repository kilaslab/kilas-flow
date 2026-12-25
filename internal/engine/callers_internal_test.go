package engine

import (
	"fmt"
	"slices"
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
	want = slices.Insert(want, callersAhead, "")
	if got, want := take(len(want)+1, any), strings.Join(want, " ")+" "; got != want {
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
