package nodes

import (
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"
)

// Concurrent runs on one base each get a slot of their own, a pace apart, so
// together they keep Airtable's rate.
func TestAirtablePacerGivesConcurrentCallersDistinctSlots(t *testing.T) {
	t.Parallel()
	pacer := newAirtablePacer(airtablePacerBases)
	now := time.Unix(1_700_000_000, 0)
	const callers = 50
	waits := make([]time.Duration, callers)
	var group sync.WaitGroup
	for caller := 0; caller < callers; caller++ {
		group.Add(1)
		go func(caller int) {
			defer group.Done()
			waits[caller] = pacer.reserve("appBASE", now, 200*time.Millisecond)
		}(caller)
	}
	group.Wait()
	sort.Slice(waits, func(i, j int) bool { return waits[i] < waits[j] })
	for position, wait := range waits {
		if want := time.Duration(position) * 200 * time.Millisecond; wait != want {
			t.Fatalf("waits = %v, want 0, 200ms, 400ms … one slot each", waits)
		}
	}
	if wait := pacer.reserve("appOTHER", now, 200*time.Millisecond); wait != 0 {
		t.Errorf("another base waited %v, want its own pace", wait)
	}
}

// A rate limit one run waits out holds the base for every run.
func TestAirtablePacerHoldsABaseForARateLimit(t *testing.T) {
	t.Parallel()
	pacer := newAirtablePacer(airtablePacerBases)
	now := time.Unix(1_700_000_000, 0)
	pacer.hold("appBASE", now, now.Add(30*time.Second))
	if wait := pacer.reserve("appBASE", now.Add(time.Second), 200*time.Millisecond); wait != 29*time.Second {
		t.Errorf("wait = %v, want the rest of the 30 seconds", wait)
	}
	// A shorter hold does not cut a longer one short.
	pacer.hold("appBASE", now, now.Add(time.Second))
	if wait := pacer.reserve("appBASE", now.Add(time.Second), 200*time.Millisecond); wait != 29*time.Second+200*time.Millisecond {
		t.Errorf("wait = %v, want the hold and the pace after the last slot", wait)
	}
}

// The pacer remembers a bounded number of bases, forgetting the ones whose
// slot has passed first.
func TestAirtablePacerStaysBounded(t *testing.T) {
	t.Parallel()
	pacer := newAirtablePacer(8)
	now := time.Unix(1_700_000_000, 0)
	for base := 0; base < 100; base++ {
		pacer.reserve(fmt.Sprintf("app%03d", base), now.Add(time.Duration(base)*time.Second), time.Second)
	}
	// All but the last base are past their slot, so they were dropped.
	if size := len(pacer.next); size > 8 {
		t.Errorf("the pacer remembers %d bases, want at most 8", size)
	}
	// Bases all still waiting: the one due first gives way, and the bound holds.
	pacer = newAirtablePacer(4)
	for base := 0; base < 10; base++ {
		pacer.reserve(fmt.Sprintf("app%03d", base), now, time.Duration(base+1)*time.Minute)
	}
	if size := len(pacer.next); size != 4 {
		t.Errorf("the pacer remembers %d bases, want 4", size)
	}
	if _, kept := pacer.next["app009"]; !kept {
		t.Error("the newest base was dropped, want the one due first dropped")
	}
	if _, kept := pacer.next["app000"]; kept {
		t.Error("the base due first is still kept past the bound")
	}
}
