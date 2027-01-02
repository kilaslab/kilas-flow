package expression

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// The regular expressions match() is given. They never take more than a certain
// time for each byte of the text, but how much that is depends on the pattern.
const (
	// maxPatternBytes and maxPatternParts bound a pattern as it is written and
	// with its counts written out: `(a|b){1000}` is a thousand times as large as
	// it looks.
	maxPatternBytes = 64 << 10
	maxPatternParts = 100_000
	// maxFolded is for a hundred classes such as `[^@]` in a pattern that ignores
	// case, at two milliseconds each.
	maxFolded = 100 * foldedBelow
	// classWeight is the parts that one `\pL` counts as. It is six hundred ranges
	// of characters.
	classWeight = 50
)

// matchPattern is a compiled pattern. A function that matches every entry of a
// list against the same one keeps it.
type matchPattern struct {
	text       string
	expression *regexp.Regexp
	parts      int
}

// The characters that have another case lie before foldedBelow, and foldRate of
// them are looked through in a step.
const (
	foldedBelow = 0x1E944
	foldRate    = 5
)

// find is the first match in a text, with its groups.
func (e *evaluator) find(pattern matchPattern, text string) ([]string, error) {
	// Many patterns begin with plain text. Where it is not there is no match, and
	// before it there is nothing to look at.
	begins, _ := pattern.expression.LiteralPrefix()
	start := strings.Index(text, begins)
	if start < 0 {
		return nil, e.scan(len(text), searchRate)
	}
	// All the parts of a pattern can be in question at once, at every byte, and
	// each remembers where every group began and ended.
	length := len(text) - start
	parts := times(pattern.parts, 1+pattern.expression.NumSubexp()/8)
	if err := e.charge(start/searchRate + length/patternRate + times(length, parts)/100); err != nil {
		return nil, err
	}
	// Kept for this byte and for the next one.
	room := times(pattern.parts, 16*(1+pattern.expression.NumSubexp()))
	if err := e.hold(room); err != nil {
		return nil, err
	}
	found := pattern.expression.FindStringSubmatch(text)
	e.live -= room
	return found, nil
}

func (e *evaluator) compile(text string) (matchPattern, error) {
	if e.kept != nil && e.kept.pattern.expression != nil && e.kept.pattern.text == text {
		return e.kept.pattern, nil
	}
	if len(text) > maxPatternBytes {
		return matchPattern{}, fmt.Errorf("match() pattern is longer than %d KiB", maxPatternBytes>>10)
	}
	invalid := fmt.Errorf("match() pattern is not a valid regular expression")
	if err := e.charge(foldedCharacters(text) / foldRate); err != nil {
		return matchPattern{}, err
	}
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
	if err := e.charge(20 + parts + classWeight*namedClasses(text)); err != nil {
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

// namedClasses is how many classes such as `\pL` a pattern has.
func namedClasses(text string) int {
	return strings.Count(text, `\p`) + strings.Count(text, `\P`)
}

// CompilePattern compiles a regular expression that a workflow brings outside an
// expression. One that is short to write can take hundreds of MB and seconds, so
// it has the limits of match().
func CompilePattern(text string) (*regexp.Regexp, error) {
	pattern, err := ParsePattern(text)
	return pattern.expression, err
}

// Pattern is what CompilePattern makes of a text, for who matches long texts.
type Pattern struct{ matchPattern }

// ParsePattern is CompilePattern for a Pattern.
func ParsePattern(text string) (Pattern, error) {
	if len(text)+classWeight*namedClasses(text) > maxPatternParts {
		return Pattern{}, fmt.Errorf("the pattern is longer than %d characters, where each \\p counts as %d", maxPatternParts, classWeight)
	}
	repeats := errors.New("the pattern repeats too much: use fewer or smaller counts such as {1000}")
	if foldedCharacters(text) > maxFolded {
		return Pattern{}, repeats
	}
	tree, err := syntax.Parse(text, syntax.Perl)
	if err != nil {
		return Pattern{}, err
	}
	parts := sizeOfPattern(tree)
	if parts > maxPatternParts {
		return Pattern{}, repeats
	}
	compiled, err := regexp.Compile(text)
	return Pattern{matchPattern{text: text, expression: compiled, parts: max(parts, 1)}}, err
}

// Text is what the pattern was made of.
func (pattern Pattern) Text() string { return pattern.text }

// longMatch is the number of parts times bytes from which a match can take a second.
const longMatch = 100_000_000

// Match reports whether text has a match. One that can take long stops once ctx is over.
func (pattern Pattern) Match(ctx context.Context, text string) (bool, error) {
	if ctx == nil || len(text) < longMatch/pattern.parts {
		return pattern.expression.MatchString(text), nil
	}
	found := pattern.expression.MatchReader(&stoppedReader{ctx: ctx, text: strings.NewReader(text)})
	return found, ctx.Err()
}

// stoppedReader ends its text early once ctx is over.
type stoppedReader struct {
	ctx  context.Context
	text *strings.Reader
	read int
}

func (reader *stoppedReader) ReadRune() (rune, int, error) {
	if reader.read++; reader.read%256 == 0 && reader.ctx.Err() != nil {
		return 0, 0, io.EOF
	}
	return reader.text.ReadRune()
}

// foldedCharacters is how many characters Go looks up the other case of while it
// reads a pattern: with the flag i, one after another in every range of a class.
func foldedCharacters(text string) int {
	if !strings.Contains(text, "(?") {
		return 0
	}
	escaped := strings.Contains(text, `\x`)
	count := 0
	for at := strings.IndexByte(text, '-'); at >= 0; {
		first, _ := utf8.DecodeLastRuneInString(text[:at])
		last, _ := utf8.DecodeRuneInString(text[at+1:])
		if last == '\\' && escaped {
			last = foldedBelow
		}
		count += max(0, min(int(last), foldedBelow)-int(first))
		next := strings.IndexByte(text[at+1:], '-')
		if next < 0 {
			break
		}
		at += 1 + next
	}
	return count
}

// sizeOfPattern is how many parts a pattern has with its counts written out.
func sizeOfPattern(tree *syntax.Regexp) int {
	size := 1
	if tree.Op == syntax.OpLiteral {
		size = len(tree.Rune)
	}
	if tree.Op == syntax.OpCharClass {
		// Go copies the ranges of a class for every place it stands in, for a pattern
		// that begins with `^`: sixteen take as much as a part.
		size += len(tree.Rune) / 32
	}
	for _, sub := range tree.Sub {
		size += sizeOfPattern(sub)
	}
	if tree.Op == syntax.OpRepeat {
		size = times(max(tree.Min, tree.Max, 1), size)
	}
	return size
}

// Replacer replaces the first match of a regular expression that a workflow brings
// outside an expression. It reads the pattern and the replacement, with its $1, as
// JavaScript does, and has the limits of an expression for each text. It is not for
// several goroutines at once.
type Replacer struct {
	pattern *pattern
	with    string
	place   Context
	engine  evaluator
}

// NewReplacer reads the pattern, which is written without the slashes around it. ctx
// ends a replacement that is still running.
func NewReplacer(ctx context.Context, source, with string, ignoreCase bool) (*Replacer, error) {
	flags := ""
	if ignoreCase {
		flags = "i"
	}
	read, err := newPattern(source, flags)
	if err != nil {
		return nil, err
	}
	if _, err := compiledPatterns.get(read); err != nil {
		return nil, err
	}
	return &Replacer{pattern: read, with: with, place: Context{Done: ctx.Done()}}, nil
}

// Replace is text with its first match replaced.
func (replacer *Replacer) Replace(text string) (string, error) {
	replacer.engine = evaluator{ctx: &replacer.place, kept: replacer.engine.kept}
	defer replacer.engine.leave()
	made, err := replacer.engine.replacePattern(replacer.pattern, text, replacer.with, false)
	if err != nil {
		return "", err
	}
	return made.(string), nil
}
