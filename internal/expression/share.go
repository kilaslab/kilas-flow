package expression

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"sync"
)

// serverShare is what the expressions of a server may use of its memory. The
// limits in limits.go are for one expression, and a server runs many: beside
// each other, and one after the other for the items of a node, whose results it
// keeps.
type serverShare struct {
	// heap is how large the server's heap may become, or 0 where nobody knows.
	heap int64
	// expression is what one may hold: maxEvaluationMemory, or less in a small
	// server.
	expression int
	// small is what one may hold without waiting for a place.
	small int
	// places is as many as may hold more than that at a time.
	places chan struct{}
	// errMemory and errValue name the two sizes.
	errMemory, errValue error
}

// server is measured once, at the first expression: main sets Go's memory limit
// to the container's before that.
var server = sync.OnceValue(func() *serverShare { return shareOf(heapLimit()) })

func shareOf(heap int64) *serverShare {
	share := &serverShare{heap: heap, expression: maxEvaluationMemory}
	places := int64(4)
	if heap > 0 {
		// Making a text takes up to four times what is counted, with the copies
		// on the way to it and what the garbage collector has not taken yet.
		share.expression = int(min(max(heap/11, 8<<20), maxEvaluationMemory)) >> 20 << 20
		places = max(1, heap/int64(8*share.expression))
	}
	share.small = share.expression / 16
	share.errMemory = fmt.Errorf("expression stopped before the texts, lists and objects it makes took more than %d MiB; split the work across items or nodes", share.expression>>20)
	share.errValue = fmt.Errorf("expression stopped because its result is larger than %d MiB; split the work across items or nodes", share.value()>>20)
	share.places = make(chan struct{}, places)
	return share
}

// value is how large a value may be that an expression hands back.
func (share *serverShare) value() int {
	return share.expression * (maxValueSize / maxEvaluationMemory)
}

// heapLimit is Go's own memory limit, which follows the container (see
// limitMemory in cmd/kilasflow), or most of the machine's memory where there is
// none.
func heapLimit() int64 {
	if limit := debug.SetMemoryLimit(-1); limit < math.MaxInt64 {
		return limit
	}
	text, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	fields := bytes.Fields(text)
	if len(fields) < 2 || string(fields[0]) != "MemTotal:" {
		return 0
	}
	kibibytes, err := strconv.ParseInt(string(fields[1]), 10, 64)
	if err != nil {
		return 0
	}
	return kibibytes << 10 / 10 * 7
}

// heapInUse is what the last garbage collection left. Tests put their own here.
var heapInUse = func() int64 {
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return int64(min(sample[0].Value.Uint64(), math.MaxInt64))
}

var errStopped = errors.New("expression stopped because the node ran out of time or the run was cancelled")

// more is asked for once an expression holds more than it was allowed so far.
func (e *evaluator) more(bytes int) error {
	share := server()
	switch {
	case bytes > share.expression:
		return share.errMemory
	case bytes <= share.small:
		e.allowed = share.small
		return nil
	}
	e.allowed = share.expression
	return e.place(share)
}

// place waits until few enough other expressions hold much. Whoever has a place
// waits for nothing, so it always comes free.
func (e *evaluator) place(share *serverShare) error {
	if e.placed {
		return nil
	}
	select {
	case share.places <- struct{}{}:
		e.placed = true
		return nil
	case <-e.ctx.Done:
		return errStopped
	}
}

// leave gives the place back.
func (all *evaluation) leave() {
	if all.engine.placed {
		all.engine.placed = false
		<-server().places
	}
}

// kept counts what an expression made and handed back. The results of all of a
// node's items are often kept until it is done, and a thousand of a few
// megabytes are more than a server has. Each is small enough, so what counts is
// how full the server is. A result that is used and dropped, as the body of a
// request is, does not fill it.
func (all *evaluation) kept(bytes int) error {
	lists, share := all.ctx.Lists, server()
	if lists == nil || bytes < keptWhole || share.heap == 0 {
		return nil
	}
	total, step := lists.kept.Add(int64(bytes)), int64(share.expression/4)
	if total/step == (total-int64(bytes))/step && !lists.full.Load() {
		return nil
	}
	full := heapInUse() > share.heap/10*8
	lists.full.Store(full)
	if full {
		return fmt.Errorf("expression stopped because the server is nearly out of memory, and the expressions of this node made %d MiB so far; split the items into batches", total>>20)
	}
	return nil
}
