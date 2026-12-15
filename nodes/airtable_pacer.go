package nodes

import (
	"sync"
	"time"
)

// airtablePacerBases bounds how many bases the shared pacer remembers. A base
// whose next slot has passed carries nothing worth keeping, so the bound only
// matters when that many bases are being written at once.
const airtablePacerBases = 4096

// airtablePacer spaces the requests to each base across every run of every
// Airtable node in the process, because Airtable's five requests a second are
// counted per base, not per run. It holds no goroutine: a caller reserves a
// slot under the lock and waits for it on its own.
type airtablePacer struct {
	mu sync.Mutex
	// next is, per base, the earliest moment the next request may go.
	next  map[string]time.Time
	limit int
}

// airtableSharedPacer is the one pacer the process's Airtable nodes share.
var airtableSharedPacer = newAirtablePacer(airtablePacerBases)

func newAirtablePacer(limit int) *airtablePacer {
	return &airtablePacer{next: map[string]time.Time{}, limit: limit}
}

// reserve claims the next slot for a request to base and answers how long to
// wait for it. Two callers never get the same slot, so concurrent runs on one
// base keep the pace between them.
func (pacer *airtablePacer) reserve(base string, now time.Time, pace time.Duration) time.Duration {
	pacer.mu.Lock()
	defer pacer.mu.Unlock()
	slot, known := pacer.next[base]
	if !known {
		pacer.makeRoom(now)
	}
	if !known || slot.Before(now) {
		slot = now
	}
	pacer.next[base] = slot.Add(pace)
	return slot.Sub(now)
}

// hold keeps every request to base back until until: Airtable answers a
// client that went over the limit with a wait that applies to the base, so
// the other runs on it wait too instead of earning their own.
func (pacer *airtablePacer) hold(base string, now, until time.Time) {
	pacer.mu.Lock()
	defer pacer.mu.Unlock()
	slot, known := pacer.next[base]
	if !known {
		pacer.makeRoom(now)
	}
	if !known || until.After(slot) {
		pacer.next[base] = until
	}
}

// makeRoom keeps the map under its bound before a new base is added: first by
// forgetting the bases whose slot has passed, which reserve treats as new
// anyway, then, if every base is still busy, by forgetting the one due first.
// Called with the lock held.
func (pacer *airtablePacer) makeRoom(now time.Time) {
	if len(pacer.next) < pacer.limit {
		return
	}
	for base, slot := range pacer.next {
		if !slot.After(now) {
			delete(pacer.next, base)
		}
	}
	for len(pacer.next) >= pacer.limit {
		var earliest string
		var at time.Time
		for base, slot := range pacer.next {
			if earliest == "" || slot.Before(at) {
				earliest, at = base, slot
			}
		}
		delete(pacer.next, earliest)
	}
}
