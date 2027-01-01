package expression

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// This file matches texts against the regular expressions of regexsyntax.go, and
// has the methods that take one.

func (p *parser) patternLiteral(from token) (node, error) {
	made, err := newPattern(from.text, from.texts[0])
	if err != nil {
		return nil, fmt.Errorf("expression: %w", err)
	}
	made.readsMatch = p.readsMatch
	return patternNode{pattern: made}, nil
}

// once is a regular expression that is asked for one match where it is written.
// The flag g only says where the next one begins.
func once(tree node) node {
	switch typed := tree.(type) {
	case patternNode:
		first := *typed.pattern
		first.global = false
		return patternNode{pattern: &first}
	case newPatternNode:
		typed.once = true
		return typed
	}
	return tree
}

// newPattern is `new RegExp(text, flags)`. A function that makes the same one for
// every entry of a list gets it back.
func (e *evaluator) newPattern(expression newPatternNode) (any, error) {
	args, err := e.arguments(callNode{args: expression.args})
	if err != nil {
		return nil, err
	}
	if err := oneOrTwo.checkLeast("RegExp", len(args)); err != nil {
		return nil, err
	}
	source, flags := "", ""
	if from, isPattern := args[0].(*pattern); isPattern {
		source, flags = from.source, from.flags
	} else if !IsUndefined(args[0]) {
		if source, err = e.argument(args[0]); err != nil {
			return nil, err
		}
	}
	if len(args) > 1 && !IsUndefined(args[1]) {
		if flags, err = e.argument(args[1]); err != nil {
			return nil, err
		}
	}
	steps := len(source) / (convertRate / 4)
	if strings.Contains(flags, "i") && (strings.Contains(source, `\`) || len(source) != utf8.RuneCountInString(source)) {
		// Every letter past ASCII is looked up among the cases of all.
		steps += 8 * len(source)
	}
	if err := e.charge(steps); err != nil {
		return nil, err
	}
	kept := e.keep()
	if kept.made != nil && kept.made.source == source && kept.made.flags == flags && kept.madeOnce == expression.once {
		return kept.made, nil
	}
	made, err := newPattern(source, flags)
	if err != nil {
		return nil, err
	}
	made.readsMatch = expression.readsMatch
	made.global = made.global && !expression.once
	kept.made, kept.madeOnce = made, expression.once
	return made, e.hold(collectionSize + 8*len(source))
}

// String is the pattern as `/a/g`.
func (p *pattern) String() string {
	source := p.source
	if source == "" {
		source = "(?:)"
	}
	var text strings.Builder
	text.WriteByte('/')
	class := false
	for index := 0; index < len(source); index++ {
		char := source[index]
		switch char {
		case '\\':
			text.WriteByte(char)
			if index++; index == len(source) {
				continue
			}
			char = source[index]
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				text.WriteByte('\\')
			}
		}
		if char == '\n' {
			text.WriteString(`\n`)
			continue
		}
		text.WriteByte(char)
	}
	text.WriteByte('/')
	for _, flag := range "gimsu" {
		if strings.ContainsRune(p.flags, flag) {
			text.WriteRune(flag)
		}
	}
	return text.String()
}

// compiledPattern is a pattern for a match at the start of a text, and for one
// after a character that counts.
type compiledPattern struct {
	first, after *regexp.Regexp
}

// compiledPatterns remembers what was compiled lately. A node matches every item
// against the same few patterns, and to compile one takes longer than to match a
// short text.
var compiledPatterns = patternCache{made: map[string]compiledPattern{}}

const (
	// rememberedParts bounds what is remembered, some hundred bytes for a part,
	// and largestRemembered one pattern.
	rememberedParts   = 50_000
	largestRemembered = 2_000
)

type patternCache struct {
	mu    sync.RWMutex
	made  map[string]compiledPattern
	parts int
}

func (cache *patternCache) get(of *pattern) (compiledPattern, error) {
	cache.mu.RLock()
	made, found := cache.made[of.written]
	cache.mu.RUnlock()
	if found {
		return made, nil
	}
	var err error
	if made.first, err = regexp.Compile(of.written); err == nil && of.looksBack {
		// The first character is the one before, and the pattern the group.
		made.after, err = regexp.Compile(`\A(?s:.)(?s:.*?)(` + of.written + ")")
	}
	if err != nil {
		return made, fmt.Errorf("the regular expression /%s/ is more than expressions can match", brief(of.source))
	}
	if of.parts > largestRemembered {
		return made, nil
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.parts += of.parts; cache.parts > rememberedParts {
		clear(cache.made)
		cache.parts = of.parts
	}
	// The pattern may be a part of a longer text (see parsedExpressions).
	cache.made[strings.Clone(of.written)] = made
	return made, nil
}

// matcher looks for a pattern in a text, from one match to the next.
type matcher struct {
	e        *evaluator
	pattern  *pattern
	compiled compiledPattern
	text     string
	reader   patternReader
	// counted is how many characters there are up to countedTo (see position).
	counted, countedTo int
}

func (e *evaluator) matcher(of *pattern, text string) (*matcher, error) {
	if err := e.charge(1); err != nil {
		return nil, err
	}
	if of.lines && strings.ContainsAny(text, "\r\u2028\u2029") {
		return nil, fmt.Errorf(`%s asks for the start or the end of a line, and expressions know only \n: take out the \r first, with .replaceAll('\r', '')`, brief(of.String()))
	}
	if of.words && strings.ContainsAny(text, "\u017F\u212A") {
		return nil, fmt.Errorf(`%s looks for words beside the flags i and u, in a text with letters it would not tell from s and k`, brief(of.String()))
	}
	if of.inside && strings.ContainsFunc(text, func(char rune) bool { return char > 0xFFFF }) {
		// JavaScript finds a \B between the two halves of a character, flag or not.
		return nil, errHalfCharacter
	}
	kept := e.keep()
	if kept.matched != of {
		// Compiling it counts whoever had it done.
		if err := e.charge(20 + of.parts); err != nil {
			return nil, err
		}
		kept.matched, kept.compiled = of, compiledPattern{}
		if of.single == nil {
			var err error
			if kept.compiled, err = compiledPatterns.get(of); err != nil {
				kept.matched = nil
				return nil, err
			}
		}
	}
	return &matcher{e: e, pattern: of, compiled: kept.compiled, text: text}, nil
}

// halfAt is whether a position is between the two halves of a character.
func halfAt(text string, at int) bool {
	if at == 0 || at >= len(text) || utf8.RuneStart(text[at]) || text[at-1] < 0xF0 {
		return false
	}
	_, size := utf8.DecodeRuneInString(text[at-1:])
	return size == 4
}

// step is how far it is from a position to the next one.
func (m *matcher) step(at int) int {
	if halfAt(m.text, at) {
		return 3
	}
	_, size := utf8.DecodeRuneInString(m.text[at:])
	if size == 4 && !m.pattern.unicode {
		return 1
	}
	return max(size, 1)
}

// charAt is the character or the half at a position.
func (m *matcher) charAt(at int) (char rune, size int) {
	if char := m.text[at]; char < utf8.RuneSelf {
		return rune(char), 1
	}
	if halfAt(m.text, at) {
		char, _ = utf8.DecodeRuneInString(m.text[at-1:])
		_, low := halves(char)
		return low, 3
	}
	if char, size = utf8.DecodeRuneInString(m.text[at:]); size == 4 && !m.pattern.unicode {
		high, _ := halves(char)
		return high, 1
	}
	return char, size
}

// from is the first match at or after a position: where it and its groups begin
// and end, or nil.
func (m *matcher) from(at int) ([]int, error) {
	if m.pattern.single != nil {
		return m.run(at)
	}
	if begins := m.pattern.begins; begins != "" {
		found := strings.Index(m.text[at:], begins)
		if found < 0 {
			return nil, m.e.scan(len(m.text)-at, searchRate)
		}
		if err := m.e.scan(found, searchRate); err != nil {
			return nil, err
		}
		at += found
	}
	m.reader = patternReader{matcher: m, at: at}
	base, expression := at, m.compiled.first
	if at > 0 && m.pattern.looksBack {
		expression = m.compiled.after
		m.reader.before = m.before(at)
		// The character before counts as one byte.
		base--
	}
	// The library keeps where every group began and ended for each part that is in
	// question, at this character and at the next one.
	room := times(m.pattern.parts, 16*(2+len(m.pattern.names)))
	if err := m.e.hold(room); err != nil {
		return nil, err
	}
	found := expression.FindReaderSubmatchIndex(&m.reader)
	m.e.live -= room
	if err := m.reader.settle(); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, nil
	}
	if expression == m.compiled.after {
		found = found[2:]
	}
	for index := range found {
		if found[index] >= 0 {
			found[index] += base
		}
	}
	return found, nil
}

// before is the character or the half that ends at a position.
func (m *matcher) before(at int) rune {
	if halfAt(m.text, at) {
		char, _ := m.charAt(at - 1)
		return char
	}
	char, size := utf8.DecodeLastRuneInString(m.text[:at])
	if size == 4 && !m.pattern.unicode {
		_, char = halves(char)
	}
	return char
}

// run is from for a pattern that is a single set of characters, or a run of them.
func (m *matcher) run(at int) ([]int, error) {
	set, start := m.pattern.single, -1
	begin := at
	for at < len(m.text) {
		char, size := m.charAt(at)
		if set.has(char) {
			if start < 0 {
				start = at
			}
			if !m.pattern.runs {
				at += size
				break
			}
		} else if start >= 0 {
			break
		}
		at += size
	}
	if err := m.e.charge(1 + (at-begin)*(4+len(set.ranges)/2)/convertRate); err != nil || start < 0 {
		return nil, err
	}
	return []int{start, at}, nil
}

// patternReader hands a text to Go's matcher and counts what that reads of it:
// how far it looks past a match, nobody else can tell.
type patternReader struct {
	matcher *matcher
	at      int
	// before is the character before the text, or 0 for none.
	before rune
	read   int
	err    error
}

// readAhead is how many characters are read before they are counted.
const readAhead = 256

func (reader *patternReader) ReadRune() (char rune, size int, err error) {
	if char = reader.before; char != 0 {
		reader.before = 0
		return shifted(char), 1, nil
	}
	if reader.at >= len(reader.matcher.text) || reader.err != nil {
		return 0, 0, io.EOF
	}
	if reader.read++; reader.read == readAhead {
		if reader.settle() != nil {
			return 0, 0, io.EOF
		}
	}
	char, size = reader.matcher.charAt(reader.at)
	reader.at += size
	return shifted(char), size, nil
}

// shifted is where a half stands in a written pattern.
func shifted(char rune) rune {
	if char >= firstHalf && char <= lastHalf {
		return char - firstHalf + halfBase
	}
	return char
}

// settle counts what was read since the last time.
func (reader *patternReader) settle() error {
	if reader.err != nil {
		return reader.err
	}
	// All the parts of a pattern can be in question at once, at every character,
	// and each remembers where every group began and ended. The place after the
	// last character is one more.
	of := reader.matcher.pattern
	parts := times(of.parts, 1+len(of.names)/8)
	reader.err = reader.matcher.e.charge(1 + reader.read/2 + times(reader.read+1, parts)/40)
	reader.read = 0
	return reader.err
}

var errHalfCharacter = errors.New("expression stopped because it cuts a character such as an emoji in half; a regular expression keeps it whole with the flag u")

// piece is the text from one position to another.
func (m *matcher) piece(from, to int) (string, error) {
	if from >= to {
		return "", nil
	}
	if halfAt(m.text, from) || halfAt(m.text, to) {
		return "", errHalfCharacter
	}
	return m.text[from:to], nil
}

// group is what a group matched, or undefined for one that did not.
func (m *matcher) group(found []int, index int) (any, error) {
	if found[2*index] < 0 {
		return Undefined, nil
	}
	piece, err := m.piece(found[2*index], found[2*index+1])
	if err != nil {
		return nil, err
	}
	return m.e.part(piece, m.text)
}

// groups is a match as a list: all of it, and what each group matched.
func (m *matcher) groups(found []int) ([]any, error) {
	if m.pattern.lost {
		return nil, fmt.Errorf("%s has a group inside a repeat that not every turn fills, which expressions cannot tell; put the repeat into one group", brief(m.pattern.String()))
	}
	count := len(found) / 2
	if err := m.e.charge(count / entryRate); err != nil {
		return nil, err
	}
	if err := m.e.holdList(count); err != nil {
		return nil, err
	}
	// The place after the last is for matched.
	list := make([]any, count, count+1)
	for index := range list {
		var err error
		if list[index], err = m.group(found, index); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// position is a place in the text as a number of characters. It counts on from
// the last place it was asked for: every match asks for its own.
func (m *matcher) position(at int) (float64, error) {
	if halfAt(m.text, at) {
		return 0, errHalfCharacter
	}
	if at < m.countedTo {
		m.countedTo, m.counted = 0, 0
	}
	if err := m.e.scan(at-m.countedTo, copyRate/2); err != nil {
		return 0, err
	}
	m.counted += utf8.RuneCountInString(m.text[m.countedTo:at])
	m.countedTo = at
	return float64(m.counted), nil
}

// namedGroups is the groups with a name as an object, or undefined without any.
func (e *evaluator) namedGroups(of *pattern, groups []any) (any, error) {
	if !of.named {
		return Undefined, nil
	}
	if err := e.charge(len(groups) / 2); err != nil {
		return nil, err
	}
	if err := e.holdFields(len(groups)); err != nil {
		return nil, err
	}
	named := make(map[string]any, len(groups))
	for index, name := range of.names {
		if name != "" {
			named[name] = groups[index]
		}
	}
	return named, nil
}

// madeMatch is what the list of a match has beside its entries. It stands in the
// list, one place past its end: it lasts as long as the list does, and a copy of
// the list has none, as in JavaScript.
type madeMatch struct {
	pattern *pattern
	text    string
	at      float64
}

// matchOf is what a list has beside its entries, or nil where no match gave it.
func matchOf(list []any) *madeMatch {
	if len(list) == cap(list) {
		return nil
	}
	made, _ := list[:len(list)+1][len(list)].(*madeMatch)
	return made
}

// matched is the list of a match, with what an expression may ask for beside its
// entries.
func (m *matcher) matched(found []int) (any, error) {
	list, err := m.groups(found)
	if err != nil || !m.pattern.readsMatch {
		return list, err
	}
	at, err := m.position(found[0])
	if err != nil {
		return nil, err
	}
	list[:len(list)+1][len(list)] = &madeMatch{pattern: m.pattern, text: m.text, at: at}
	return list, m.e.holdText(collectionSize)
}

// matchField is `groups`, `index` or `input` of a match.
func (e *evaluator) matchField(list []any, name string) (value any, found bool, err error) {
	made := matchOf(list)
	if made == nil {
		return nil, false, nil
	}
	switch name {
	case "groups":
		value, err = e.namedGroups(made.pattern, list)
		return value, true, err
	case "index":
		return made.at, true, nil
	case "input":
		return made.text, true, nil
	}
	return nil, false, nil
}

// each calls visit for every match, or for the first one without the flag g.
func (m *matcher) each(all bool, visit func(found []int) error) error {
	for at := 0; at <= len(m.text); {
		found, err := m.from(at)
		if err != nil || found == nil {
			return err
		}
		if err := visit(found); err != nil || !all {
			return err
		}
		if at = found[1]; found[0] == found[1] {
			if at == len(m.text) {
				return nil
			}
			at += m.step(at)
		}
	}
	return nil
}

// matchPatterns is match() of a regular expression: every match with the flag g,
// and else the first one with its groups.
func (e *evaluator) matchPattern(of *pattern, text string) (any, error) {
	m, err := e.matcher(of, text)
	if err != nil {
		return nil, err
	}
	var result any
	var all []any
	err = m.each(of.global, func(found []int) error {
		if !of.global {
			result, err = m.matched(found)
			return err
		}
		piece, err := m.group(found, 0)
		if err != nil {
			return err
		}
		all = append(all, piece)
		// The list doubles as it grows.
		return e.hold(2 * entrySize)
	})
	if err != nil {
		return nil, err
	}
	if all != nil {
		return all, nil
	}
	return result, nil
}

// asPattern is an argument as a regular expression, as JavaScript makes one of
// the text that search() and matchAll() are given.
func (e *evaluator) asPattern(value any, flags string) (*pattern, error) {
	if of, ok := value.(*pattern); ok {
		return of, nil
	}
	made, err := e.newPattern(newPatternNode{args: []node{literalNode{value}, literalNode{flags}}, readsMatch: true})
	if err != nil {
		return nil, err
	}
	of, _ := made.(*pattern)
	return of, nil
}

func registerPatterns() {
	registerE("matchAll", fixed(1), stringMethod("matchAll", func(e *evaluator, text string, args []any) (any, error) {
		of, err := e.asPattern(args[0], "g")
		if err != nil {
			return nil, err
		}
		if !of.global {
			return nil, fmt.Errorf("matchAll() needs the flag g: /…/g")
		}
		m, err := e.matcher(of, text)
		if err != nil {
			return nil, err
		}
		all := []any{}
		return all, m.each(true, func(found []int) error {
			list, err := m.matched(found)
			if err != nil {
				return err
			}
			all = append(all, list)
			return e.hold(2 * entrySize)
		})
	}))
	registerE("search", fixed(1), stringMethod("search", func(e *evaluator, text string, args []any) (any, error) {
		of, err := e.asPattern(args[0], "")
		if err != nil {
			return nil, err
		}
		m, err := e.matcher(of, text)
		if err != nil {
			return nil, err
		}
		found, err := m.from(0)
		if err != nil || found == nil {
			return -1.0, err
		}
		return m.position(found[0])
	}))
	onPattern := func(name string, apply func(m *matcher) (any, error)) {
		registerE(name, noneOrOne, func(e *evaluator, receiver any, args []any) (any, error) {
			of, ok := receiver.(*pattern)
			if !ok {
				return nil, fmt.Errorf("%s() needs a regular expression, such as /a/.%s(text)", name, name)
			}
			if of.global {
				// It begins where its last match ended, wherever it is used next.
				// The parser knows the one that is written right there (see once).
				return nil, fmt.Errorf("%s() of a regular expression with a name goes on from the last match with the flag g; leave out the g", name)
			}
			var subject any = Undefined
			if len(args) > 0 {
				subject = args[0]
			}
			text, err := e.argument(subject)
			if err != nil {
				return nil, err
			}
			m, err := e.matcher(of, text)
			if err != nil {
				return nil, err
			}
			return apply(m)
		})
	}
	onPattern("test", func(m *matcher) (any, error) {
		found, err := m.from(0)
		return found != nil, err
	})
	onPattern("exec", func(m *matcher) (any, error) {
		found, err := m.from(0)
		if err != nil || found == nil {
			return nil, err
		}
		return m.matched(found)
	})
}

// splitPattern is split() at every match, with what the groups matched between
// the parts.
func (e *evaluator) splitPattern(of *pattern, text string, limit int) (any, error) {
	m, err := e.matcher(of, text)
	if err != nil {
		return nil, err
	}
	parts := []any{}
	add := func(part any) error {
		if len(parts) < limit {
			parts = append(parts, part)
		}
		return e.hold(2 * entrySize)
	}
	begin, at := 0, 0
	for at < len(text) && len(parts) < limit {
		found, err := m.from(at)
		if err != nil {
			return nil, err
		}
		if found == nil || found[0] >= len(text) {
			break
		}
		if found[1] == begin {
			// Nothing between two parts that are both empty.
			at = found[0] + m.step(found[0])
			continue
		}
		piece, err := m.piece(begin, found[0])
		if err != nil {
			return nil, err
		}
		part, err := e.part(piece, text)
		if err != nil {
			return nil, err
		}
		if err := add(part); err != nil {
			return nil, err
		}
		if len(found) > 2 {
			groups, err := m.groups(found)
			if err != nil {
				return nil, err
			}
			for _, group := range groups[1:] {
				if err := add(group); err != nil {
					return nil, err
				}
			}
		}
		begin, at = found[1], found[1]
	}
	if text == "" {
		found, err := m.from(0)
		if err != nil {
			return nil, err
		}
		if found != nil {
			return parts, nil
		}
	}
	piece, err := m.piece(begin, len(text))
	if err != nil {
		return nil, err
	}
	part, err := e.part(piece, text)
	if err != nil {
		return nil, err
	}
	if len(parts) < limit {
		parts = append(parts, part)
	}
	return parts, nil
}

// replacePattern is replace() or replaceAll() of a regular expression.
func (e *evaluator) replacePattern(of *pattern, text string, with any, all bool) (any, error) {
	if all && !of.global {
		return nil, fmt.Errorf("replaceAll() needs the flag g: /…/g")
	}
	m, err := e.matcher(of, text)
	if err != nil {
		return nil, err
	}
	insert, err := e.replacement(with, m)
	if err != nil {
		return nil, err
	}
	var made strings.Builder
	begin, replaced := 0, false
	write := func(piece string) error {
		// A builder makes room for twice as much each time it is full.
		if err := e.holdText(2 * len(piece)); err != nil {
			return err
		}
		if err := e.scan(len(piece), copyRate); err != nil {
			return err
		}
		made.WriteString(piece)
		return nil
	}
	err = m.each(of.global, func(found []int) error {
		piece, err := m.piece(begin, found[0])
		if err != nil {
			return err
		}
		if err := write(piece); err != nil {
			return err
		}
		begin, replaced = found[1], true
		return insert(found, write)
	})
	if err != nil {
		return nil, err
	}
	if !replaced {
		return text, nil
	}
	piece, err := m.piece(begin, len(text))
	if err != nil {
		return nil, err
	}
	if err := write(piece); err != nil {
		return nil, err
	}
	return made.String(), nil
}

// replacement is what goes in the place of a match: a text with `$1` and the like
// filled in, or what a function answers.
func (e *evaluator) replacement(with any, m *matcher) (func(found []int, write func(string) error) error, error) {
	if fn, ok := with.(closure); ok {
		return func(found []int, write func(string) error) error {
			before := e.live
			groups, err := m.groups(found)
			if err != nil {
				return err
			}
			at, err := m.position(found[0])
			if err != nil {
				return err
			}
			args := append(groups, at, m.text)
			if m.pattern.named {
				named, err := e.namedGroups(m.pattern, groups)
				if err != nil {
					return err
				}
				args = append(args, named)
			}
			answer, err := e.replaceWith(fn, args)
			e.live = before
			if err != nil {
				return err
			}
			return write(answer)
		}, nil
	}
	if err := isReplacement(with); err != nil {
		return nil, err
	}
	e.lacks(with, nil)
	template, err := e.argument(with)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(template, "$") {
		return func(_ []int, write func(string) error) error { return write(template) }, nil
	}
	return func(found []int, write func(string) error) error { return m.fill(template, found, write) }, nil
}

// isReplacement refuses what JavaScript would call.
func isReplacement(with any) error {
	if namespace, ok := with.(namespaceValue); ok {
		return fmt.Errorf("replace with a function of your own: text => %s(text)", namespace.name)
	}
	return nil
}

// replaceWith is what a function answers for a match, as text.
func (e *evaluator) replaceWith(fn closure, args []any) (string, error) {
	if fn.refusal != nil {
		return "", fn.refusal
	}
	if fn.builtin == nil && len(args) > len(fn.params) {
		args = args[:len(fn.params)]
	}
	answer, err := e.callClosure(fn, args)
	if err != nil {
		return "", err
	}
	e.lacks(answer, nil)
	return e.text(answer)
}

// fill writes a replacement with what a match puts in the place of `$&`, `$1`,
// `$<name>` and the like.
func (m *matcher) fill(template string, found []int, write func(string) error) error {
	groups := len(found)/2 - 1
	for template != "" {
		if err := m.e.charge(1); err != nil {
			return err
		}
		at := strings.IndexByte(template, '$')
		if at < 0 || at+1 == len(template) {
			return write(template)
		}
		if err := write(template[:at]); err != nil {
			return err
		}
		from, to, length, isGroup := 0, 0, 2, false
		switch char := template[at+1]; {
		case char == '$':
			if err := write("$"); err != nil {
				return err
			}
		case char == '&':
			from, to = found[0], found[1]
		case char == '`':
			to = found[0]
		case char == '\'':
			from, to = found[1], len(m.text)
		case char >= '0' && char <= '9':
			number := int(char - '0')
			if at+2 < len(template) && template[at+2] >= '0' && template[at+2] <= '9' {
				if both, _ := strconv.Atoi(template[at+1 : at+3]); both >= 1 && both <= groups {
					number, length = both, 3
				}
			}
			if number < 1 || number > groups {
				if err := write(template[at : at+length]); err != nil {
					return err
				}
				break
			}
			from, to, isGroup = found[2*number], found[2*number+1], true
		case char == '<' && m.pattern.named:
			end := strings.IndexByte(template[at:], '>')
			if end < 0 {
				return write(template[at:])
			}
			name := template[at+2 : at+end]
			length = end + 1
			if err := m.e.charge(len(m.pattern.names) / entryRate); err != nil {
				return err
			}
			for index, known := range m.pattern.names {
				if index > 0 && known == name {
					from, to, isGroup = found[2*index], found[2*index+1], true
				}
			}
		default:
			if err := write("$"); err != nil {
				return err
			}
			length = 1
		}
		if from >= 0 && from < to {
			if m.pattern.lost && isGroup {
				_, err := m.groups(found)
				return err
			}
			piece, err := m.piece(from, to)
			if err != nil {
				return err
			}
			if err := write(piece); err != nil {
				return err
			}
		}
		template = template[at+length:]
	}
	return nil
}
