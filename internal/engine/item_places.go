package engine

import (
	"iter"
	"math/bits"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// itemPlaces is a set of recorded items by where they are, small where many of them
// are on one output.
type itemPlaces struct {
	outputs []workflow.ItemRef
	places  [][]uint64
	known   map[workflow.ItemRef]int
	count   int
}

func (set *itemPlaces) add(ref workflow.ItemRef) {
	index := ref.Index
	ref.Index = 0
	at := len(set.outputs) - 1
	if at < 0 || set.outputs[at] != ref {
		found := false
		if at, found = set.known[ref]; !found {
			if set.known == nil {
				set.known = map[workflow.ItemRef]int{}
			}
			at = len(set.outputs)
			set.known[ref], set.outputs, set.places = at, append(set.outputs, ref), append(set.places, nil)
		}
	}
	word, bit := index/64, uint64(1)<<(index%64)
	for len(set.places[at]) <= word {
		set.places[at] = append(set.places[at], 0)
	}
	if set.places[at][word]&bit == 0 {
		set.places[at][word] |= bit
		set.count++
	}
}

func (set *itemPlaces) all() iter.Seq2[int, workflow.ItemRef] {
	return func(yield func(int, workflow.ItemRef) bool) {
		nth := 0
		for at, ref := range set.outputs {
			for word, held := range set.places[at] {
				for ; held != 0; held &= held - 1 {
					ref.Index = word*64 + bits.TrailingZeros64(held)
					if !yield(nth, ref) {
						return
					}
					nth++
				}
			}
		}
	}
}

func (set *itemPlaces) refs() []workflow.ItemRef {
	refs := make([]workflow.ItemRef, 0, set.count)
	for _, ref := range set.all() {
		refs = append(refs, ref)
	}
	return refs
}
