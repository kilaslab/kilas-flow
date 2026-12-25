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

	"github.com/kilaslab/kilas-flow/internal/runmemory"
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
	if !e.ctx.all.lends() {
		e.allowed = share.expression
		return e.place(share)
	}
	allowed := share.small
	for allowed < bytes {
		allowed *= 2
	}
	allowed = min(allowed, share.expression)
	if err := e.ctx.all.grow(heldCopies * int64(allowed)); err != nil {
		return err
	}
	e.allowed = allowed
	return e.place(share)
}

// leave gives the place back.
func (all *evaluation) leave() { all.engine.leave() }

// room is the memory the run borrowed for what an expression holds, before it is
// made: many runs at once could fill the server before anybody counted their
// results.
type room struct {
	bytes int64
	loans []func(result int64) (kept int64)
	// refused is why there was no room for a list. The expression goes on
	// without it to its end, and has no value then.
	refused error
}

// heldCopies is what an expression takes for a byte it holds: the byte, and its
// copy in the result (see plainValue) or in the text around it.
const heldCopies = 2

// lends is whether somebody counts what the expression makes.
func (all *evaluation) lends() bool {
	return all != nil && all.ctx.Memory != nil && all.ctx.Memory.Borrow != nil
}

func (all *evaluation) borrowed() *room {
	if all.room == nil {
		all.room = &room{}
	}
	return all.room
}

// grow borrows what is missing for an expression that needs bytes.
func (all *evaluation) grow(bytes int64) error {
	room := all.borrowed()
	missing := bytes - room.bytes
	if missing <= 0 {
		return nil
	}
	loan, err := all.ctx.Memory.Borrow(all.engine.stepAside, missing)
	if err != nil {
		return err
	}
	room.bytes += missing
	room.loans = append(room.loans, loan)
	return nil
}

// lend borrows bytes for something that the node keeps until it ends. back is for
// what was not made after all.
func (all *evaluation) lend(bytes int64) (back func(), lent bool) {
	if bytes < largeCopy || !all.lends() {
		return func() {}, true
	}
	loan, err := all.ctx.Memory.Borrow(all.engine.stepAside, bytes)
	if err != nil {
		all.borrowed().refused = err
		return nil, false
	}
	return func() { loan(0) }, true
}

// refusal is why there was no room for a list that the value needs. The list may
// have been made last of all, while the value was written out.
func (all *evaluation) refusal() error {
	if all.room == nil {
		return nil
	}
	return all.room.refused
}

// stepAside gives the place back for as long as the expression waits for memory.
// Those with memory could wait for a place otherwise, and those with a place for
// memory.
func (e *evaluator) stepAside() (back func()) {
	if !e.placed {
		return func() {}
	}
	e.leave()
	return func() { _ = e.place(server()) } // Without one the step is over.
}

// giveBack is called once the result is counted, or gone.
func (room *room) giveBack() { room.keep(0) }

// keep gives back all but what the result takes, which the node keeps. It answers
// how much of that there was.
func (room *room) keep(result int64) (kept int64) {
	if room == nil {
		return 0
	}
	for _, loan := range room.loans {
		kept += loan(result - kept)
	}
	room.bytes, room.loans = 0, nil
	return kept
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

func (e *evaluator) leave() {
	if e.placed {
		e.placed = false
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

// copying is the copy that plainValue makes of whole. It may be of data that the
// expression only hands on, which nobody counted yet.
type copying struct {
	all   *evaluation
	whole any
	made  int64
	asked bool
}

// largeCopy is a copy that the run is asked about.
const largeCopy = 1 << 20

func (copying *copying) add(bytes int64) error {
	copying.made += bytes
	if copying.asked || copying.made < largeCopy || !copying.all.lends() {
		return nil
	}
	copying.asked = true
	return copying.all.grow(int64(copying.all.engine.live) + copySize(copying.whole, 0))
}

func listSize(list []any) int64 { return int64(len(list)+1) * entrySize }

// copySize is what the lists and objects of a value take. A copy shares the
// texts.
func copySize(value any, depth int) int64 {
	size := int64(0)
	if depth == maxValueDepth {
		return size
	}
	switch typed := value.(type) {
	case []any:
		size = listSize(typed)
		for _, entry := range typed {
			size += copySize(entry, depth+1)
		}
	case map[string]any:
		size = runmemory.MapOf(len(typed))
		for _, entry := range members(typed) {
			size += copySize(entry, depth+1)
		}
	}
	return size
}
