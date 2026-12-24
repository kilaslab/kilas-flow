package expression

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// serverShare is what the expressions of a server may use of its memory. The
// limits in limits.go are for one expression, and a server runs many: beside
// each other, and one after the other for the items of a node, whose results it
// keeps.
type serverShare struct {
	// heap is how large the server's heap may become, or 0 where nobody knows.
	heap int64
	// expression is what one may hold: what the operator set, or
	// maxEvaluationMemory, or less in a small server.
	expression int
	// small is what one may hold without waiting for a place.
	small int
	// places is as many as may hold more than that at a time.
	places chan struct{}
	// collecting guards collected, the last time full had the garbage collected.
	collecting sync.Mutex
	collected  time.Time
	// errMemory and errValue name the two sizes.
	errMemory, errValue error
}

// server is measured once, at the first expression: main sets Go's memory limit
// to the container's, and calls SetMemory, before that.
var server = sync.OnceValue(func() *serverShare { return shareOf(heapLimit(), int(configured.Load())) })

// configured is execution.expression_memory_mb in bytes, or 0.
var configured atomic.Int64

// SetMemory sets how many mebibytes one expression may hold. Zero leaves it to
// the size of the server. It counts for the whole process, and only before the
// first expression. It answers whether that is more than the server can bear: a
// few such expressions at once would fill it.
func SetMemory(mebibytes int) (tooMuch bool) {
	configured.Store(int64(mebibytes) << 20)
	heap := heapLimit()
	return heap > 0 && int64(mebibytes)<<20 > heap/8
}

func shareOf(heap int64, configured int) *serverShare {
	share := &serverShare{heap: heap, expression: maxEvaluationMemory}
	if heap > 0 {
		share.expression = int(min(max(heap/11, 8<<20), maxEvaluationMemory)) >> 20 << 20
	}
	if configured > 0 {
		share.expression = configured
	}
	places := int64(4)
	if heap > 0 {
		// Making a text takes up to four times what is counted, with the copies
		// on the way to it and what the garbage collector has not taken yet.
		places = max(1, heap/int64(8*share.expression))
	}
	share.small = share.expression / 16
	share.errMemory = fmt.Errorf("expression stopped before the texts, lists and objects it makes took more than %d MiB (execution.expression_memory_mb); split the work across items or nodes", share.expression>>20)
	share.errValue = fmt.Errorf("expression stopped because its result is larger than %d MiB (twice execution.expression_memory_mb); split the work across items or nodes", share.value()>>20)
	share.places = make(chan struct{}, places)
	return share
}

// value is how large a value may be that an expression hands back.
func (share *serverShare) value() int {
	return share.expression * (maxValueSize / maxEvaluationMemory)
}

// heapLimit is Go's own memory limit, which follows the container (see
// limitMemory in cmd/kilasflow), or most of the memory of the container or the
// machine where there is none.
func heapLimit() int64 {
	if limit := debug.SetMemoryLimit(-1); limit < math.MaxInt64 {
		return limit
	}
	if text, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if limit, err := strconv.ParseInt(string(bytes.TrimSpace(text)), 10, 64); err == nil && limit > 0 {
			return limit / 10 * 7
		}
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

// fuller is whether the heap holds more than that. What the last collection left
// may be gone since, so it is collected once more before anything is refused, but
// no more than once a second.
func (share *serverShare) fuller(than int64) bool {
	if heapInUse() <= than {
		return false
	}
	share.collecting.Lock()
	defer share.collecting.Unlock()
	if time.Since(share.collected) > time.Second {
		runtime.GC()
		share.collected = time.Now()
	}
	return heapInUse() > than
}

// ErrStopped is an expression that was still being worked out when the time of
// its node was up or the run was cancelled.
var ErrStopped = errors.New("expression stopped because the node ran out of time or the run was cancelled")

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
		return ErrStopped
	}
}

// leave gives the place back.
func (all *evaluation) leave() {
	if all.engine.placed {
		all.engine.placed = false
		<-server().places
	}
}

// Results is what the expressions of one run made and handed back, over all of
// its nodes and items. The zero value is ready, and it may be used from several
// goroutines.
type Results struct {
	made atomic.Int64
	// full is whether it was too much for the server the last time.
	full atomic.Bool
}

// kept counts what an expression made and handed back. A run keeps the output of
// its nodes, and a thousand items of a few megabytes are more than a server has.
// Each is small enough, so what counts is how full the server is. A result that
// is used and dropped, as the body of a request is, does not fill it.
//
// A run that made an eighth of what fits is stopped when the server is nearly
// full. With less, others filled it, and it goes on until nothing is left to
// share.
func (all *evaluation) kept(bytes int) error {
	results, share := all.ctx.Results, server()
	if results == nil || bytes < keptWhole || share.heap == 0 {
		return nil
	}
	made, step := results.made.Add(int64(bytes)), int64(share.expression/4)
	if made < share.heap/64 || made/step == (made-int64(bytes))/step && !results.full.Load() {
		return nil
	}
	most := share.heap / 100 * 80
	if made < share.heap/8 {
		most = share.heap / 100 * 95
	}
	full := share.fuller(most)
	results.full.Store(full)
	if full {
		return fmt.Errorf("expression stopped because the server is nearly out of memory, and the expressions of this run made %d MiB so far; split the work into smaller runs", made>>20)
	}
	return nil
}
