package expression

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// This file reads a JavaScript regular expression and writes it as one of Go's.
//
// The two languages look alike and differ in what they match, so nothing is
// handed over as it is written: the pattern is read into a tree by JavaScript's
// rules, and the tree is written out in the few forms that mean the same in Go.
// What Go cannot do in a time that follows the length of the text (looking ahead
// or back, matching a group again) is refused, and so is what it would answer
// differently. Without the flag u JavaScript looks at a character past U+FFFF as
// two halves: they are matched as two characters of a private range (see
// halfBase and patternReader).

const (
	// halfBase is where the halves U+D800 to U+DFFF stand in a written pattern.
	halfBase            = 0xF0000
	firstHalf, lastHalf = 0xD800, 0xDFFF
	// maxPatternRepeat is how often Go repeats a part of a pattern.
	maxPatternRepeat = 1000
	maxPatternGroups = 1000
)

// pattern is a regular expression, ready to be compiled.
type pattern struct {
	source, flags                                  string
	global, ignoreCase, multiline, dotAll, unicode bool
	// written is the pattern in Go's syntax, and parts how many it has with its
	// counts written out.
	written string
	parts   int
	// names are the names of the groups by their number, "" for one without, and
	// named whether there is any.
	names []string
	named bool
	// begins is a text every match begins with. single is the characters of a
	// pattern that is one of them, or as many as there are (see runs).
	begins string
	single *charSet
	runs   bool
	// looksBack is whether what is before a position counts for a match there,
	// lines whether `^` or `$` mean a line, words whether it asks for word
	// characters where i and u add two more, and inside whether it asks for a place
	// inside of a word with the flag u.
	looksBack, lines, words, inside bool
	// lost is whether a group may keep what it matched in an earlier turn of a
	// repeat, which JavaScript forgets.
	lost bool
	// readsMatch is parser.readsMatch.
	readsMatch bool
}

// charSet is a set of characters: ranges of them, first and last in turn, and
// classes of Unicode by Go's names.
type charSet struct {
	ranges  []rune
	classes []string
	negated bool
}

// The parts of a pattern.
type (
	regexSet    struct{ set *charSet }
	regexSeq    struct{ parts []any }
	regexAlt    struct{ options []any }
	regexGroup  struct{ of any } // One that captures.
	regexAssert struct{ kind string }
	regexRepeat struct {
		of       any
		min, max int // max is -1 for no end.
		lazy     bool
	}
)

type regexReader struct {
	pattern *pattern
	// chars are the characters of the pattern, or their halves.
	chars []rune
	at    int
	depth int
	// added counts the ranges the flag i added.
	added int
	err   error
}

func newPattern(source, flags string) (*pattern, error) {
	made := &pattern{source: source, flags: flags, names: []string{""}}
	shown := "/" + brief(source) + "/" + brief(flags)
	refuse := func(err error) (*pattern, error) {
		return nil, fmt.Errorf("the regular expression %s %w", shown, err)
	}
	if len(source) > maxPatternBytes {
		return refuse(fmt.Errorf("is longer than %d KiB", maxPatternBytes>>10))
	}
	for index, flag := range flags {
		if strings.ContainsRune(flags[:index], flag) {
			return refuse(fmt.Errorf("has the flag %c twice", flag))
		}
		switch flag {
		case 'g':
			made.global = true
		case 'i':
			made.ignoreCase = true
		case 'm':
			made.multiline = true
		case 's':
			made.dotAll = true
		case 'u':
			made.unicode = true
		case 'y', 'd', 'v':
			return refuse(fmt.Errorf("has the flag %c, which expressions do not have", flag))
		default:
			return refuse(fmt.Errorf("has an unknown flag %q", string(flag)))
		}
	}
	reader := &regexReader{pattern: made}
	for _, char := range source {
		if char > 0xFFFF && !made.unicode {
			high, low := halves(char)
			reader.chars = append(reader.chars, high, low)
			continue
		}
		reader.chars = append(reader.chars, char)
	}
	tree := reader.alternation()
	if reader.err == nil && reader.at < len(reader.chars) {
		reader.fail("closes a group that it does not open")
	}
	if reader.err == nil && !repeatsFit(tree, maxPatternRepeat) {
		reader.fail("repeats a part more than 1000 times")
	}
	if reader.err != nil {
		return refuse(reader.err)
	}
	if made.parts = partsOf(tree); made.parts > maxPatternParts {
		return refuse(fmt.Errorf("repeats too much"))
	}
	var written strings.Builder
	writePattern(&written, made, tree)
	made.written = written.String()
	made.begins = beginsWith(tree)
	made.single, made.runs = singleSet(tree)
	return made, nil
}

// halves are the two halves of a character past U+FFFF.
func halves(char rune) (high, low rune) {
	char -= 0x10000
	return firstHalf + char>>10, 0xDC00 + char&0x3FF
}

func (r *regexReader) fail(format string, args ...any) any {
	if r.err == nil {
		r.err = fmt.Errorf(format, args...)
	}
	r.at = len(r.chars)
	return regexSeq{}
}

func (r *regexReader) more() bool { return r.at < len(r.chars) }

func (r *regexReader) next() rune {
	if r.at >= len(r.chars) {
		return -1
	}
	return r.chars[r.at]
}

func (r *regexReader) accept(text string) bool {
	at := r.at
	for _, char := range text {
		if at >= len(r.chars) || r.chars[at] != char {
			return false
		}
		at++
	}
	r.at = at
	return true
}

func (r *regexReader) alternation() any {
	if r.depth++; r.depth > maxNesting/4 {
		return r.fail("nests groups too deep")
	}
	defer func() { r.depth-- }()
	options := []any{r.sequence()}
	for r.accept("|") {
		options = append(options, r.sequence())
	}
	if len(options) == 1 {
		return options[0]
	}
	return regexAlt{options}
}

func (r *regexReader) sequence() any {
	parts := []any{}
	for r.more() && r.next() != '|' && r.next() != ')' {
		part := r.term()
		if _, asserts := part.(regexAssert); !asserts {
			part = r.repeat(part)
		} else if _, _, counted := r.count(); counted || r.more() && strings.ContainsRune("*+?", r.next()) {
			return r.fail("repeats nothing at %q", r.rest())
		}
		if r.err != nil {
			return regexSeq{}
		}
		parts = append(parts, part)
	}
	return regexSeq{parts}
}

func (r *regexReader) rest() string {
	return brief(strings.ToValidUTF8(string(r.chars[min(r.at, len(r.chars)):]), "?"))
}

func (r *regexReader) term() any {
	char := r.next()
	r.at++
	switch char {
	case '^':
		if r.pattern.looksBack = true; r.pattern.multiline {
			r.pattern.lines = true
			return regexAssert{"(?m:^)"}
		}
		return regexAssert{`\A`}
	case '$':
		if r.pattern.multiline {
			r.pattern.lines = true
			return regexAssert{"(?m:$)"}
		}
		return regexAssert{`\z`}
	case '.':
		if r.pattern.dotAll {
			return regexSet{&charSet{negated: true}}
		}
		return regexSet{&charSet{ranges: []rune{'\n', '\n', '\r', '\r', 0x2028, 0x2029}, negated: true}}
	case '(':
		return r.group()
	case '[':
		return r.class()
	case '\\':
		return r.escape()
	case '*', '+', '?':
		r.at--
		return r.fail("repeats nothing at %q", r.rest())
	case '{', '}', ']':
		r.at--
		if _, _, counted := r.count(); counted || r.pattern.unicode {
			return r.fail("repeats nothing at %q", r.rest())
		}
		r.at++
	}
	return r.literal(char)
}

func (r *regexReader) literal(char rune) any {
	return regexSet{r.folded(&charSet{ranges: []rune{char, char}})}
}

func (r *regexReader) group() any {
	named := ""
	captures := true
	switch {
	case r.accept("?:"):
		captures = false
	case r.accept("?="), r.accept("?!"):
		return r.fail("looks ahead with (?=…) or (?!…), which expressions do not have")
	case r.accept("?<="), r.accept("?<!"):
		return r.fail("looks back with (?<=…) or (?<!…), which expressions do not have")
	case r.accept("?<"):
		start := r.at
		for r.more() && r.next() != '>' {
			if char := r.next(); !isIdentPart(char) || r.at == start && unicode.IsDigit(char) {
				return r.fail("has an unreadable name for a group")
			}
			r.at++
		}
		named = string(r.chars[start:min(r.at, len(r.chars))])
		if named == "" || !r.accept(">") {
			return r.fail("has an unreadable name for a group")
		}
		if slices.Contains(r.pattern.names, named) {
			return r.fail("has two groups named %s", brief(named))
		}
	case r.next() == '?':
		return r.fail("has a group that begins with %q", r.rest())
	}
	if captures {
		if len(r.pattern.names) > maxPatternGroups {
			return r.fail("has more than %d groups", maxPatternGroups)
		}
		r.pattern.names = append(r.pattern.names, named)
		r.pattern.named = r.pattern.named || named != ""
	}
	inner := r.alternation()
	if r.err == nil && !r.accept(")") {
		return r.fail("does not close a group")
	}
	if captures {
		return regexGroup{inner}
	}
	return inner
}

// count reads `{2}`, `{2,}` or `{2,5}`, and nothing of anything else.
func (r *regexReader) count() (least, most int, counted bool) {
	start := r.at
	number := func() (int, bool) {
		from := r.at
		for r.more() && r.next() >= '0' && r.next() <= '9' {
			r.at++
		}
		// Too long a number is a large one.
		value, err := strconv.Atoi(string(r.chars[from:min(r.at, from+9)]))
		return value, err == nil
	}
	if r.accept("{") {
		if least, counted = number(); counted {
			if most = least; r.accept(",") {
				var bounded bool
				if most, bounded = number(); !bounded {
					most = -1
				}
			}
			if r.accept("}") {
				return least, most, true
			}
		}
	}
	r.at = start
	return 0, 0, false
}

func (r *regexReader) repeat(of any) any {
	made := regexRepeat{of: of, max: -1}
	least, most, counted := r.count()
	switch {
	case counted:
		if made.min, made.max = least, most; most >= 0 && most < least {
			return r.fail("counts from %d down to %d", least, most)
		}
	case r.accept("*"):
	case r.accept("+"):
		made.min = 1
	case r.accept("?"):
		made.max = 1
	default:
		return of
	}
	made.lazy = r.accept("?")
	if _, _, again := r.count(); again || r.more() && strings.ContainsRune("*+?", r.next()) {
		return r.fail("repeats nothing at %q", r.rest())
	}
	// JavaScript ends a repeat before a turn that matches nothing, and Go after it.
	if made.max != made.min && matchesNothing(of) {
		return r.fail("repeats a part that can match nothing, such as (a*)*, which expressions do not have")
	}
	if made.max != 1 && made.max != 0 && maybeCaptures(of, false) {
		r.pattern.lost = true
	}
	return made
}

// escape reads what stands after a backslash outside a class.
func (r *regexReader) escape() any {
	switch char := r.next(); char {
	case 'b', 'B':
		r.at++
		r.pattern.looksBack = true
		r.pattern.words = r.pattern.words || r.pattern.ignoreCase && r.pattern.unicode
		r.pattern.inside = r.pattern.inside || char == 'B' && r.pattern.unicode
		return regexAssert{`\` + string(char)}
	case 'k':
		return r.fail(`matches a group again with \k, which expressions do not have`)
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return r.fail(`matches a group again with \%c, which expressions do not have`, char)
	}
	set, char := r.escaped(false)
	if set == nil {
		return r.literal(char)
	}
	return regexSet{r.folded(set)}
}

const (
	digitRanges = "09"
	wordRanges  = "09AZ__az"
	spaceRanges = "\t\r  \u00a0\u00a0\u1680\u1680\u2000\u200a\u2028\u2029\u202f\u202f\u205f\u205f\u3000\u3000\ufeff\ufeff"
)

// escaped reads an escape after its backslash: a set of characters, or one.
func (r *regexReader) escaped(inClass bool) (*charSet, rune) {
	char := r.next()
	r.at++
	switch char {
	case -1:
		r.fail(`ends with a \`)
	case 'd', 'D':
		return &charSet{ranges: []rune(digitRanges), negated: char == 'D'}, 0
	case 's', 'S':
		return &charSet{ranges: []rune(spaceRanges), negated: char == 'S'}, 0
	case 'w', 'W':
		words := []rune(wordRanges)
		if r.pattern.ignoreCase && r.pattern.unicode {
			// s and k have a third form, which is a letter of a word too then.
			words = append(words, 0x17F, 0x17F, 0x212A, 0x212A)
		}
		return &charSet{ranges: words, negated: char == 'W'}, 0
	case 'p', 'P':
		if !r.pattern.unicode {
			r.fail(`has a \%c{…}, which needs the flag u`, char)
			return nil, 0
		}
		return r.unicodeClass(char == 'P'), 0
	case 'n':
		return nil, '\n'
	case 'r':
		return nil, '\r'
	case 't':
		return nil, '\t'
	case 'v':
		return nil, '\v'
	case 'f':
		return nil, '\f'
	case 'b':
		if inClass {
			return nil, '\b'
		}
	case '0':
		if r.more() && r.next() >= '0' && r.next() <= '9' {
			r.fail(`has an octal escape; write it as \x00`)
		}
		return nil, 0
	case 'c':
		letter := r.next()
		if letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z' {
			r.at++
			return nil, letter % 32
		}
		r.fail(`has a \c without a letter`)
		return nil, 0
	case 'x':
		if code, ok := r.hex(2); ok {
			return nil, code
		}
		r.fail(`has an unreadable \x escape`)
		return nil, 0
	case 'u':
		return nil, r.unicodeEscape()
	}
	switch {
	case char >= '1' && char <= '9', char == 'k', char == 'B':
		r.fail(`has an escape \%c that means nothing there`, char)
	case r.pattern.unicode && !strings.ContainsRune(`^$\.*+?()[]{}|/`, char) && !(inClass && char == '-'):
		r.fail(`has an escape \%c, which the flag u does not allow`, char)
	}
	return nil, char
}

func (r *regexReader) hex(digits int) (rune, bool) {
	if r.at+digits > len(r.chars) {
		return 0, false
	}
	code, err := strconv.ParseUint(string(r.chars[r.at:r.at+digits]), 16, 32)
	if err != nil {
		return 0, false
	}
	r.at += digits
	return rune(code), true
}

func (r *regexReader) unicodeEscape() rune {
	unreadable := func() rune {
		r.fail(`has an unreadable \u escape`)
		return 0
	}
	if r.pattern.unicode && r.accept("{") {
		start := r.at
		for r.more() && r.next() != '}' {
			r.at++
		}
		code, err := strconv.ParseUint(string(r.chars[start:r.at]), 16, 32)
		if err != nil || code > unicode.MaxRune || !r.accept("}") || code >= firstHalf && code <= lastHalf {
			return unreadable()
		}
		return rune(code)
	}
	code, ok := r.hex(4)
	if !ok {
		return unreadable()
	}
	if r.pattern.unicode && code >= firstHalf && code <= lastHalf {
		// The two halves of one character.
		if low, ok := rune(0), code < 0xDC00 && r.accept(`\u`); ok {
			if low, ok = r.hex(4); ok && low >= 0xDC00 && low <= lastHalf {
				return 0x10000 + (code-firstHalf)<<10 + (low - 0xDC00)
			}
		}
		return unreadable()
	}
	return code
}

// categories are the classes of Unicode a pattern may name, by the names that
// JavaScript has for them and Go does not.
var categories = map[string]string{
	"Letter": "L", "Lowercase_Letter": "Ll", "Uppercase_Letter": "Lu", "Titlecase_Letter": "Lt", "Modifier_Letter": "Lm", "Other_Letter": "Lo",
	"Mark": "M", "Nonspacing_Mark": "Mn", "Number": "N", "Decimal_Number": "Nd", "Punctuation": "P", "punct": "P", "Symbol": "S",
	"Currency_Symbol": "Sc", "Separator": "Z", "Space_Separator": "Zs",
}

// unicodeClass reads `{L}`, `{Letter}`, `{Script=Greek}` or `{sc=Greek}`.
func (r *regexReader) unicodeClass(negated bool) *charSet {
	start := r.at
	for r.more() && r.next() != '}' {
		r.at++
	}
	if start >= len(r.chars) || r.chars[start] != '{' || !r.accept("}") {
		r.fail(`has an unreadable \p{…}`)
		return nil
	}
	name := string(r.chars[start+1 : r.at-1])
	script, isScript := strings.CutPrefix(name, "Script=")
	if !isScript {
		script, isScript = strings.CutPrefix(name, "sc=")
	}
	name = strings.TrimPrefix(strings.TrimPrefix(name, "gc="), "General_Category=")
	class := categories[name]
	if class == "" {
		class = name
	}
	switch {
	case isScript && unicode.Scripts[script] != nil:
		class = script
	case isScript || unicode.Categories[class] == nil || len(class) > 2 || class == "LC" || class == "Cn" || class == "C" || class == "Cs":
		r.fail(`has the class \p{%s}, which expressions do not have`, brief(name))
		return nil
	case r.pattern.ignoreCase && class != "L" && class != "N" && class != "P" && class != "Nd" && class != "Zs" && class != "Z" && class != "Sc":
		// Whose letters have another case outside of it.
		r.fail(`has the class \p{%s} beside the flag i, which expressions do not have`, brief(name))
		return nil
	case r.pattern.ignoreCase && (isScript || negated && class == "L"):
		r.fail(`has the class \p{%s} beside the flag i, which expressions do not have`, brief(name))
		return nil
	}
	return &charSet{classes: []string{class}, negated: negated}
}

// class reads `[…]` after its bracket.
func (r *regexReader) class() any {
	made := &charSet{negated: r.accept("^")}
	// one is a single character of the class, or a set of them.
	one := func() (*charSet, rune) {
		char := r.next()
		if r.at++; char == '\\' {
			return r.escaped(true)
		}
		return nil, char
	}
	add := func(set *charSet) {
		if !set.negated {
			made.ranges = append(made.ranges, set.ranges...)
			made.classes = append(made.classes, set.classes...)
			return
		}
		for _, class := range set.classes {
			made.classes = append(made.classes, "^"+class)
		}
		if set.ranges != nil {
			made.ranges = append(made.ranges, complement(set.ranges)...)
		}
	}
	for r.err == nil && r.more() && r.next() != ']' {
		set, first := one()
		if set != nil {
			if r.pattern.unicode && r.next() == '-' && r.at+1 < len(r.chars) && r.chars[r.at+1] != ']' {
				return r.fail("has a range that begins with a class")
			}
			add(set)
			continue
		}
		if r.err != nil {
			break
		}
		if r.next() != '-' || r.at+1 >= len(r.chars) || r.chars[r.at+1] == ']' {
			made.ranges = append(made.ranges, first, first)
			continue
		}
		r.at++
		set, last := one()
		switch {
		case r.err != nil:
		case set != nil && r.pattern.unicode:
			return r.fail("has a range that ends with a class")
		case set != nil:
			// `[a-\d]` is the three of them.
			made.ranges = append(made.ranges, first, first, '-', '-')
			add(set)
		case last < first:
			return r.fail("has a range that ends before it begins")
		default:
			made.ranges = append(made.ranges, first, last)
		}
	}
	if !r.accept("]") {
		return r.fail("does not close a [")
	}
	return regexSet{r.folded(made)}
}

// complement is every character that is in none of the ranges.
func complement(ranges []rune) []rune {
	var made []rune
	from := rune(0)
	for _, pair := range sortedRanges(ranges) {
		if pair[0] > from {
			made = append(made, from, pair[0]-1)
		}
		from = max(from, pair[1]+1)
	}
	if from <= unicode.MaxRune {
		made = append(made, from, unicode.MaxRune)
	}
	return made
}

func sortedRanges(ranges []rune) [][2]rune {
	pairs := make([][2]rune, 0, len(ranges)/2)
	for index := 0; index+1 < len(ranges); index += 2 {
		pairs = append(pairs, [2]rune{ranges[index], ranges[index+1]})
	}
	slices.SortFunc(pairs, func(left, right [2]rune) int { return int(left[0]) - int(right[0]) })
	return pairs
}

// folded is a set with the other cases of its letters, where the flag i asks for
// them.
func (r *regexReader) folded(set *charSet) *charSet {
	if !r.pattern.ignoreCase {
		return set
	}
	if len(set.classes) > 0 && slices.Contains(set.classes, "L") {
		// The one mark whose capital is a letter.
		set.ranges = append(set.ranges, 0x345, 0x345)
	}
	whole := len(set.ranges)
	for index := 0; index < whole; index += 2 {
		first, last := set.ranges[index], set.ranges[index+1]
		for _, letters := range [2][2]rune{{'a', 'z'}, {'A', 'Z'}} {
			from, to := max(first, letters[0]), min(last, letters[1])
			if from <= to {
				set.ranges = append(set.ranges, from^0x20, to^0x20)
			}
		}
		if last < 0x80 && !r.pattern.unicode {
			continue
		}
		classes := caseClasses(r.pattern.unicode)
		at, _ := slices.BinarySearchFunc(classes, first, func(class caseClass, char rune) int { return int(class.char) - int(char) })
		for ; at < len(classes) && classes[at].char <= last; at++ {
			for _, other := range classes[at].others {
				if other < first || other > last {
					set.ranges = append(set.ranges, other, other)
				}
			}
		}
	}
	if r.added += len(set.ranges) - whole; r.added > maxPatternParts {
		r.fail("has too many letters beside the flag i")
	}
	return set
}

// caseClass is a character and those that are the same but for case.
type caseClass struct {
	char   rune
	others []rune
}

func caseClasses(unicodeRules bool) []caseClass {
	if unicodeRules {
		return foldedByUnicode()
	}
	return foldedByUpperCase()
}

// foldedByUnicode is how the flags i and u compare: by Unicode's simple folding.
var foldedByUnicode = sync.OnceValue(func() []caseClass {
	return caseClassesBy(unicode.MaxRune, func(char rune) rune {
		least := char
		for other := unicode.SimpleFold(char); other != char; other = unicode.SimpleFold(other) {
			least = min(least, other)
		}
		return least
	})
})

// foldedByUpperCase is how the flag i compares alone: by the capital letter, where
// that is one character, and never one of ASCII for one that is not.
var foldedByUpperCase = sync.OnceValue(func() []caseClass {
	return caseClassesBy(0xFFFF, func(char rune) rune {
		upper := unicode.ToUpper(char)
		if upper > 0xFFFF || char >= 0x80 && upper < 0x80 || longUpperCase(char) {
			return char
		}
		return upper
	})
})

func caseClassesBy(last rune, key func(rune) rune) []caseClass {
	byKey := map[rune][]rune{}
	add := func(char rune) { byKey[key(char)] = append(byKey[key(char)], char) }
	for _, table := range unicode.CaseRanges {
		for char := rune(table.Lo); char <= rune(table.Hi) && char <= last; char++ {
			add(char)
		}
	}
	// These have no other case of one character, and are still the same as one.
	for _, char := range []rune{0xDF, 0x390, 0x3B0, 0x1FD3, 0x1FE3, 0xFB05, 0xFB06} {
		add(char)
	}
	var made []caseClass
	for _, same := range byKey {
		for index, char := range same {
			if len(same) > 1 {
				made = append(made, caseClass{char, slices.Delete(slices.Clone(same), index, index+1)})
			}
		}
	}
	slices.SortFunc(made, func(left, right caseClass) int { return int(left.char) - int(right.char) })
	return made
}

// longUpperCase is whether the capital of a letter is more than one character,
// as that of ß is.
func longUpperCase(char rune) bool {
	switch {
	case char == 0xDF, char == 0x149, char == 0x1F0, char == 0x390, char == 0x3B0, char == 0x587:
		return true
	case char >= 0x1E96 && char <= 0x1E9A, char >= 0x1F50 && char <= 0x1F56 && char%2 == 0, char >= 0x1F80 && char <= 0x1FAF:
		return true
	case char == 0x1FB2, char == 0x1FB3, char == 0x1FB4, char == 0x1FB6, char == 0x1FB7, char == 0x1FBC:
		return true
	case char == 0x1FC2, char == 0x1FC3, char == 0x1FC4, char == 0x1FC6, char == 0x1FC7, char == 0x1FCC:
		return true
	case char == 0x1FD2, char == 0x1FD3, char == 0x1FD6, char == 0x1FD7, char >= 0x1FE2 && char <= 0x1FE4, char == 0x1FE6, char == 0x1FE7:
		return true
	case char == 0x1FF2, char == 0x1FF3, char == 0x1FF4, char == 0x1FF6, char == 0x1FF7, char == 0x1FFC:
		return true
	}
	return char >= 0xFB00 && char <= 0xFB06 || char >= 0xFB13 && char <= 0xFB17
}

// ---- what a pattern is, and how it is written ----

// matchesNothing is whether a part can match an empty text.
func matchesNothing(part any) bool {
	switch typed := part.(type) {
	case regexSet:
		return false
	case regexSeq:
		return !slices.ContainsFunc(typed.parts, func(part any) bool { return !matchesNothing(part) })
	case regexAlt:
		return slices.ContainsFunc(typed.options, matchesNothing)
	case regexGroup:
		return matchesNothing(typed.of)
	case regexRepeat:
		return typed.min == 0 || matchesNothing(typed.of)
	}
	return true
}

// maybeCaptures is whether a part has a group that is left out of some matches of
// it. optional is whether the part itself is.
func maybeCaptures(part any, optional bool) bool {
	switch typed := part.(type) {
	case regexSeq:
		return slices.ContainsFunc(typed.parts, func(part any) bool { return maybeCaptures(part, optional) })
	case regexAlt:
		return slices.ContainsFunc(typed.options, func(part any) bool { return maybeCaptures(part, true) })
	case regexGroup:
		return optional || maybeCaptures(typed.of, optional)
	case regexRepeat:
		return maybeCaptures(typed.of, optional || typed.min == 0)
	}
	return false
}

// repeatsFit is whether Go repeats the pattern as often as it asks.
func repeatsFit(part any, left int) bool {
	switch typed := part.(type) {
	case regexSeq:
		return !slices.ContainsFunc(typed.parts, func(part any) bool { return !repeatsFit(part, left) })
	case regexAlt:
		return !slices.ContainsFunc(typed.options, func(part any) bool { return !repeatsFit(part, left) })
	case regexGroup:
		return repeatsFit(typed.of, left)
	case regexRepeat:
		times := max(typed.min, typed.max)
		if times > left {
			return false
		}
		return repeatsFit(typed.of, left/max(times, 1))
	}
	return true
}

func partsOf(part any) int {
	size := 1
	switch typed := part.(type) {
	case regexSet:
		// A class of Unicode is some hundred ranges.
		size += len(typed.set.ranges)/8 + 50*len(typed.set.classes)
	case regexSeq:
		for _, part := range typed.parts {
			size = min(size+partsOf(part), 2*maxPatternParts)
		}
	case regexAlt:
		for _, part := range typed.options {
			size = min(size+partsOf(part), 2*maxPatternParts)
		}
	case regexGroup:
		size += partsOf(typed.of)
	case regexRepeat:
		size += times(max(typed.min, typed.max, 1), partsOf(typed.of))
	}
	return min(size, 2*maxPatternParts)
}

// beginsWith is the text that every match of a tree begins with, as far as that
// is plain to see.
func beginsWith(tree any) string {
	sequence, ok := tree.(regexSeq)
	if !ok {
		return ""
	}
	var text strings.Builder
	for _, part := range sequence.parts {
		set, ok := part.(regexSet)
		if !ok || set.set.negated || set.set.classes != nil || len(set.set.ranges) != 2 || set.set.ranges[0] != set.set.ranges[1] {
			break
		}
		char := set.set.ranges[0]
		if char >= firstHalf && char <= lastHalf || char == unicode.ReplacementChar {
			break
		}
		text.WriteRune(char)
	}
	return text.String()
}

// singleSet is the characters of `[a-z]`, or of `[a-z]+`, which is a run of them.
func singleSet(tree any) (set *charSet, runs bool) {
	sequence, ok := tree.(regexSeq)
	if !ok || len(sequence.parts) != 1 {
		return nil, false
	}
	part := sequence.parts[0]
	if repeat, ok := part.(regexRepeat); ok && repeat.min == 1 && repeat.max == -1 && !repeat.lazy {
		part, runs = repeat.of, true
	}
	if set, ok := part.(regexSet); ok && set.set.classes == nil {
		return set.set, runs
	}
	return nil, false
}

func writePattern(text *strings.Builder, of *pattern, part any) {
	switch typed := part.(type) {
	case regexSet:
		typed.set.write(text)
	case regexAssert:
		text.WriteString(typed.kind)
	case regexSeq:
		for _, part := range typed.parts {
			if _, isAlt := part.(regexAlt); isAlt {
				text.WriteString("(?:")
				writePattern(text, of, part)
				text.WriteString(")")
				continue
			}
			writePattern(text, of, part)
		}
	case regexAlt:
		for index, option := range typed.options {
			if index > 0 {
				text.WriteString("|")
			}
			writePattern(text, of, option)
		}
	case regexGroup:
		text.WriteString("(")
		writePattern(text, of, typed.of)
		text.WriteString(")")
	case regexRepeat:
		text.WriteString("(?:")
		writePattern(text, of, typed.of)
		text.WriteString(")")
		switch {
		case typed.min == 0 && typed.max == -1:
			text.WriteString("*")
		case typed.min == 1 && typed.max == -1:
			text.WriteString("+")
		case typed.min == 0 && typed.max == 1:
			text.WriteString("?")
		case typed.max == -1:
			fmt.Fprintf(text, "{%d,}", typed.min)
		default:
			fmt.Fprintf(text, "{%d,%d}", typed.min, typed.max)
		}
		if typed.lazy {
			text.WriteString("?")
		}
	}
}

func (set *charSet) write(text *strings.Builder) {
	if len(set.ranges) == 0 && len(set.classes) == 0 {
		if set.negated {
			text.WriteString("(?s:.)")
		} else {
			text.WriteString(`[^\x00-\x{10FFFF}]`)
		}
		return
	}
	text.WriteString("[")
	if set.negated {
		text.WriteString("^")
	}
	for index := 0; index < len(set.ranges); index += 2 {
		first, last := set.ranges[index], set.ranges[index+1]
		if last < firstHalf || first > lastHalf {
			writeRange(text, first, last)
			continue
		}
		// The halves stand somewhere else.
		if first < firstHalf {
			writeRange(text, first, firstHalf-1)
		}
		writeRange(text, max(first, firstHalf)-firstHalf+halfBase, min(last, lastHalf)-firstHalf+halfBase)
		if last > lastHalf {
			writeRange(text, lastHalf+1, last)
		}
	}
	for _, class := range set.classes {
		if name, negated := strings.CutPrefix(class, "^"); negated {
			text.WriteString(`\P{` + name + "}")
		} else {
			text.WriteString(`\p{` + class + "}")
		}
	}
	text.WriteString("]")
}

func writeRange(text *strings.Builder, first, last rune) {
	fmt.Fprintf(text, `\x{%X}`, first)
	if last != first {
		fmt.Fprintf(text, `-\x{%X}`, last)
	}
}

// has is whether a character, or a half of one, is in the set. The set has no
// classes of Unicode.
func (set *charSet) has(char rune) bool {
	for index := 0; index < len(set.ranges); index += 2 {
		if char >= set.ranges[index] && char <= set.ranges[index+1] {
			return !set.negated
		}
	}
	return set.negated
}
