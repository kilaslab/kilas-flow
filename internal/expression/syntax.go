package expression

import (
	"fmt"
	"slices"
	"strings"
)

// The parts of JavaScript's syntax past one plain value: spread and computed
// keys, `typeof`, `new`, parameters that are taken apart, and functions with
// statements. What each does when it runs is in statements.go.

// objectPartsNode is an object with an entry that a plain `key: value` is not.
type objectPartsNode struct{ parts []objectPart }

// objectPart is `key: value`, `[computed]: value`, or `...value`.
type objectPart struct {
	key      string
	computed node
	spread   bool
	value    node
}

// listPartsNode is a list with a `...value` in it.
type listPartsNode struct{ elements []node }

type typeofNode struct{ operand node }

// localNode is the function a call calls by a name of the expression's own.
type localNode struct{ name node }

// newDateNode is `new Date(…)`.
type newDateNode struct{ args []node }

// patternNode is a regular expression, `/a/g`, and newPatternNode one that is made
// of texts, `new RegExp('a', 'g')`. readsMatch is parser.readsMatch.
type (
	patternNode    struct{ pattern *pattern }
	newPatternNode struct {
		args       []node
		readsMatch bool
		// once is whether nothing but one match asks for it.
		once bool
	}
)

// setNode is the entries of `new Set(list)`, and arrayOfNode those of `Array(n)`.
type (
	setNode     struct{ values node }
	arrayOfNode struct{ length node }
)

// iterable is a value that JavaScript walks through and that is no list: it has
// no `.map`, and no `.length`. The language here has only lists, so one has to be
// read into a list where it is made: `[...new Set(tags)]`.
type iterable struct {
	list node
	id   int
	what string
}

func (it iterable) refusal() error {
	if it.what == matchAllText {
		return fmt.Errorf("matchAll(…) gives no list; make one of it where it stands: [...$json.text.matchAll(…)]")
	}
	return fmt.Errorf("%s is not a list; make one of it where it stands: [...%s]", it.what, it.what)
}

// iterates is an iterable of that list.
func (p *parser) iterates(list node, what string) node {
	it := iterable{list: list, id: p.pos, what: what}
	p.iterators = append(p.iterators, it)
	return it
}

// listOf is a node that is read into a list right here, with an iterable as the
// list of its entries.
func (p *parser) listOf(value node) node {
	it, ok := value.(iterable)
	if !ok {
		return value
	}
	p.iterators = slices.DeleteFunc(p.iterators, func(other iterable) bool { return other.id == it.id })
	return it.list
}

// maxNames is how many names of its own an expression may have in scope at a
// place. Each one it reads is looked for among them.
const maxNames = 1000

// checkNames refuses to have that many more names in scope.
func (p *parser) checkNames(more int) error {
	if len(p.names)+more > maxNames {
		return fmt.Errorf("expression has more than %d parameters and constants in one place", maxNames)
	}
	return nil
}

// scope puts names in scope until the function it returns is called.
func (p *parser) scope(names ...string) func() {
	before := len(p.names)
	p.names = append(p.names, names...)
	return func() { p.names = p.names[:before] }
}

func (p *parser) binds(name string) bool { return slices.Contains(p.names, name) }

// typeofAhead reports the operator, as against a name spelled the same, which
// a parameter may be.
func (p *parser) typeofAhead() bool {
	if next := p.peek(); next.kind != tokenIdent || next.text != "typeof" {
		return false
	}
	switch after := p.tokens[p.pos+1]; after.kind {
	case tokenIdent, tokenNumber, tokenString, tokenTemplate, tokenPattern:
		return true
	case tokenPunct:
		return after.text == "{" || after.text == "!" || strings.Contains("([-+", after.text) && !p.binds("typeof")
	}
	return false
}

func (p *parser) newAhead() bool {
	return p.peek().text == "new" && p.tokens[p.pos+1].kind == tokenIdent
}

// parseNew reads `new Name(…)`, for the few that there are.
func (p *parser) parseNew() (node, error) {
	p.pos++
	name := p.peek().text
	p.pos++
	args := []node{}
	if p.accept("(") {
		var err error
		if args, err = p.parseArguments(); err != nil {
			return nil, err
		}
	}
	if !p.binds(name) {
		switch name {
		case "Date":
			return newDateNode{args: args}, nil
		case "RegExp", "Array":
			return p.newCall(identNode{name: name}, args, false)
		case "Set":
			if len(args) > 1 {
				return nil, fixed(1).check("new Set", len(args))
			}
			if len(args) == 0 {
				return p.iterates(setNode{values: arrayNode{}}, "new Set()"), nil
			}
			return p.iterates(setNode{values: p.listOf(args[0])}, "new Set(…)"), nil
		}
	}
	return nil, fmt.Errorf("expression cannot make a new %s, only a new Date, RegExp, Set or Array", brief(name))
}

// freshLists are the calls whose list nothing else holds, so that changing it in
// place and making a changed copy of it are the same.
var freshLists = map[string]bool{
	"split": true, "map": true, "filter": true, "slice": true, "concat": true, "flat": true, "flatMap": true, "match": true,
	"keys": true, "values": true, "entries": true, "from": true, "sort": true, "reverse": true, "toSorted": true, "toReversed": true,
	"unique": true, "removeDuplicates": true, "fill": true, "compact": true, "chunk": true,
	"append": true, "union": true, "intersection": true, "difference": true, "pluck": true, "renameKeys": true,
}

func isFreshList(tree node) bool {
	switch typed := tree.(type) {
	case arrayNode, listPartsNode:
		return true
	case callNode:
		return freshLists[callName(typed.callee)]
	}
	return false
}

// newCall is a call, checked for what can be known of it before it runs.
func (p *parser) newCall(callee node, args []node, optional bool) (node, error) {
	if name, ok := callee.(identNode); ok {
		switch {
		case name.name == "RegExp" && !p.binds("RegExp"):
			if err := oneOrTwo.check("RegExp", len(args)); err != nil {
				return nil, err
			}
			return newPatternNode{args: args, readsMatch: p.readsMatch}, nil
		case p.binds(name.name) && !strings.HasPrefix(name.name, "$") && builtins[name.name].call == nil:
			return callNode{callee: localNode{name: name}, args: args, optional: optional}, nil
		case name.name == "Array" && len(args) < 2:
			if len(args) == 0 {
				return arrayNode{}, nil
			}
			return p.iterates(arrayOfNode{length: args[0]}, "Array(…)"), nil
		case name.name == "Array":
			return arrayNode{elements: args}, nil
		}
	}
	member, isMember := callee.(memberNode)
	if isMember {
		if it, ok := member.object.(iterable); ok {
			switch {
			case it.what == "Array(…)" && (member.name == "fill" || member.name == "join"):
				member.object = p.listOf(it)
			case it.what != "Array(…)" && it.what != matchAllText && member.name == "has" && len(args) == 1:
				member.object = p.listOf(it)
			}
			callee = member
		}
		if err := p.checkChange(member); err != nil {
			return nil, err
		}
		if member.name == "test" || member.name == "exec" {
			member.object = once(member.object)
			callee = member
		}
		if owner, ok := member.object.(identNode); ok && !p.binds(owner.name) {
			if namespace, ok := globals[owner.name].(namespaceValue); ok {
				if function, found := namespaceFuncs[namespace.name][member.name]; found {
					if err := function.bounds.check(member.name, len(args)); err != nil {
						return nil, err
					}
					return p.namespaceCall(callNode{callee: callee, args: args, optional: optional})
				}
				if _, found := methods[member.name]; found {
					// It says what it does not have when it is asked, not that a
					// method of the same name takes something else.
					return callNode{callee: callee, args: args, optional: optional}, nil
				}
			}
		}
	}
	if err := checkArity(callName(callee), args); err != nil {
		return nil, err
	}
	call := callNode{callee: callee, args: args, optional: optional}
	if isMember && member.name == "matchAll" {
		return p.iterates(call, matchAllText), nil
	}
	return call, nil
}

const matchAllText = "….matchAll(…)"

// namespaceCall is a call of a function such as Array.from.
func (p *parser) namespaceCall(call callNode) (node, error) {
	member, _ := call.callee.(memberNode)
	owner, _ := member.object.(identNode)
	if len(call.args) == 0 {
		return call, nil
	}
	switch owner.name + "." + member.name {
	case "Array.from":
		call.args[0] = p.listOf(call.args[0])
	case "Object.assign":
		switch call.args[0].(type) {
		case objectNode, objectPartsNode:
		default:
			return nil, fmt.Errorf("Object.assign() changes its first object, and nothing here can: begin with a new one, Object.assign({}, …)")
		}
	}
	return call, nil
}

// checkChange refuses a call that changes its list in JavaScript, where that
// could show. Nothing here changes a list: such a method answers with a new one.
func (p *parser) checkChange(call memberNode) error {
	switch call.name {
	case "pop", "shift":
		if !isFreshList(call.object) {
			return fmt.Errorf("%s() changes the list it is called on, and nothing here can: read the entry with .at(%s)", call.name, map[string]string{"pop": "-1", "shift": "0"}[call.name])
		}
	case "fill":
		if !isFreshList(call.object) {
			if _, ok := call.object.(arrayOfNode); !ok {
				return fmt.Errorf("fill() changes the list it is called on, and nothing here can: use map()")
			}
		}
	case "has":
		if _, isSet := call.object.(setNode); !isSet {
			return fmt.Errorf("has() asks a set, as in new Set(list).has(value); ask a list with includes()")
		}
	case "sort", "reverse":
		// A function with statements can read the list again afterwards.
		if p.blocks > 0 && !isFreshList(call.object) {
			return fmt.Errorf("%s() changes the list it is called on, and nothing here can: use a copy, [...list].%s(…)", call.name, call.name)
		}
	}
	return nil
}

func (p *parser) newMember(object node, name string, optional bool) node {
	if it, ok := object.(iterable); ok && name == "size" && it.what != "Array(…)" && it.what != matchAllText {
		return memberNode{object: p.listOf(it), name: "length", optional: optional}
	}
	return memberNode{object: object, name: name, optional: optional}
}

// parseList reads a list after its `[`.
func (p *parser) parseList() (node, error) {
	elements, spreads := []node{}, false
	for !p.accept("]") {
		spread := p.accept("...")
		element, err := p.parseConditional()
		if err != nil {
			return nil, err
		}
		if spread {
			element, spreads = spreadNode{value: p.listOf(element)}, true
		}
		elements = append(elements, element)
		if p.accept("]") {
			break
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
	}
	if spreads {
		return listPartsNode{elements: elements}, nil
	}
	return arrayNode{elements: elements}, nil
}

// parseObject reads an object after its `{`.
func (p *parser) parseObject() (node, error) {
	// `x => {a: 1}` has always been a function that answers with an object here,
	// where JavaScript has a function with a statement. It stays one in its old
	// form only.
	plain := p.plainObject == p.pos
	var parts []objectPart
	simple := true
	for !p.accept("}") {
		part := objectPart{}
		key := p.peek()
		unreadable := func() error {
			return fmt.Errorf("expression has an unreadable object key at %q", strings.TrimSpace(p.source[key.pos:]))
		}
		switch {
		case key.kind == tokenIdent, key.kind == tokenString:
			part.key = key.text
			p.pos++
		case key.kind == tokenNumber:
			part.key = jsNumber(key.number)
			p.pos++
		case plain:
			return nil, unreadable()
		case p.accept("..."):
			part.spread = true
		case p.accept("["):
			computed, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			if err := p.expect("]"); err != nil {
				return nil, err
			}
			part.computed = computed
		default:
			return nil, unreadable()
		}
		if !plain && key.kind == tokenIdent && (p.at(",") || p.at("}")) {
			// `{ name }`
			p.pos--
			value, err := p.parseIdentifier()
			if err != nil {
				return nil, err
			}
			part.value = value
		} else {
			if !part.spread {
				if err := p.expect(":"); err != nil {
					return nil, err
				}
			}
			value, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			if part.value = value; part.spread {
				if it, ok := value.(iterable); ok {
					return nil, it.refusal()
				}
			}
		}
		simple = simple && !part.spread && part.computed == nil
		parts = append(parts, part)
		if p.accept("}") {
			break
		}
		if err := p.expect(","); err != nil {
			return nil, err
		}
	}
	if !simple {
		return objectPartsNode{parts: parts}, nil
	}
	object := objectNode{keys: make([]string, len(parts)), values: make([]node, len(parts))}
	for index, part := range parts {
		object.keys[index], object.values[index] = part.key, part.value
	}
	return object, nil
}

// binding is a name that a value is given, or a list or an object of them that
// takes it apart: `[key, value]`, `{ json: { name = 'nobody' }, ...rest }`.
type binding struct {
	name string
	// fields are those of an object, each with the key it reads, and entries
	// those of a list. An entry may be nil: `[, second]`.
	fields  []fieldBinding
	entries []*binding
	object  bool
	// rest is what gets all that is left.
	rest *binding
	// fallback is the value for one that is undefined, or nil.
	fallback node
}

type fieldBinding struct {
	key string
	to  *binding
}

// names are all that a binding gives a value, in the order it does.
func (b *binding) names(found []string) []string {
	if b == nil {
		return found
	}
	if b.name != "" {
		found = append(found, b.name)
	}
	for _, field := range b.fields {
		found = field.to.names(found)
	}
	for _, entry := range b.entries {
		found = entry.names(found)
	}
	return b.rest.names(found)
}

// walk calls visit for every value written in the binding.
func (b *binding) walk(visit func(node)) {
	if b == nil {
		return
	}
	if b.fallback != nil {
		visit(b.fallback)
	}
	for _, field := range b.fields {
		field.to.walk(visit)
	}
	for _, entry := range b.entries {
		entry.walk(visit)
	}
	b.rest.walk(visit)
}

func (p *parser) parseBinding() (*binding, error) {
	leave, err := p.nested()
	if err != nil {
		return nil, err
	}
	defer leave()
	made := &binding{}
	switch {
	case p.peek().kind == tokenIdent:
		made.name = p.peek().text
		p.pos++
	case p.accept("{"):
		made.object = true
		for !p.accept("}") {
			if p.accept("...") {
				if made.rest, err = p.parseRest("}"); err != nil {
					return nil, err
				}
				break
			}
			key := p.peek()
			field := fieldBinding{key: key.text}
			switch key.kind {
			case tokenIdent, tokenString:
			case tokenNumber:
				field.key = jsNumber(key.number)
			default:
				return nil, p.unexpected()
			}
			p.pos++
			if p.accept(":") {
				if field.to, err = p.parseBinding(); err != nil {
					return nil, err
				}
			} else {
				if key.kind != tokenIdent {
					return nil, p.expect(":")
				}
				field.to = &binding{name: key.text}
				if err := p.parseFallback(field.to); err != nil {
					return nil, err
				}
			}
			made.fields = append(made.fields, field)
			if p.accept("}") {
				break
			}
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
	case p.accept("["):
		for !p.accept("]") {
			if p.accept(",") {
				made.entries = append(made.entries, nil)
				continue
			}
			if p.accept("...") {
				if made.rest, err = p.parseRest("]"); err != nil {
					return nil, err
				}
				break
			}
			entry, err := p.parseBinding()
			if err != nil {
				return nil, err
			}
			made.entries = append(made.entries, entry)
			if p.accept("]") {
				break
			}
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("expression arrow function parameters must be names, got %q", strings.TrimSpace(p.source[p.peek().pos:]))
	}
	return made, p.parseFallback(made)
}

func (p *parser) parseRest(end string) (*binding, error) {
	name := p.peek()
	if name.kind != tokenIdent {
		return nil, p.unexpected()
	}
	p.pos++
	return &binding{name: name.text}, p.expect(end)
}

func (p *parser) parseFallback(of *binding) (err error) {
	if p.accept("=") {
		of.fallback, err = p.parseConditional()
	}
	return err
}

// parseParameters reads the parameters of a function after its `(`. patterns has
// one for each parameter that is not a plain name, and is nil without any.
func (p *parser) parseParameters() (params []string, patterns []*binding, err error) {
	params = []string{}
	count := 0
	for !p.accept(")") {
		if p.at("...") {
			return nil, nil, fmt.Errorf("expression arrow function parameters must be names, got %q", strings.TrimSpace(p.source[p.peek().pos:]))
		}
		param, err := p.parseBinding()
		if err != nil {
			return nil, nil, err
		}
		count += len(param.names(nil))
		if err := p.checkNames(count); err != nil {
			return nil, nil, err
		}
		if param.name == "" || param.fallback != nil {
			if patterns == nil {
				patterns = make([]*binding, 0, 1)
			}
			for len(patterns) < len(params) {
				patterns = append(patterns, nil)
			}
			patterns = append(patterns, param)
			// No expression can spell this name.
			param = &binding{}
		}
		params = append(params, param.name)
		if p.accept(")") {
			break
		}
		if err := p.expect(","); err != nil {
			return nil, nil, err
		}
	}
	return params, patterns, nil
}

func namesIn(params []string, patterns []*binding) []string {
	names := slices.Clone(params)
	for _, pattern := range patterns {
		names = pattern.names(names)
	}
	return names
}

// apartNode is the body of a function whose parameters are taken apart first.
type apartNode struct {
	patterns []*binding
	names    []string
	body     node
}

func newArrow(params []string, patterns []*binding, body node) node {
	if patterns != nil {
		body = apartNode{patterns: patterns, names: namesIn(nil, patterns), body: body}
	}
	return arrowNode{params: params, body: body}
}

// parseArrowBody reads what stands after a `=>`. names is whether the parameters
// are plain names, as they all were when `x => {a: 1}` became an object.
func (p *parser) parseArrowBody(names bool) (node, error) {
	if !p.at("{") {
		return p.parseConditional()
	}
	key, after := p.tokens[p.pos+1], p.tokens[min(p.pos+2, len(p.tokens)-1)]
	if !names {
		// One of today is read as JavaScript has it.
	} else if key.kind == tokenPunct && key.text == "}" ||
		(key.kind == tokenIdent || key.kind == tokenString || key.kind == tokenNumber) && after.kind == tokenPunct && after.text == ":" {
		p.plainObject = p.pos + 1
		return p.parseConditional()
	}
	p.pos++
	p.blocks++
	defer func() { p.blocks-- }()
	return p.parseBlock()
}

func (p *parser) functionAhead() bool {
	if p.peek().text != "function" {
		return false
	}
	after := p.tokens[p.pos+1]
	return after.kind == tokenIdent || after.kind == tokenPunct && after.text == "("
}

// parseFunction reads `function (a, b) { … }`, which is an arrow function here:
// it has no `this`, and cannot call itself by its name.
func (p *parser) parseFunction() (node, error) {
	p.pos++
	if p.peek().kind == tokenIdent {
		p.pos++
	}
	if err := p.expect("("); err != nil {
		return nil, err
	}
	params, patterns, err := p.parseParameters()
	if err != nil {
		return nil, err
	}
	defer p.scope(namesIn(params, patterns)...)()
	if err := p.expect("{"); err != nil {
		return nil, err
	}
	p.blocks++
	defer func() { p.blocks-- }()
	body, err := p.parseBlock()
	if err != nil {
		return nil, err
	}
	return newArrow(params, patterns, body), nil
}

// ---- statements ----

// blockNode is the statements between two braces, and the names they give.
type blockNode struct {
	statements []node
	names      []string
}

type declareNode struct {
	to    *binding
	value node
}

type returnNode struct{ value node }

type ifNode struct{ test, then, otherwise node }

// changeNode is a statement that is a call: a date that is set.
type changeNode struct{ call node }

func (p *parser) parseBlock() (node, error) {
	leave, err := p.nested()
	if err != nil {
		return nil, err
	}
	defer leave()
	defer p.scope()()
	block := &blockNode{}
	for !p.accept("}") {
		if p.peek().kind == tokenEOF {
			return nil, p.expect("}")
		}
		statements, err := p.parseStatement()
		if err != nil {
			return nil, err
		}
		for _, statement := range statements {
			if declared, ok := statement.(declareNode); ok {
				for _, name := range declared.to.names(nil) {
					if slices.Contains(block.names, name) {
						return nil, fmt.Errorf("expression declares %s twice", brief(name))
					}
					block.names = append(block.names, name)
				}
			}
			block.statements = append(block.statements, statement)
		}
	}
	return block, nil
}

// refusedStatements begin what a function here cannot have. Without loops and
// changing names every function ends.
var refusedStatements = map[string]bool{
	"for": true, "while": true, "do": true, "switch": true, "try": true, "throw": true, "function": true, "class": true, "break": true, "continue": true,
}

func (p *parser) parseStatement() ([]node, error) {
	leave, err := p.nested()
	if err != nil {
		return nil, err
	}
	defer leave()
	if p.accept(";") {
		return nil, nil
	}
	if p.accept("{") {
		block, err := p.parseBlock()
		return []node{block}, err
	}
	word, after := p.peek(), p.tokens[p.pos+min(1, len(p.tokens)-1-p.pos)]
	if word.kind == tokenIdent {
		switch {
		case word.text == "return":
			p.pos++
			if p.at(";") || p.at("}") || p.peek().newline {
				return []node{returnNode{value: literalNode{value: Undefined}}}, p.endStatement()
			}
			value, err := p.parseConditional()
			if err != nil {
				return nil, err
			}
			return []node{returnNode{value: value}}, p.endStatement()
		case word.text == "if" && after.text == "(":
			return p.parseIf()
		case word.text == "const" || word.text == "let" || word.text == "var":
			if after.kind == tokenIdent || after.text == "{" || after.text == "[" {
				return p.parseDeclaration(word.text)
			}
		case refusedStatements[word.text] && (after.kind == tokenIdent || after.text == "(" || after.text == "{" || after.text == ";" || after.text == "*"):
			return nil, fmt.Errorf("expression cannot have a %s: a function here has const, let, if and return", word.text)
		}
	}
	value, err := p.parseConditional()
	if err != nil {
		return nil, err
	}
	if p.at("=") {
		return nil, p.unexpected()
	}
	if call, ok := value.(callNode); ok && dateSetters[callName(call.callee)] {
		return []node{changeNode{call: value}}, p.endStatement()
	}
	return nil, fmt.Errorf("expression has a statement that does nothing at %q: a function here changes nothing, so give the value a name with const, or return it", strings.TrimSpace(p.source[word.pos:]))
}

// endStatement reads the end of a statement: a `;`, the end of the block or a
// line that ends where nothing goes on.
func (p *parser) endStatement() error {
	if p.accept(";") || p.at("}") || p.peek().newline && !p.at("=") {
		return nil
	}
	return p.unexpected()
}

func (p *parser) parseIf() ([]node, error) {
	p.pos += 2
	test, err := p.parseConditional()
	if err != nil {
		return nil, err
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	branch := func() (node, error) {
		statements, err := p.parseStatement()
		if err != nil || len(statements) == 0 {
			return nil, err
		}
		if _, declares := statements[0].(declareNode); declares {
			return nil, fmt.Errorf("expression declares a name that only an if could read; put braces around it")
		}
		return statements[0], nil
	}
	made := ifNode{test: test}
	if made.then, err = branch(); err != nil {
		return nil, err
	}
	if next := p.peek(); next.kind == tokenIdent && next.text == "else" {
		p.pos++
		if made.otherwise, err = branch(); err != nil {
			return nil, err
		}
	}
	return []node{made}, nil
}

// notNames are the words that are read as something else where a name stands.
var notNames = map[string]bool{"true": true, "false": true, "null": true, "undefined": true, "typeof": true, "new": true, "return": true, "": true}

func (p *parser) parseDeclaration(word string) ([]node, error) {
	p.pos++
	var made []node
	for {
		to, err := p.parseBinding()
		if err != nil {
			return nil, err
		}
		declared := declareNode{to: to, value: literalNode{value: Undefined}}
		if to.fallback != nil {
			// What reads as a default is the value: `const a = 1`.
			declared.value, to.fallback = to.fallback, nil
			if it, ok := declared.value.(iterable); ok {
				return nil, it.refusal()
			}
		} else if word == "const" || to.name == "" {
			return nil, fmt.Errorf("expression declares %s without a value", brief(word))
		}
		names := to.names(nil)
		if err := p.checkNames(len(names)); err != nil {
			return nil, err
		}
		for _, name := range names {
			if notNames[name] {
				return nil, fmt.Errorf("expression cannot give a value the name %s", brief(name))
			}
			// Popped with the block's scope.
			p.names = append(p.names, name)
		}
		made = append(made, declared)
		if p.accept(",") {
			continue
		}
		return made, p.endStatement()
	}
}
