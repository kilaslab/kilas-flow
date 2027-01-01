package runmemory

import (
	"sync"
	"testing"
)

// What is taken and given back at the same time, around the point from which
// memory is short, leaves the answer that fits what is taken then.
func TestShortFitsWhatIsTakenAfterTwoChangesAtOnce(t *testing.T) {
	for round := range 200_000 {
		var short shortage
		short.most.Store(100)
		before := int64(90 + 20*(round%2))
		short.take(before)
		var changes sync.WaitGroup
		for _, by := range []int64{20, -20} {
			changes.Go(func() { short.take(by) })
		}
		changes.Wait()
		if is, taken := short.is.Load(), short.taken.Load(); is != (taken > 100) {
			t.Fatalf("round %d: short is %v with %d of 100 taken", round, is, taken)
		}
	}
}
