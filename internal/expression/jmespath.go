package expression

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// $jmespath(data, 'people[?age > `20`].name'), written from the specification at
// jmespath.org. This half reads a query, and jmesrun.go runs it.

const (
	// maxQuery is how long a query may be, and maxQueryDepth how deep its
	// brackets may stand in each other. Both take stack.
	maxQuery      = 10_000
	maxQueryDepth = 200
)

type queryKind int

const (
	queryCurrent queryKind = iota
	queryField
	queryIndex
	querySlice
	// queryChain is the right side asked of what the left one answers, and
	// queryPipe the same after a projection has ended.
	queryChain
	queryPipe
	// The projections ask the right side of every entry, and leave out null.
	queryList
	queryValues
	queryFilter
	queryFlatten
	queryOr
	queryAnd
	queryNot
	queryCompare
	queryLiteral
	queryMany
	queryObject
	queryCall
	// queryRef is &name, which a function asks of each entry by itself.
	queryRef
)

// queryNode is one part of a query. What it does not use is empty.
type queryNode struct {
	kind        queryKind
	name        string
	left, right *queryNode
	// condition is a filter's.
	condition *queryNode
	// parts are the entries of a list or an object, or the arguments of a call.
	parts []*queryNode
	names []string
	value any
	index int
	// slice is where a slice begins and ends, and its step.
	slice [3]*int
}

type queryToken struct {
	kind  string
	text  string
	value any
	at    int
}

// queryPowers is how strongly each operator binds the two sides of it.
var queryPowers = map[string]int{"|": 1, "||": 2, "&&": 3, "==": 5, "!=": 5, "<": 5, "<=": 5, ">": 5, ">=": 5, "[]": 9, "*": 20, "[?": 21, ".": 40, "!": 45, "{": 50, "[": 55, "(": 60}

// endsProjection is the power below which an operator is asked of a projection as
// a whole, and not of each entry.
const endsProjection = 10

func readQueryTokens(source string) ([]queryToken, error) {
	var tokens []queryToken
	for at := 0; at < len(source); {
		char := source[at]
		token := queryToken{at: at}
		end := at + 1
		switch {
		case char == ' ' || char == '\t' || char == '\n' || char == '\r':
			at++
			continue
		case char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z':
			for end < len(source) && (source[end] == '_' || isUnreservedByte(source[end], "")) {
				end++
			}
			token.kind, token.text = "name", source[at:end]
		case char == '-' || char >= '0' && char <= '9':
			for end < len(source) && source[end] >= '0' && source[end] <= '9' {
				end++
			}
			number, err := strconv.Atoi(source[at:end])
			if err != nil {
				return nil, queryError(source, at, "an unreadable number")
			}
			token.kind, token.value = "number", number
		case char == '\'' || char == '"' || char == '`':
			for end < len(source) && source[end] != char {
				if source[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(source) {
				return nil, queryError(source, at, "a text that is not closed")
			}
			inside := source[at+1 : end]
			end++
			switch char {
			case '\'':
				token.kind, token.value = "literal", strings.ReplaceAll(inside, `\'`, `'`)
			case '"':
				var name string
				if err := json.Unmarshal([]byte(source[at:end]), &name); err != nil {
					return nil, queryError(source, at, "an unreadable name")
				}
				token.kind, token.text = "quoted", name
			default:
				inside = strings.TrimSpace(strings.ReplaceAll(inside, "\\`", "`"))
				value, err := decodeJSON(inside)
				if err != nil {
					// The older way to write a text.
					if value, err = decodeJSON(`"` + inside + `"`); err != nil {
						return nil, queryError(source, at, "a literal that is no JSON")
					}
				}
				token.kind, token.value = "literal", value
			}
		default:
			token.kind = source[at:end]
			if two := source[at:min(at+2, len(source))]; slices.Contains([]string{"||", "&&", "==", "!=", "<=", ">=", "[]", "[?"}, two) {
				token.kind, end = two, at+2
			} else if strings.IndexByte("|<>!.*[](){},:@&", char) < 0 {
				_, size := utf8.DecodeRuneInString(source[at:])
				return nil, queryError(source, at, "the character "+strconv.Quote(source[at:at+size]))
			}
		}
		tokens = append(tokens, token)
		at = end
	}
	return append(tokens, queryToken{kind: "", at: len(source)}), nil
}

func queryError(source string, at int, what string) error {
	return fmt.Errorf("$jmespath() cannot read %q: there is %s at position %d", brief(source), what, at)
}

type queryParser struct {
	source string
	tokens []queryToken
	next   int
	depth  int
}

func parseQuery(source string) (*queryNode, error) {
	if len(source) > maxQuery {
		return nil, fmt.Errorf("$jmespath(): the query is longer than %d bytes", maxQuery)
	}
	tokens, err := readQueryTokens(source)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 1 {
		return nil, fmt.Errorf("$jmespath() needs a query")
	}
	parser := &queryParser{source: source, tokens: tokens}
	tree, err := parser.expression(0)
	if err != nil {
		return nil, err
	}
	if parser.peek().kind != "" {
		return nil, parser.unexpected()
	}
	return tree, nil
}

func (p *queryParser) peek() queryToken { return p.tokens[p.next] }

func (p *queryParser) take() queryToken {
	token := p.tokens[p.next]
	if token.kind != "" {
		p.next++
	}
	return token
}

func (p *queryParser) accept(kind string) bool {
	if p.peek().kind != kind {
		return false
	}
	p.take()
	return true
}

func (p *queryParser) expect(kind string) error {
	if !p.accept(kind) {
		return p.unexpected()
	}
	return nil
}

func (p *queryParser) unexpected() error {
	token := p.peek()
	if token.kind == "" {
		return queryError(p.source, token.at, "nothing more")
	}
	return queryError(p.source, token.at, "an unexpected "+strconv.Quote(p.source[token.at:p.tokens[p.next+1].at]))
}

// expression reads as far as operators bind more strongly than power.
func (p *queryParser) expression(power int) (*queryNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxQueryDepth {
		return nil, fmt.Errorf("$jmespath(): the query is nested more than %d levels deep", maxQueryDepth)
	}
	left, err := p.begin()
	for err == nil && queryPowers[p.peek().kind] > power {
		left, err = p.follow(left)
	}
	return left, err
}

// begin reads what an expression starts with.
func (p *queryParser) begin() (*queryNode, error) {
	token := p.peek()
	current := &queryNode{kind: queryCurrent}
	switch token.kind {
	case "literal":
		p.take()
		return &queryNode{kind: queryLiteral, value: token.value}, nil
	case "name", "quoted":
		p.take()
		if p.peek().kind == "(" && token.kind == "name" {
			return p.call(token.text)
		}
		return &queryNode{kind: queryField, name: token.text}, nil
	case "@":
		p.take()
		return current, nil
	case "!":
		p.take()
		of, err := p.expression(queryPowers["!"])
		return &queryNode{kind: queryNot, left: of}, err
	case "&":
		p.take()
		of, err := p.expression(0)
		return &queryNode{kind: queryRef, left: of}, err
	case "(":
		p.take()
		inside, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		// A projection ends with the parenthesis.
		return &queryNode{kind: queryPipe, left: inside, right: current}, p.expect(")")
	case "*":
		p.take()
		return p.project(&queryNode{kind: queryValues, left: current}, queryPowers["*"])
	case "[]", "[?":
		return p.follow(current)
	case "{":
		p.take()
		return p.object()
	case "[":
		return p.bracket(current, true)
	}
	return nil, p.unexpected()
}

// follow reads an operator and what comes after it.
func (p *queryParser) follow(left *queryNode) (*queryNode, error) {
	token := p.peek()
	power := queryPowers[token.kind]
	binary := func(kind queryKind) (*queryNode, error) {
		p.take()
		right, err := p.expression(power)
		return &queryNode{kind: kind, name: token.kind, left: left, right: right}, err
	}
	switch token.kind {
	case ".":
		p.take()
		if p.accept("*") {
			return p.project(&queryNode{kind: queryValues, left: left}, queryPowers["*"])
		}
		right, err := p.afterDot(power)
		return &queryNode{kind: queryChain, left: left, right: right}, err
	case "|":
		return binary(queryPipe)
	case "||":
		return binary(queryOr)
	case "&&":
		return binary(queryAnd)
	case "==", "!=", "<", "<=", ">", ">=":
		return binary(queryCompare)
	case "[]":
		p.take()
		return p.project(&queryNode{kind: queryFlatten, left: left}, power)
	case "[?":
		p.take()
		condition, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		if err := p.expect("]"); err != nil {
			return nil, err
		}
		return p.project(&queryNode{kind: queryFilter, left: left, condition: condition}, power)
	case "[":
		return p.bracket(left, false)
	}
	return nil, p.unexpected()
}

// afterDot reads what may stand behind a dot: a name, a call, a list or an object.
func (p *queryParser) afterDot(power int) (*queryNode, error) {
	switch p.peek().kind {
	case "name", "quoted":
		return p.expression(power)
	case "[":
		p.take()
		return p.many()
	case "{":
		p.take()
		return p.object()
	}
	return nil, p.unexpected()
}

// project reads what a projection asks of every entry.
func (p *queryParser) project(projection *queryNode, power int) (*queryNode, error) {
	var err error
	switch token := p.peek(); {
	case queryPowers[token.kind] < endsProjection:
		projection.right = &queryNode{kind: queryCurrent}
	case token.kind == "[" || token.kind == "[?":
		projection.right, err = p.ofEach(power)
	case token.kind == ".":
		p.take()
		if p.peek().kind == "*" {
			projection.right, err = p.expression(power)
		} else {
			projection.right, err = p.afterDot(power)
			for err == nil && queryPowers[p.peek().kind] > power {
				projection.right, err = p.follow(projection.right)
			}
		}
	default:
		return nil, p.unexpected()
	}
	return projection, err
}

// ofEach reads the brackets that follow a projection, of each entry.
func (p *queryParser) ofEach(power int) (*queryNode, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxQueryDepth {
		return nil, fmt.Errorf("$jmespath(): the query is nested more than %d levels deep", maxQueryDepth)
	}
	left, err := p.follow(&queryNode{kind: queryCurrent})
	for err == nil && queryPowers[p.peek().kind] > power {
		left, err = p.follow(left)
	}
	return left, err
}

// bracket reads [0], [1:3], [*], and where a value may begin a list [a, b].
func (p *queryParser) bracket(left *queryNode, begins bool) (*queryNode, error) {
	p.take()
	token := p.peek()
	switch {
	case token.kind == "number" && p.tokens[p.next+1].kind == "]":
		p.take()
		p.take()
		index, _ := token.value.(int)
		return &queryNode{kind: queryChain, left: left, right: &queryNode{kind: queryIndex, index: index}}, nil
	case token.kind == "number" || token.kind == ":":
		part := &queryNode{kind: querySlice}
		for at := 0; !p.accept("]"); {
			switch next := p.peek(); {
			case next.kind == ":" && at < 2:
				at++
			case next.kind == "number" && part.slice[at] == nil:
				value, _ := next.value.(int)
				part.slice[at] = &value
			default:
				return nil, p.unexpected()
			}
			p.take()
		}
		return p.project(&queryNode{kind: queryList, left: &queryNode{kind: queryChain, left: left, right: part}}, queryPowers["*"])
	case token.kind == "*" && p.tokens[p.next+1].kind == "]":
		p.take()
		p.take()
		return p.project(&queryNode{kind: queryList, left: left}, queryPowers["*"])
	case begins:
		return p.many()
	}
	return nil, p.unexpected()
}

// many reads the rest of [a, b].
func (p *queryParser) many() (*queryNode, error) {
	list := &queryNode{kind: queryMany}
	for {
		part, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		list.parts = append(list.parts, part)
		if p.accept("]") {
			return list, nil
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
	}
}

// object reads the rest of { x: a, y: b }.
func (p *queryParser) object() (*queryNode, error) {
	object := &queryNode{kind: queryObject}
	for {
		name := p.peek()
		if name.kind != "name" && name.kind != "quoted" {
			return nil, p.unexpected()
		}
		p.take()
		if err := p.expect(":"); err != nil {
			return nil, err
		}
		part, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		object.names, object.parts = append(object.names, name.text), append(object.parts, part)
		if p.accept("}") {
			return object, nil
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
	}
}

// call reads the arguments of a function.
func (p *queryParser) call(name string) (*queryNode, error) {
	function, known := queryFunctions[name]
	if !known {
		return nil, fmt.Errorf("$jmespath() has no function %s()", brief(name))
	}
	p.take()
	call := &queryNode{kind: queryCall, name: name}
	for !p.accept(")") {
		if len(call.parts) > 0 {
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
		part, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		call.parts = append(call.parts, part)
	}
	if err := function.bounds.check(name, len(call.parts)); err != nil {
		return nil, fmt.Errorf("$jmespath(): %w", err)
	}
	return call, nil
}
