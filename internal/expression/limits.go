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
	// maxPatternBytes is how long the pattern of match() or of a date format may
	// be; both turn into something many times their length.
	maxPatternBytes = maxExpressionBytes
	// valueOverhead and objectOverhead stand for what a value takes besides its
	// text.
	valueOverhead  = 8
	objectOverhead = 100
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
	errPatternSize     = fmt.Errorf("expression stopped at a pattern of more than %d KiB", maxPatternBytes>>10)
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
			size += objectOverhead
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

// fitJSON stops a value from being written as JSON that is too large: with the
// indent that each line repeats for every level it is nested in, and with the
// characters that take six bytes there.
func fitJSON(value any, indent int) {
	size := 0
	var add func(any, int)
	add = func(value any, depth int) {
		if depth > maxValueDepth {
			panic(errValueDepth)
		}
		size += valueOverhead + depth*indent
		switch typed := value.(type) {
		case string:
			size += escapedLength(typed)
		case []any:
			size += depth * indent
			for _, entry := range typed {
				add(entry, depth+1)
			}
		case map[string]any:
			size += objectOverhead + depth*indent
			for key, entry := range members(typed) {
				size += escapedLength(key)
				add(entry, depth+1)
			}
		case inputSource:
			add(typed.plain(), depth+1)
		}
		fitText(size)
	}
	add(value, 0)
}

// escapedLength is how many bytes a text takes in JSON, or a little more.
func escapedLength(text string) int {
	size := len(text)
	for index := 0; index < len(text); index++ {
		switch char := text[index]; {
		case char < ' ', char == '<', char == '>', char == '&':
			size += 5
		case char == '"', char == '\\':
			size++
		}
	}
	return size
}
