package expression

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
)

// The regular expressions match() is given. They never take more than a certain
// time for each byte of the text, but how much that is depends on the pattern.
const (
	// maxPatternBytes and maxPatternParts bound a pattern as it is written and
	// with its counts written out: `(a|b){1000}` is a thousand times as large as
	// it looks.
	maxPatternBytes = 64 << 10
	maxPatternParts = 100_000
)

// matchPattern is a compiled pattern. A function that matches every entry of a
// list against the same one keeps it.
type matchPattern struct {
	text       string
	expression *regexp.Regexp
	parts      int
}

// find is the first match in a text, with its groups.
func (e *evaluator) find(pattern matchPattern, text string) ([]string, error) {
	// Many patterns begin with plain text. Where it is not there is no match, and
	// before it there is nothing to look at.
	begins, _ := pattern.expression.LiteralPrefix()
	start := strings.Index(text, begins)
	if start < 0 {
		return nil, e.scan(len(text), searchRate)
	}
	// All the parts of a pattern can be in question at once, at every byte.
	length := len(text) - start
	if err := e.charge(start/searchRate + length/patternRate + times(length, pattern.parts)/100); err != nil {
		return nil, err
	}
	return pattern.expression.FindStringSubmatch(text), nil
}

func (e *evaluator) compile(text string) (matchPattern, error) {
	if e.kept != nil && e.kept.pattern.expression != nil && e.kept.pattern.text == text {
		return e.kept.pattern, nil
	}
	if len(text) > maxPatternBytes {
		return matchPattern{}, fmt.Errorf("match() pattern is longer than %d KiB", maxPatternBytes>>10)
	}
	invalid := fmt.Errorf("match() pattern is not a valid regular expression")
	parts := len(text)
	if strings.Contains(text, "{") {
		tree, err := syntax.Parse(text, syntax.Perl)
		if err != nil {
			return matchPattern{}, invalid
		}
		if parts = max(parts, sizeOfPattern(tree)); parts > maxPatternParts {
			return matchPattern{}, fmt.Errorf("match() pattern repeats too much")
		}
	}
	// `\pL` is six hundred ranges of characters.
	classes := strings.Count(text, `\p`) + strings.Count(text, `\P`)
	if err := e.charge(20 + parts + 50*classes); err != nil {
		return matchPattern{}, err
	}
	compiled, err := regexp.Compile(text)
	if err != nil {
		return matchPattern{}, invalid
	}
	pattern := matchPattern{text: text, expression: compiled, parts: parts}
	if e.vars != nil {
		e.keep().pattern = pattern
	}
	return pattern, nil
}

// sizeOfPattern is how many parts a pattern has with its counts written out.
func sizeOfPattern(tree *syntax.Regexp) int {
	size := 1
	if tree.Op == syntax.OpLiteral {
		size = len(tree.Rune)
	}
	for _, sub := range tree.Sub {
		size += sizeOfPattern(sub)
	}
	if tree.Op == syntax.OpRepeat {
		size = times(max(tree.Min, tree.Max, 1), size)
	}
	return size
}
