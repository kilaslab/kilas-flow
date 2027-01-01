package expression

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// What one `{{ }}` may use. An expression runs inside a worker that serves every
// tenant, and nothing outside can stop it, so it counts for itself: the steps it
// runs, the memory of what it makes, how deep its functions call each other and
// how deep and large the values are that it writes out.
//
// Everything is counted before it is made. What the expression reads, the item
// above all, was there before it and costs nothing.
const (
	// maxEvaluationSteps is how many steps one `{{ }}` body may take.
	//
	// The language has no loops, but a closure handed to map, filter, reduce or
	// sort runs once per element, and nesting them multiplies: over a list a few
	// thousand long, `xs.map(a => xs.map(b => xs.map(…)))` is billions of steps.
	// Nothing above the evaluator can stop it — an execution's timeout ends the
	// run, not the goroutine computing a parameter — so one item's parameter
	// could hold a CPU for good. Ten million steps is around a second of work,
	// far past any expression a workflow needs (a map over 100,000 items with a
	// handful of operations each is about a million), and an expression past it
	// fails with an error naming the limit instead.
	//
	// A step is one node of the tree, or a stretch of text that takes about as
	// long to work through (see the rates below).
	maxEvaluationSteps = 10_000_000
	// maxEvaluationMemory is how many bytes of its own an expression may hold at
	// a time: the texts, lists and objects it made and still needs. The real
	// memory is a few times that, for the copies on the way to a text and for
	// what the garbage collector has not taken yet. A small server allows less
	// (see share.go).
	maxEvaluationMemory = 128 << 20
	// maxValueSize is how large the value may be that an expression hands back.
	// It is more than an expression may hold, because most of it can be the
	// item's own data: `$input.all().filter(…)` over a large input.
	maxValueSize = 256 << 20
	// maxCallDepth is how many nodes of the tree may be waiting for each other
	// when an arrow function is called. A function can call itself, and running
	// out of Go's stack, a gigabyte, ends the process. This many take some
	// 16 MiB. The tree itself adds no more than its text is long.
	maxCallDepth = 10_000
	// maxValueDepth is how deep a value may be nested where it is written out,
	// which takes stack as well. JSON that arrives is never deeper; `[a]` in a
	// reduce can be.
	maxValueDepth = 10_000
)

var (
	errEvaluationBudget = fmt.Errorf("expression stopped after %d evaluation steps; split the work across items or nodes", maxEvaluationSteps)
	errCallDepth        = errors.New("expression stopped because its arrow functions call each other too deep")
	errValueDepth       = errors.New("expression stopped at a value that is nested too deep to write out")
)

// The rates: how many bytes of text are worked through in a step.
const (
	copyRate    = 2000 // copying, comparing, looking for one character
	searchRate  = 750  // looking for a longer text
	convertRate = 100  // a character at a time: numbers, case, white space
	jsonRate    = 40   // writing JSON
	patternRate = 8    // looking for a regular expression
	// entryRate is how many entries of a list are put into another one in a
	// step.
	entryRate = 8
	// dateSteps is reading a date from a text.
	dateSteps = 5
)

// What is counted for each part of a value. A list's entry and an object's field
// are the place they take; what they hold is counted when it is made.
const (
	entrySize      = 16
	fieldSize      = 48
	collectionSize = 48
	textHeader     = 16
	// functionSize is an arrow function, and the arguments of the call it was
	// made in, which it keeps.
	functionSize = 256
)

// charge counts steps against maxEvaluationSteps.
func (e *evaluator) charge(steps int) error {
	e.steps += steps
	if e.steps > e.lookAt {
		return e.look()
	}
	return nil
}

// look is called at the first step and every tenth of a second or so after it:
// is there anything left of the budget, and is anybody still waiting?
func (e *evaluator) look() error {
	if e.steps > maxEvaluationSteps {
		return errEvaluationBudget
	}
	select {
	case <-e.ctx.Done:
		return ErrStopped
	default:
	}
	e.lookAt = min(e.steps+maxEvaluationSteps/20, maxEvaluationSteps)
	return nil
}

// scan counts the steps it takes to work through bytes of text.
func (e *evaluator) scan(bytes, rate int) error {
	return e.charge(bytes / rate)
}

// hold counts memory the expression is about to take.
func (e *evaluator) hold(bytes int) error {
	e.live += bytes
	if e.live > e.allowed {
		return e.more(e.live)
	}
	return nil
}

// holdText counts a text the expression is about to make.
func (e *evaluator) holdText(length int) error {
	if length > keptWhole {
		e.madeText = true
	}
	return e.hold(textHeader + length)
}

// holdList counts a list the expression is about to make.
func (e *evaluator) holdList(length int) error {
	return e.hold(collectionSize + times(length, entrySize))
}

// holdFields counts an object the expression is about to make.
func (e *evaluator) holdFields(length int) error {
	return e.hold(collectionSize + times(length, fieldSize))
}

// holdView counts an object the evaluator just made to show an item, a node or
// the variables, which has a field for each of theirs. A list of one is a view
// too: longer ones are made once for all (see Lists).
func (e *evaluator) holdView(value any) error {
	if list, ok := value.([]any); ok && len(list) == 1 {
		value = list[0]
	}
	view, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	names := 0
	for name := range view {
		names += len(name)
	}
	if err := e.charge(len(view)/2 + names/copyRate); err != nil {
		return err
	}
	return e.holdFields(len(view))
}

// times multiplies two sizes, and stays past every limit where that is more than
// an int holds.
func times(count, size int) int {
	const most = math.MaxInt / 4
	if count > 0 && size > most/count {
		return most
	}
	return count * size
}

// keptWhole is how long a text may be for a part of it to keep it whole.
const keptWhole = 256

// part is a piece of a text that a method hands out. Go lets the piece share the
// memory of the whole, so a word of a long text would keep all of it, counted as
// a word: such a piece is copied. As long as the expression made no long text
// there is nothing to win, because the item keeps its own anyway. Nearly all of a
// text may keep it: the bytes that nobody counts are few then, also after many
// cuts.
func (e *evaluator) part(piece, whole string) (string, error) {
	if !e.madeText || len(whole) <= keptWhole || len(piece) >= len(whole)-len(whole)/16 {
		return piece, e.hold(textHeader)
	}
	if err := e.holdText(len(piece)); err != nil {
		return "", err
	}
	return strings.Clone(piece), nil
}

// settle gives back what was made on the way to a value and is not part of it:
// from before, no more is held than the value itself takes. Nothing in the
// language changes a value or stores one elsewhere, so the value is all that is
// left of its evaluation.
func (e *evaluator) settle(before int, value any) error {
	made := e.live - before
	if made <= 0 {
		return nil
	}
	walk := heldWalk{limit: made}
	walk.add(value, 0)
	e.live = before + min(walk.size, made)
	return e.charge(walk.visited / entryRate)
}

// heldWalk adds up what a value takes, as far as limit. It never costs more than
// making that much did.
type heldWalk struct{ size, limit, visited int }

func (walk *heldWalk) add(value any, depth int) {
	walk.visited++
	switch typed := value.(type) {
	case nil, undefinedValue, bool, float64, int, int64, namespaceValue:
		return
	case string:
		walk.size += textHeader + len(typed)
		return
	case dateValue, inputSource, envSource, *jsDate, *duration, *interval:
		walk.size += collectionSize
		return
	case *pattern:
		walk.size += collectionSize + 8*len(typed.source)
		return
	case []any:
		// Nested this deep it is no ordinary value, and walking it takes stack.
		if depth < 1000 {
			walk.size += collectionSize + len(typed)*entrySize
			if made := matchOf(typed); made != nil {
				walk.size += collectionSize + textHeader + len(made.text)
			}
			for index := 0; index < len(typed) && walk.size < walk.limit; index++ {
				walk.add(typed[index], depth+1)
			}
			return
		}
	case map[string]any:
		if depth < 1000 {
			walk.size += collectionSize + len(typed)*fieldSize
			for key, entry := range typed {
				if walk.size >= walk.limit {
					return
				}
				walk.size += len(key)
				walk.add(entry, depth+1)
			}
			return
		}
	}
	// A function keeps whatever was in scope where it was written, so anything
	// may be left. The same goes for a type that is not known here.
	walk.size = walk.limit
}

// settleAbove is how much a step may leave behind before a list or an object it
// answers with is walked to see what is garbage. A text or a number needs no
// walk.
const settleAbove = 64 << 10

// settleStep is settle for one node of the tree, where that is cheap or worth
// it. A list or an object that is written in the expression, or only handed on,
// was looked at where its parts were made.
func (e *evaluator) settleStep(before int, expression node, value any) error {
	switch value.(type) {
	case []any, map[string]any, closure:
		if e.live-before < settleAbove {
			return nil
		}
		switch expression.(type) {
		case callNode, memberNode, indexNode:
		default:
			return nil
		}
	}
	return e.settle(before, value)
}

// entries is the number of elements a list or an object holds, and zero for
// anything else.
func entries(value any) int {
	switch typed := value.(type) {
	case []any:
		return len(typed)
	case map[string]any:
		return len(typed)
	}
	return 0
}
