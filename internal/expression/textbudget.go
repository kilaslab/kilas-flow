package expression

import (
	"errors"
	"fmt"
	"strings"
)

// The step budget counts nodes of the tree, and one node can write any amount
// of text: `xs.reduce((a, b) => a + a, 'x')` doubles it for every element, and
// forty of them are a terabyte. Lists do the same without any text, because
// `[a, a]` holds one list twice until something writes it out. So what is
// written is counted too, before it is written.
const (
	// maxEvaluationText is how many bytes one text may have, and how many the
	// texts together that an expression collects in its lists and objects. It
	// is far past what a workflow sends, and a few at once don't take a
	// server's memory.
	maxEvaluationText = 128 << 20
	// maxEvaluationWrites is how many bytes all steps write together. Building
	// a text piece by piece copies it for every piece, so ten thousand rows of
	// a report are twenty gigabytes, garbage right away but seconds of work.
	maxEvaluationWrites = 32 << 30
	// maxValueDepth is how deep a value may be nested where it is written out.
	// Every level takes some of Go's stack, and running out of that ends the
	// process. JSON that arrives is never deeper; `[a]` in a reduce can be.
	maxValueDepth = 10_000
	// valueOverhead stands for what a value takes besides its text, so that a
	// list of nothing counts as well.
	valueOverhead = 8
)

var (
	errEvaluationText   = fmt.Errorf("expression stopped before it made more than %d MiB of text; split the work across items or nodes", maxEvaluationText>>20)
	errEvaluationWrites = fmt.Errorf("expression stopped after writing %d GiB of text; split the work across items or nodes", maxEvaluationWrites>>30)
	errValueDepth       = errors.New("expression stopped at a value that is nested too deep to write out")
)

// textSize adds what a value takes written out to size. A list that holds one
// value many times counts it as often. indent is the spaces of a level.
func textSize(value any, depth, indent int, size *int) error {
	if depth > maxValueDepth {
		return errValueDepth
	}
	*size += valueOverhead + depth*indent
	switch typed := value.(type) {
	case string:
		*size += len(typed)
	case []any:
		for _, entry := range typed {
			if err := textSize(entry, depth+1, indent, size); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, entry := range typed {
			*size += len(key)
			if err := textSize(entry, depth+1, indent, size); err != nil {
				return err
			}
		}
	}
	if *size > maxEvaluationText {
		return errEvaluationText
	}
	return nil
}

// chargeText counts one text that is made of the values.
func (e *evaluator) chargeText(indent int, values ...any) error {
	size := 0
	for _, value := range values {
		if err := textSize(value, 0, indent, &size); err != nil {
			return err
		}
	}
	return e.chargeWrites(size)
}

func (e *evaluator) chargeWrites(size int) error {
	if size > maxEvaluationText {
		return errEvaluationText
	}
	if e.written += size; e.written > maxEvaluationWrites {
		return errEvaluationWrites
	}
	return nil
}

// chargeCollections counts the lists and objects among the values, for a place
// that wants a text or a number and turns one of those into text first.
func (e *evaluator) chargeCollections(values ...any) error {
	for _, value := range values {
		if isCollection(value) {
			if err := e.chargeText(0, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// keep counts a value that a list or an object made by the expression holds
// from here on, so it is not garbage.
func (e *evaluator) keep(value any) error {
	if text, ok := value.(string); ok {
		if e.kept += len(text); e.kept > maxEvaluationText {
			return errEvaluationText
		}
	}
	return nil
}

func isCollection(value any) bool {
	switch value.(type) {
	case []any, map[string]any:
		return true
	}
	return false
}

// chargeFunction counts what a function is about to make of its arguments.
// The members of Object and Array hand entries over and write nothing.
func (e *evaluator) chargeFunction(namespace, name string, args []any) error {
	switch {
	case namespace == "Object" || namespace == "Array":
		return e.chargeEntries(args)
	case namespace == "JSON" && name == "stringify" && len(args) > 2:
		// An indent has at most ten characters.
		return e.chargeText(10, args[0])
	}
	return e.chargeText(0, args...)
}

func (e *evaluator) chargeEntries(lists []any) error {
	for _, list := range lists {
		if err := e.charge(collectionSize(list)); err != nil {
			return err
		}
	}
	return nil
}

// chargeMethod counts what a method is about to make, past the one step for
// each entry of its receiver that every method costs.
func (e *evaluator) chargeMethod(name string, receiver any, args []any) error {
	switch typed := receiver.(type) {
	case []any:
		switch name {
		case "concat":
			for _, argument := range args {
				if err := e.keep(argument); err != nil {
					return err
				}
			}
			return e.chargeEntries(args)
		case "flat":
			return e.chargeEntries(typed)
		case "join":
			separator := ","
			if len(args) > 0 {
				separator, _ = args[0].(string)
			}
			return e.chargeRepeated(len(typed), len(separator), append([]any{receiver}, args...)...)
		case "sort":
			// Without a function it compares the entries as text.
			return e.chargeCollections(typed...)
		}
	case string:
		switch name {
		case "concat", "replace", "toUpperCase", "toLowerCase":
			return e.chargeText(0, append([]any{receiver}, args...)...)
		case "replaceAll":
			if len(args) == 2 {
				search, _ := args[0].(string)
				replacement, _ := args[1].(string)
				return e.chargeRepeated(strings.Count(typed, search), len(replacement), append([]any{receiver}, args...)...)
			}
		case "repeat", "padStart", "padEnd":
			// These have a limit of their own, maxBuiltString.
			count := 0
			if len(args) > 0 {
				count, _ = indexOf(args[0])
			}
			if name == "repeat" {
				count = min(count, maxBuiltString) * len(typed)
			}
			return e.chargeWrites(min(max(count, 0), maxBuiltString))
		}
	}
	if name == "toString" || name == "toJsonString" {
		return e.chargeText(10, receiver)
	}
	return e.chargeCollections(args...)
}

// chargeRepeated counts a text made of the values and of one more that is
// written count times.
func (e *evaluator) chargeRepeated(count, length int, values ...any) error {
	if count > 0 && length > maxEvaluationText/count {
		return errEvaluationText
	}
	size := count * length
	for _, value := range values {
		if err := textSize(value, 0, 0, &size); err != nil {
			return err
		}
	}
	return e.chargeWrites(size)
}
