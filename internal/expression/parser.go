package expression

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// This file is the front half of the evaluator: it turns one `{{ … }}` body
// into a syntax tree.
//
// The bodies are JavaScript expressions. n8n evaluates them as JavaScript, so
// a workflow written anywhere else in the ecosystem uses operators, ternaries,
// `??`, optional chaining, template literals and arrow functions, and a grammar
// that only understood a root followed by field reads rejected the majority of
// them. Widening the grammar to the expression subset below is the difference
// between "a workflow that parses here" and "a workflow that was written for
// n8n".
//
// What stays true from the closed grammar it replaces: there is no assignment,
// no loop, no comma operator and no access to the host — an expression can only
// read the roots and transform what it reads with functions from a closed list.
// Statements exist inside a function's body alone (see syntax.go), and what they
// declare is gone with the call. Widening the syntax did not open a door to code;
// it removed a door that only blocked legitimate workflows.

// node is one syntax-tree node.
type node interface{}

type literalNode struct{ value any }

// identNode is a bare name: a root (`$json`), a global (`JSON`, `Math`) or an
// arrow function's parameter.
type identNode struct{ name string }

type memberNode struct {
	object   node
	name     string
	optional bool
}

type indexNode struct {
	object   node
	index    node
	optional bool
}

type callNode struct {
	callee   node
	args     []node
	optional bool
}

type unaryNode struct {
	op      string
	operand node
}

type binaryNode struct {
	op    string
	left  node
	right node
}

type conditionalNode struct{ test, then, otherwise node }

type arrayNode struct{ elements []node }

type objectNode struct {
	keys   []string
	values []node
}

// templateNode is a backtick literal. texts holds the literal parts and exprs
// the interpolations, so len(texts) == len(exprs)+1.
type templateNode struct {
	texts []string
	exprs []node
}

type arrowNode struct {
	params []string
	body   node
}

// nodeRefNode is the `$('Node')` form. The argument is an expression because
// `$('Node ' + suffix)` is legal JavaScript, even though a literal is the
// overwhelmingly common case.
type nodeRefNode struct{ name node }

// spreadNode is `...name` in an argument list, which n8n workflows write as
// `Math.max(...items)` and `$input.all()`-style helpers take.
type spreadNode struct{ value node }

// ---- tokens ----

type tokenKind int

const (
	tokenEOF tokenKind = iota
	tokenNumber
	tokenString
	tokenTemplate
	tokenIdent
	tokenPunct
	// tokenPattern is a regular expression: its text, and its flags in texts.
	tokenPattern
)

type token struct {
	kind   tokenKind
	text   string
	number float64
	texts  []string
	exprs  []string
	pos    int
	// newline is whether a line ends between the token before and this one,
	// which ends a statement.
	newline bool
}

func lex(source string) ([]token, error) {
	tokens := make([]token, 0, 16)
	position := 0
	newline := false
	var seen slashes
	for position < len(source) {
		char := source[position]
		read := len(tokens)
		switch {
		case char == ' ' || char == '\t' || char == '\n' || char == '\r':
			newline = newline || char == '\n' || char == '\r'
			position++
		case char == '/' && position+1 < len(source) && (source[position+1] == '/' || source[position+1] == '*'):
			last, closed := seen.skip(source, 0, position)
			if !closed {
				return nil, fmt.Errorf("expression has a comment that is not closed")
			}
			newline = newline || strings.ContainsAny(source[position:last+1], "\n\r")
			position = last + 1
		case char == '/' && beginsValue(source, 0, seen.before(source, 0, position)):
			last, closed := seen.skip(source, 0, position)
			if !closed {
				return nil, fmt.Errorf("expression has a regular expression that is not closed at %q", brief(source[position:]))
			}
			slash := strings.LastIndexByte(source[position:last+1], '/')
			tokens = append(tokens, token{
				kind: tokenPattern, text: source[position+1 : position+slash], texts: []string{source[position+slash+1 : last+1]}, pos: position,
			})
			position = last + 1
		case char >= '0' && char <= '9':
			next, number, err := lexNumber(source, position)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenNumber, text: source[position:next], number: number, pos: position})
			position = next
		case char == '\'' || char == '"':
			text, next, err := scanString(source, position, char)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenString, text: text, pos: position})
			position = next
		case char == '`':
			texts, exprs, next, err := scanTemplate(source, position)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenTemplate, texts: texts, exprs: exprs, pos: position})
			position = next
		case char == '$' || char == '_' || char >= utf8.RuneSelf || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z'):
			next := position
			for next < len(source) {
				character, size := utf8.DecodeRuneInString(source[next:])
				if !isIdentPart(character) {
					break
				}
				next += size
			}
			if next == position {
				// A `$` that is not followed by an identifier character is the
				// `$('Name')` root on its own.
				next = position + 1
			}
			tokens = append(tokens, token{kind: tokenIdent, text: source[position:next], pos: position})
			position = next
		default:
			operator, err := lexPunct(source, position)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenPunct, text: operator, pos: position})
			position += len(operator)
		}
		if len(tokens) > read {
			tokens[read].newline, newline = newline, false
		}
	}
	tokens = append(tokens, token{kind: tokenEOF, pos: len(source), newline: newline})
	return tokens, nil
}

// multiCharacterOperators is ordered longest first, so `===` never lexes as
// `==` followed by `=`.
var multiCharacterOperators = []string{"...", "===", "!==", "?.", "??", "=>", "==", "!=", "<=", ">=", "&&", "||", "**"}

func lexPunct(source string, position int) (string, error) {
	for _, operator := range multiCharacterOperators {
		if strings.HasPrefix(source[position:], operator) {
			return operator, nil
		}
	}
	char := source[position]
	// The parser takes a `;` and a `=` where a function has statements.
	if strings.IndexByte("+-*/%!<>()[]{}.?:,;=", char) >= 0 {
		return string(char), nil
	}
	return "", fmt.Errorf("expression contains unsupported character %q", string(char))
}

func isIdentStart(char rune) bool {
	return char == '$' || char == '_' || unicode.IsLetter(char)
}

func isIdentPart(char rune) bool {
	return isIdentStart(char) || unicode.IsDigit(char)
}

func lexNumber(source string, position int) (int, float64, error) {
	next := position
	for next < len(source) && source[next] >= '0' && source[next] <= '9' {
		next++
	}
	if next < len(source) && source[next] == '.' {
		next++
		for next < len(source) && source[next] >= '0' && source[next] <= '9' {
			next++
		}
	}
	if next < len(source) && (source[next] == 'e' || source[next] == 'E') {
		exponent := next + 1
		if exponent < len(source) && (source[exponent] == '+' || source[exponent] == '-') {
			exponent++
		}
		if exponent < len(source) && source[exponent] >= '0' && source[exponent] <= '9' {
			for exponent < len(source) && source[exponent] >= '0' && source[exponent] <= '9' {
				exponent++
			}
			next = exponent
		}
	}
	number, err := strconv.ParseFloat(source[position:next], 64)
	if err != nil {
		return 0, 0, fmt.Errorf("expression has an unreadable number %q", source[position:next])
	}
	return next, number, nil
}

// scanString reads one quoted literal, applying JavaScript's escape rules: an
// unknown escape is the character itself, not a Go error.
func scanString(source string, position int, quote byte) (string, int, error) {
	var builder strings.Builder
	index := position + 1
	for index < len(source) {
		char := source[index]
		switch char {
		case quote:
			return builder.String(), index + 1, nil
		case '\\':
			value, next, err := scanEscape(source, index)
			if err != nil {
				return "", 0, err
			}
			builder.WriteString(value)
			index = next
		case '\n':
			return "", 0, fmt.Errorf("expression has an unterminated string")
		default:
			builder.WriteByte(char)
			index++
		}
	}
	return "", 0, fmt.Errorf("expression has an unterminated string")
}

func scanEscape(source string, position int) (string, int, error) {
	if position+1 >= len(source) {
		return "", 0, fmt.Errorf("expression ends with a dangling backslash")
	}
	escape := source[position+1]
	switch escape {
	case 'n':
		return "\n", position + 2, nil
	case 't':
		return "\t", position + 2, nil
	case 'r':
		return "\r", position + 2, nil
	case 'b':
		return "\b", position + 2, nil
	case 'f':
		return "\f", position + 2, nil
	case 'v':
		return "\v", position + 2, nil
	case '0':
		return "\x00", position + 2, nil
	case 'u':
		if position+2 < len(source) && source[position+2] == '{' {
			end := strings.IndexByte(source[position+3:], '}')
			if end < 0 {
				return "", 0, fmt.Errorf("expression has an unclosed \\u{")
			}
			code, err := strconv.ParseUint(source[position+3:position+3+end], 16, 32)
			if err != nil {
				return "", 0, fmt.Errorf("expression has an unreadable \\u escape")
			}
			return string(rune(code)), position + 3 + end + 1, nil
		}
		if position+6 > len(source) {
			return "", 0, fmt.Errorf("expression has a short \\u escape")
		}
		code, err := strconv.ParseUint(source[position+2:position+6], 16, 32)
		if err != nil {
			return "", 0, fmt.Errorf("expression has an unreadable \\u escape")
		}
		// A character past U+FFFF, such as an emoji, is two of these escapes.
		if next := position + 6; utf16.IsSurrogate(rune(code)) && next+6 <= len(source) && source[next:next+2] == `\u` {
			if low, err := strconv.ParseUint(source[next+2:next+6], 16, 32); err == nil {
				if pair := utf16.DecodeRune(rune(code), rune(low)); pair != utf8.RuneError {
					return string(pair), next + 6, nil
				}
			}
		}
		return string(rune(code)), position + 6, nil
	case 'x':
		if position+4 > len(source) {
			return "", 0, fmt.Errorf("expression has a short \\x escape")
		}
		code, err := strconv.ParseUint(source[position+2:position+4], 16, 32)
		if err != nil {
			return "", 0, fmt.Errorf("expression has an unreadable \\x escape")
		}
		return string(rune(code)), position + 4, nil
	default:
		// JavaScript drops the backslash for anything else: `'\d'` is `d`.
		_, size := utf8.DecodeRuneInString(source[position+1:])
		return source[position+1 : position+1+size], position + 1 + size, nil
	}
}

// scanTemplate reads a backtick literal and returns its literal parts and the
// source of each `${ … }` interpolation.
func scanTemplate(source string, position int) ([]string, []string, int, error) {
	texts := []string{}
	exprs := []string{}
	var builder strings.Builder
	index := position + 1
	for index < len(source) {
		char := source[index]
		switch char {
		case '`':
			texts = append(texts, builder.String())
			return texts, exprs, index + 1, nil
		case '\\':
			value, next, err := scanEscape(source, index)
			if err != nil {
				return nil, nil, 0, err
			}
			builder.WriteString(value)
			index = next
		case '$':
			if index+1 < len(source) && source[index+1] == '{' {
				texts = append(texts, builder.String())
				builder.Reset()
				body, next, err := scanInterpolation(source, index+2)
				if err != nil {
					return nil, nil, 0, err
				}
				exprs = append(exprs, body)
				index = next
				continue
			}
			builder.WriteByte(char)
			index++
		default:
			builder.WriteByte(char)
			index++
		}
	}
	return nil, nil, 0, fmt.Errorf("expression has an unterminated template literal")
}

// scanInterpolation reads the body of a `${ … }`, respecting nested strings,
// templates and braces so `${{a:{b:1}}}` and `${\`x${y}\`}` both work.
func scanInterpolation(source string, position int) (string, int, error) {
	depth := 1
	index := position
	var seen slashes
	for index < len(source) {
		switch source[index] {
		case '/':
			if last, skipped := seen.skip(source, position, index); skipped {
				index = last
			}
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return source[position:index], index + 1, nil
			}
		case '\'', '"':
			_, next, err := scanString(source, index, source[index])
			if err != nil {
				return "", 0, err
			}
			index = next
			continue
		case '`':
			_, _, next, err := scanTemplate(source, index)
			if err != nil {
				return "", 0, err
			}
			index = next
			continue
		}
		index++
	}
	return "", 0, fmt.Errorf("expression has an unclosed ${")
}

// ---- parser ----

type parser struct {
	source string
	tokens []token
	pos    int
	// templateDepth is how many template literals this body is nested in.
	templateDepth int
	// depth is how many expressions the one being parsed is nested in.
	depth int
	// names are the parameters and constants in scope here, the innermost last,
	// and blocks how many functions with statements are around it.
	names  []string
	blocks int
	// readsMatch is whether the text asks for what a match has beside its
	// entries: its groups, its index and its input.
	readsMatch bool
	// plainObject is one past the `{` of an object in its old form only (see
	// parseObject).
	plainObject int
	// iterators are those that nothing has read into a list yet (see iterable).
	iterators []iterable
}

// The bounds on an expression's shape. Reading one and working it out both
// recurse on it, and a Go stack overflow is fatal: nothing recovers from it.
// Real expressions come nowhere near them.
const (
	// maxExpressionBytes bounds a body, and with it what no counter sees: a
	// chain such as `a + a + …` or `$json.a.a…`, as deep as it is long. It is
	// checked before the body is looked at.
	maxExpressionBytes = 128 << 10
	// maxNesting bounds brackets, unary operators, conditionals and arrow
	// functions inside one another.
	maxNesting = 1000
)

// maxTemplateNesting bounds how deeply template literals nest inside one
// another's `${ … }`.
//
// Each placeholder is lexed again when it is parsed, so a template nested n
// deep costs n passes over the text inside it: quadratic in the length of a
// parameter, and an 80 KB one held a worker for forty seconds. A bound makes
// it linear. No workflow nests templates more than a few levels.
const maxTemplateNesting = 32

func parseExpression(body string) (node, error) {
	return parseNestedExpression(body, &parser{
		readsMatch: strings.Contains(body, "groups") || strings.Contains(body, "index") || strings.Contains(body, "input"),
	})
}

// parseNestedExpression parses a body that sits in the scope of another one.
func parseNestedExpression(body string, around *parser) (node, error) {
	templateDepth := around.templateDepth
	if len(body) > maxExpressionBytes {
		return nil, fmt.Errorf("expression is longer than %d KiB", maxExpressionBytes>>10)
	}
	if templateDepth > maxTemplateNesting {
		return nil, fmt.Errorf("expression nests template literals more than %d deep", maxTemplateNesting)
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("expression is empty")
	}
	tokens, err := lex(body)
	if err != nil {
		return nil, err
	}
	parser := &parser{
		source: body, tokens: tokens, templateDepth: templateDepth,
		names: around.names[:len(around.names):len(around.names)], blocks: around.blocks, readsMatch: around.readsMatch,
	}
	expression, err := parser.parseConditional()
	if err != nil {
		return nil, err
	}
	for templateDepth == 0 && parser.accept(";") {
		// One at the end of all changes nothing.
	}
	if parser.peek().kind != tokenEOF {
		if last := parser.tokens[max(parser.pos-1, 0)]; last.kind == tokenPunct && last.text == ";" {
			parser.pos--
		}
		return nil, parser.unexpected()
	}
	if len(parser.iterators) > 0 {
		return nil, parser.iterators[0].refusal()
	}
	return expression, nil
}

// unexpected is the error for a token that nothing can be made of.
func (p *parser) unexpected() error {
	next := p.peek()
	rest := strings.TrimSpace(p.source[next.pos:])
	switch {
	case next.kind == tokenEOF:
		return fmt.Errorf("expression ends where a value is expected")
	case next.kind == tokenPunct && next.text == "=":
		return fmt.Errorf("expression cannot assign: %q needs a value it does not have here", rest)
	case next.kind == tokenPunct && next.text == ";":
		return fmt.Errorf("expression cannot contain a statement separator ;")
	}
	return fmt.Errorf("expression contains unsupported syntax at %q", rest)
}

func (p *parser) peek() token { return p.tokens[p.pos] }

func (p *parser) at(text string) bool { return p.peek().kind == tokenPunct && p.peek().text == text }

func (p *parser) accept(text string) bool {
	if p.at(text) {
		p.pos++
		return true
	}
	return false
}

func (p *parser) expect(text string) error {
	if p.accept(text) {
		return nil
	}
	if p.peek().kind == tokenEOF {
		return fmt.Errorf("expression ends where %q is expected", text)
	}
	if p.at("=") || p.at(";") {
		return p.unexpected()
	}
	return fmt.Errorf("expression expected %q at %q", text, strings.TrimSpace(p.source[p.peek().pos:]))
}

// nested counts one level of nesting, until the function it returns is called.
func (p *parser) nested() (func(), error) {
	if p.depth >= maxNesting {
		return nil, fmt.Errorf("expression is nested more than %d levels deep", maxNesting)
	}
	p.depth++
	return func() { p.depth-- }, nil
}

func (p *parser) parseConditional() (node, error) {
	leave, err := p.nested()
	if err != nil {
		return nil, err
	}
	defer leave()
	test, err := p.parseNullish()
	if err != nil {
		return nil, err
	}
	if !p.accept("?") {
		return test, nil
	}
	then, err := p.parseConditional()
	if err != nil {
		return nil, err
	}
	if err := p.expect(":"); err != nil {
		return nil, err
	}
	otherwise, err := p.parseConditional()
	if err != nil {
		return nil, err
	}
	return conditionalNode{test: test, then: then, otherwise: otherwise}, nil
}

// parseBinary is the precedence climber every level above unary uses.
func (p *parser) parseBinary(next func() (node, error), operators ...string) (node, error) {
	left, err := next()
	if err != nil {
		return nil, err
	}
	for {
		matched := ""
		for _, operator := range operators {
			if p.at(operator) {
				matched = operator
				break
			}
		}
		if matched == "" {
			return left, nil
		}
		p.pos++
		right, err := next()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: matched, left: left, right: right}
	}
}

func (p *parser) parseNullish() (node, error) {
	return p.parseBinary(p.parseOr, "??")
}

func (p *parser) parseOr() (node, error) {
	return p.parseBinary(p.parseAnd, "||")
}

func (p *parser) parseAnd() (node, error) {
	return p.parseBinary(p.parseEquality, "&&")
}

func (p *parser) parseEquality() (node, error) {
	return p.parseBinary(p.parseRelational, "===", "!==", "==", "!=")
}

func (p *parser) parseRelational() (node, error) {
	return p.parseBinary(p.parseAdditive, "<=", ">=", "<", ">")
}

func (p *parser) parseAdditive() (node, error) {
	return p.parseBinary(p.parseMultiplicative, "+", "-")
}

func (p *parser) parseMultiplicative() (node, error) {
	return p.parseBinary(p.parseUnary, "*", "/", "%")
}

func (p *parser) parseUnary() (node, error) { return p.parseSigned("") }

// parseSigned reads a value with what stands before it, such as `-` or `!`. after is
// the one already read.
func (p *parser) parseSigned(after string) (node, error) {
	if p.at("!") || p.at("-") || p.at("+") {
		operator := p.peek().text
		p.pos++
		leave, err := p.nested()
		if err != nil {
			return nil, err
		}
		defer leave()
		operand, err := p.parseSigned(operator)
		if err != nil {
			return nil, err
		}
		return unaryNode{op: operator, operand: operand}, nil
	}
	if p.typeofAhead() {
		p.pos++
		leave, err := p.nested()
		if err != nil {
			return nil, err
		}
		defer leave()
		operand, err := p.parseSigned("typeof")
		if err != nil {
			return nil, err
		}
		return typeofNode{operand: operand}, nil
	}
	return p.parsePower(after)
}

// parsePower reads `2 ** 3`, which starts on the right: `2 ** 3 ** 2` is 2 ** 9.
//
// `-2 ** 2` is refused, as JavaScript does: whether it is 4 or -4 has to be said.
func (p *parser) parsePower(after string) (node, error) {
	base, err := p.parsePostfix()
	if err != nil || !p.accept("**") {
		return base, err
	}
	if after != "" {
		return nil, fmt.Errorf("expression has %s before a value with **: put brackets around the part that comes first", after)
	}
	leave, err := p.nested()
	if err != nil {
		return nil, err
	}
	defer leave()
	exponent, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	return binaryNode{op: "**", left: base, right: exponent}, nil
}

func (p *parser) parsePostfix() (node, error) {
	object, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case p.accept("."):
			name, err := p.parseMemberName()
			if err != nil {
				return nil, err
			}
			object = p.newMember(object, name, false)
		case p.accept("?."):
			if p.accept("(") {
				args, err := p.parseArguments()
				if err != nil {
					return nil, err
				}
				if object, err = p.newCall(object, args, true); err != nil {
					return nil, err
				}
				continue
			}
			if p.accept("[") {
				index, err := p.parseConditional()
				if err != nil {
					return nil, err
				}
				if err := p.expect("]"); err != nil {
					return nil, err
				}
				object = indexNode{object: object, index: index, optional: true}
				continue
			}
			name, err := p.parseMemberName()
			if err != nil {
				return nil, err
			}
			object = p.newMember(object, name, true)
		case p.accept("["):
			index, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			object = indexNode{object: object, index: index}
		case p.accept("("):
			args, err := p.parseArguments()
			if err != nil {
				return nil, err
			}
			if object, err = p.newCall(object, args, false); err != nil {
				return nil, err
			}
		default:
			return object, nil
		}
	}
}

// parseMemberName reads the property after `.`, which may be a reserved word:
// `$json.if`, `$json.for` and `$json.in` are ordinary keys on real payloads.
func (p *parser) parseMemberName() (string, error) {
	next := p.peek()
	if next.kind != tokenIdent && next.kind != tokenNumber {
		return "", fmt.Errorf("expression has an empty field name at %q", strings.TrimSpace(p.source[next.pos:]))
	}
	p.pos++
	return next.text, nil
}

func (p *parser) parseArguments() ([]node, error) {
	args := []node{}
	if p.accept(")") {
		return args, nil
	}
	for {
		if p.accept("...") {
			value, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			args = append(args, spreadNode{value: p.listOf(value)})
		} else {
			value, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			args = append(args, value)
		}
		if p.accept(")") {
			return args, nil
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
		if p.accept(")") {
			return args, nil
		}
	}
}

func (p *parser) parsePrimary() (node, error) {
	next := p.peek()
	switch next.kind {
	case tokenNumber:
		p.pos++
		return literalNode{value: next.number}, nil
	case tokenString:
		p.pos++
		return literalNode{value: next.text}, nil
	case tokenTemplate:
		p.pos++
		return p.templateExpression(next)
	case tokenIdent:
		if p.newAhead() {
			return p.parseNew()
		}
		if p.functionAhead() {
			return p.parseFunction()
		}
		return p.parseIdentifier()
	case tokenPattern:
		p.pos++
		return p.patternLiteral(next)
	}
	if p.accept("(") {
		if p.arrowAhead() {
			return p.parseArrow()
		}
		inner, err := p.parseConditional()
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		return inner, nil
	}
	if p.accept("[") {
		return p.parseList()
	}
	if p.accept("{") {
		return p.parseObject()
	}
	return nil, p.unexpected()
}

func (p *parser) templateExpression(next token) (node, error) {
	template := templateNode{texts: next.texts}
	p.templateDepth++
	defer func() { p.templateDepth-- }()
	for index, source := range next.exprs {
		expression, err := parseNestedExpression(source, p)
		if err != nil {
			return nil, fmt.Errorf("template placeholder %d: %w", index+1, err)
		}
		template.exprs = append(template.exprs, expression)
	}
	return template, nil
}

func (p *parser) parseIdentifier() (node, error) {
	next := p.peek()
	p.pos++
	switch next.text {
	case "true":
		return literalNode{value: true}, nil
	case "false":
		return literalNode{value: false}, nil
	case "null":
		return literalNode{value: nil}, nil
	case "undefined":
		return literalNode{value: Undefined}, nil
	}
	// A single arrow parameter: `t => t.json`.
	if p.at("=>") {
		p.pos++
		defer p.scope(next.text)()
		body, err := p.parseArrowBody(true)
		if err != nil {
			return nil, err
		}
		return arrowNode{params: []string{next.text}, body: body}, nil
	}
	if next.text == "$" {
		if !p.at("(") {
			return nil, fmt.Errorf("$ needs a node name: write $('Node Name')")
		}
		p.pos++
		args, err := p.parseArguments()
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, fmt.Errorf("$(…) takes one node name, got %d", len(args))
		}
		return nodeRefNode{name: args[0]}, nil
	}
	return identNode{name: next.text}, nil
}

// arrowAhead reports whether the `(` just consumed opens an arrow function's
// parameter list rather than a parenthesised expression.
//
// A parameter list has no parentheses in it, so the look-ahead reads only to the
// first one. Scanning to the matching `)` instead made every opening parenthesis
// read the whole rest of its group, which is quadratic in the nesting: a 200 KB
// parameter of nested parentheses held a worker for most of a minute.
func (p *parser) arrowAhead() bool {
	for index := p.pos; index < len(p.tokens); index++ {
		switch next := p.tokens[index]; next.kind {
		case tokenIdent, tokenNumber, tokenString:
		case tokenPunct:
			switch next.text {
			case ",", "{", "}", "[", "]", ":", "=", "...", "-", ".":
			case ")":
				return index+1 < len(p.tokens) && p.tokens[index+1].kind == tokenPunct && p.tokens[index+1].text == "=>"
			default:
				return false
			}
		default:
			return false
		}
	}
	return false
}

func (p *parser) parseArrow() (node, error) {
	params, patterns, err := p.parseParameters()
	if err != nil {
		return nil, err
	}
	if err := p.expect("=>"); err != nil {
		return nil, err
	}
	defer p.scope(namesIn(params, patterns)...)()
	body, err := p.parseArrowBody(patterns == nil)
	if err != nil {
		return nil, err
	}
	return newArrow(params, patterns, body), nil
}

// Unescape is the text of a quoted literal, given what stands between its
// quotes. It is false for one an expression could not read.
func Unescape(raw string) (string, bool) {
	var out strings.Builder
	for index := 0; index < len(raw); {
		if raw[index] != '\\' {
			out.WriteByte(raw[index])
			index++
			continue
		}
		value, next, err := scanEscape(raw, index)
		if err != nil {
			return "", false
		}
		out.WriteString(value)
		index = next
	}
	return out.String(), true
}
