package pdf

import (
	"container/heap"
	"slices"
	"sort"
)

// codes finds what a cmap says of a code, without looking through all of its entries for
// each letter. Where several entries are for a code, the first one counts.
type codes struct {
	space, bfrange [4]spans // for codes of 1 to 4 bytes
	bfchar         map[string]string
}

func (m *cmap) codes() *codes {
	found := &codes{bfchar: make(map[string]string, len(m.bfchar))}
	for _, char := range m.bfchar {
		if _, known := found.bfchar[char.orig]; !known {
			found.bfchar[char.orig] = char.repl
		}
	}
	entries := len(m.bfchar)
	var spaces, ranges [4][]span
	for n := range m.space {
		for i, space := range m.space[n] {
			spaces[n] = append(spaces[n], newSpan(space.low, space.high, i))
		}
		entries += len(m.space[n])
	}
	for i, each := range m.bfrange {
		if n := len(each.lo); n >= 1 && n <= 4 {
			ranges[n-1] = append(ranges[n-1], newSpan(each.lo, each.hi, i))
		}
	}
	m.meter.does(64 * (entries + len(m.bfrange)))
	for n := range ranges {
		found.space[n], found.bfrange[n] = newSpans(spaces[n]), newSpans(ranges[n])
	}
	return found
}

// number is a code of up to 4 bytes. Codes of one length have the order of their numbers.
func number(code string) int64 {
	number := int64(0)
	for i := 0; i < len(code); i++ {
		number = number<<8 | int64(code[i])
	}
	return number
}

// A span is the codes from one to another, both included, that entry is for.
type span struct {
	from, to int64
	entry    int
}

// newSpan is the codes with the length of low that are not before low and not after
// high, which may have another length.
func newSpan(low, high string, entry int) span {
	if len(high) >= len(low) {
		return span{number(low), number(high[:len(low)]), entry}
	}
	// A code that begins with high is after it.
	return span{number(low), number(high)<<(8*(len(low)-len(high))) - 1, entry}
}

// spans are the places from which on another entry is the first for a code, or none (-1).
type spans []span

func newSpans(all []span) spans {
	all = slices.DeleteFunc(all, func(each span) bool { return each.to < each.from })
	places := make([]int64, 0, 2*len(all))
	for _, each := range all {
		places = append(places, each.from, each.to+1)
	}
	slices.Sort(places)
	places = slices.Compact(places)
	slices.SortStableFunc(all, func(a, b span) int { return int(max(-1, min(1, a.from-b.from))) })
	found := make(spans, 0, len(places))
	var open byEntry
	for _, place := range places {
		for len(all) > 0 && all[0].from == place {
			heap.Push(&open, all[0])
			all = all[1:]
		}
		for len(open) > 0 && open[0].to < place {
			heap.Pop(&open)
		}
		entry := -1
		if len(open) > 0 {
			entry = open[0].entry
		}
		if len(found) == 0 || found[len(found)-1].entry != entry {
			found = append(found, span{from: place, entry: entry})
		}
	}
	return found
}

// first is the first entry for a code, or -1.
func (found spans) first(code int64) int {
	next := sort.Search(len(found), func(i int) bool { return found[i].from > code })
	if next == 0 {
		return -1
	}
	return found[next-1].entry
}

// byEntry are spans with the first entry at the top.
type byEntry []span

func (open byEntry) Len() int           { return len(open) }
func (open byEntry) Less(i, j int) bool { return open[i].entry < open[j].entry }
func (open byEntry) Swap(i, j int)      { open[i], open[j] = open[j], open[i] }
func (open *byEntry) Push(each any)     { *open = append(*open, each.(span)) }
func (open *byEntry) Pop() any {
	last := (*open)[len(*open)-1]
	*open = (*open)[:len(*open)-1]
	return last
}
