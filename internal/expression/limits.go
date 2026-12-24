package expression

import (
	"errors"
	"fmt"
)

// An expression runs in a process that serves every tenant, and the step budget
// alone does not protect it: a function can call itself until Go's stack ends,
// which nothing recovers from, and `a + a` in a reduce doubles a text for every
// entry of a list. These are the bounds on both.
const (
	// maxEvaluationDepth is how many nodes of the tree may wait for each other
	// when an arrow function is called. The tree itself is no deeper than its
	// text is long, and that is bounded (see maxExpressionBytes).
	maxEvaluationDepth = 10_000
	// maxValueDepth is how deep a value may be nested where it is written out
	// or handed back. JSON that arrives is never deeper.
	maxValueDepth = 10_000
	// maxTextSize is how many bytes one text may have, and maxResultSize what
	// an expression hands back, which can be a whole input that it filtered.
	maxTextSize   = 128 << 20
	maxResultSize = 256 << 20
	// maxListLength is how long a list made of other lists may be.
	maxListLength = 5_000_000
	// valueOverhead stands for what a value takes besides its text.
	valueOverhead = 8
)

// limitError ends an evaluation from wherever a text or a list is made. It is
// thrown and caught in this package only (see catchLimit): most of those places
// have no error to return, and one that was left out would be a hole.
type limitError struct{ error }

var (
	errEvaluationDepth = errors.New("expression stopped because its functions call each other too deep")
	errValueDepth      = limitError{errors.New("expression stopped at a value that is nested too deep to write out")}
	errTextSize        = limitError{fmt.Errorf("expression stopped before it made more than %d MiB of text; split the work across items or nodes", maxTextSize>>20)}
	errResultSize      = limitError{fmt.Errorf("expression stopped because its result is larger than %d MiB; split the work across items or nodes", maxResultSize>>20)}
	errListLength      = limitError{fmt.Errorf("expression stopped before it made a list of more than %d entries; split the work across items or nodes", maxListLength)}
)

// catchLimit turns a limitError into the evaluation's error.
func catchLimit(err *error) {
	switch thrown := recover().(type) {
	case nil:
	case limitError:
		*err = thrown.error
	default:
		panic(thrown)
	}
}

// fitText stops a text of that many bytes from being made.
func fitText(size int) {
	if size > maxTextSize || size < 0 {
		panic(errTextSize)
	}
}

// fitRepeated is fitText for a text written count times beside others.
func fitRepeated(count, length, others int) {
	if count > 0 && length > maxTextSize/count {
		panic(errTextSize)
	}
	fitText(count*length + others)
}

// fitList stops a list of that many entries from being made.
func fitList(length int) {
	if length > maxListLength {
		panic(errListLength)
	}
}

// fitValue stops a value from being written out that is too large or too deep.
// A list that holds one value twice, and that value another one twice, is small
// until then.
func fitValue(value any, limit int, tooLarge limitError) {
	size := 0
	var add func(any, int)
	add = func(value any, depth int) {
		if depth > maxValueDepth {
			panic(errValueDepth)
		}
		size += valueOverhead
		switch typed := value.(type) {
		case string:
			size += len(typed)
		case []any:
			for _, entry := range typed {
				add(entry, depth+1)
			}
		case map[string]any:
			for key, entry := range members(typed) {
				size += len(key)
				add(entry, depth+1)
			}
		case inputSource:
			add(typed.plain(), depth+1)
		}
		if size > limit {
			panic(tooLarge)
		}
	}
	add(value, 0)
}
