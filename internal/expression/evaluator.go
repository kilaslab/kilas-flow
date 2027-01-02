package expression

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/jsmath"
)

// This file is the back half of the evaluator: it gives the syntax tree
// JavaScript's semantics.
//
// The point of matching JavaScript here rather than inventing something
// reasonable is that these bodies are JavaScript in every workflow that was
// written for n8n. `'a' + 1` is 'a1', `undefined` is falsy, `""` is falsy but
// `[]` is not, `??` looks past null and undefined but not past 0, and a
// comparison with `undefined` is false rather than an error. A workflow author
// who has to remember which of those this product does differently will get it
// wrong, silently.

// evaluator walks a parsed expression. It carries the runtime context, the
// parameters of the arrow functions around this point, and what the expression
// has used so far (see limits.go).
type evaluator struct {
	ctx  *Context
	vars *scope
	// steps counts what this evaluation has run, against maxEvaluationSteps.
	steps int
	// live is the memory of what it made and still holds, against
	// maxEvaluationMemory.
	live int
	// lookAt is the step at which to look at the clock again, and allowed what
	// it may hold before it asks for more. placed is whether it holds one of the
	// places for those that hold much (see share.go).
	lookAt, allowed int
	placed          bool
	// depth is how many nodes of the tree are waiting for the one being run.
	depth int
	// madeText is whether it made a text that a part of could keep (see part).
	madeText bool
	// kept is what a function that runs for every entry of a list would
	// otherwise make for each of them. Few expressions have any.
	kept *keptWork
}

// keptWork is work an evaluation does once.
type keptWork struct {
	// nodes is what `$('Name')` answered inside a function, and allNodes what
	// `$node` did.
	nodes    map[string]any
	allNodes any
	// pattern is the last one match() was given, compiled.
	pattern matchPattern
	// made is the last regular expression that was made of texts, and madeOnce
	// whether for one match only. matched is the last one that was matched, and
	// compiled what became of it.
	made, matched *pattern
	madeOnce      bool
	compiled      compiledPattern
	// query is the last one of $jmespath, read from queryText.
	query     *queryNode
	queryText string
	// grown is the last long text that was added to (see grow).
	grown []byte
}

func (e *evaluator) keep() *keptWork {
	if e.kept == nil {
		e.kept = &keptWork{}
	}
	return e.kept
}

// shareLists gives a context without Lists some, so that a function that reads a
// list for every entry of another one makes it once.
func (e *evaluator) shareLists() {
	if e.ctx.Lists == nil {
		e.ctx.Lists = &Lists{}
	}
}

// scope is the arguments of one call of an arrow function, inside the scope the
// function was written in.
type scope struct {
	parent *scope
	params []string
	args   []any
	// origins is what a tracer knows of the names, and "" of those that are not there.
	origins map[string]origin
}

// find is the value a name has here. The last of two parameters with one name
// counts, as in JavaScript.
func (here *scope) find(name string) (value any, looked int, found bool) {
	for ; here != nil; here = here.parent {
		for index := len(here.params) - 1; index >= 0; index-- {
			looked++
			if here.params[index] != name {
				continue
			}
			if index < len(here.args) {
				return here.args[index], looked, true
			}
			return Undefined, looked, true
		}
	}
	return nil, looked, false
}

// closure is an arrow function with the scope it was written in, or one of the
// language's own functions handed over by name (see namedCallback).
type closure struct {
	params  []string
	body    node
	scope   *scope
	builtin *builtinFunc
	// refusal is why the function named cannot be handed over. It is an error
	// once a list method calls for it: `$json.rows?.map(…)` without rows does not.
	refusal error
}

// evaluation is what the expressions of one template share: a context of their
// own, and the evaluator, which works them out one after the other.
type evaluation struct {
	ctx    Context
	engine evaluator
	// room is set once it borrowed.
	room *room
}

// newEvaluation stops the clock, so that `$now` is one moment in all of them.
func newEvaluation(ctx *Context) *evaluation {
	all := &evaluation{ctx: *ctx}
	all.ctx.stopClock()
	all.ctx.all = all
	return all
}

// value parses and runs one `{{ … }}` body and answers with its value.
func (all *evaluation) value(body string) (any, error) {
	value, err := all.run(body, 0)
	if err != nil {
		return nil, err
	}
	if all.engine.live > 0 {
		// Only what the expression made can be larger than what it was given.
		if err := all.engine.checkResult(value); err != nil {
			return nil, err
		}
		if err := all.kept(all.engine.live); err != nil {
			return nil, err
		}
	}
	return value, nil
}

// text is one expression inside surrounding text, of which written bytes are
// there already: all of it together is one text the evaluation makes.
//
// An absent value substitutes as nothing rather than the word "undefined" — a
// URL with a hole in it is easier to spot than one with "undefined" in it. So does
// null, which the caller is told of: see nullsIn. Everything else follows
// JavaScript: a list joins with commas, an object is JSON rather than Go's
// `map[k:v]` syntax.
func (all *evaluation) text(body string, written int) (text string, null bool, err error) {
	value, err := all.run(body, written)
	if err != nil || isNullish(value) {
		return "", value == nil, err
	}
	if text, err = all.engine.text(value); err != nil {
		return "", false, err
	}
	if share := server(); written+len(text) > share.expression {
		return "", false, share.errMemory
	}
	return text, false, nil
}

// run starts the evaluator afresh. held is what counts as used before it does.
func (all *evaluation) run(body string, held int) (any, error) {
	tree, err := parsed.get(body)
	if err != nil {
		return nil, err
	}
	// Somebody else may have a turn between two expressions of a template.
	all.leave()
	all.engine = evaluator{ctx: &all.ctx, live: held}
	value, err := all.engine.eval(tree)
	if refused := all.refusal(); refused != nil {
		return nil, refused
	}
	return value, err
}

// eval runs one node of the tree.
//
// The wrapper exists for one rule: a lineage refusal is never a value. It
// carries why no single item could be chosen, so it becomes an error the moment
// it is produced, before it can be embedded in a list, concatenated into text
// or written to a parameter as `{}` — which is what dropping the refusal inside
// a container used to do.
//
// It is also where what the node made on the way to its value is given back.
func (e *evaluator) eval(expression node) (any, error) {
	before := e.live
	e.depth++
	var value any
	var err error
	if e.ctx.tracer == nil {
		value, err = e.evalNode(expression)
	} else {
		value, err = e.traced(expression)
	}
	e.depth--
	if err != nil {
		return nil, err
	}
	if refusal, unavailable := value.(lineageError); unavailable {
		return nil, fmt.Errorf("%s", refusal.reason)
	}
	if e.live != before {
		if err := e.settleStep(before, expression, value); err != nil {
			return nil, err
		}
	}
	return value, nil
}

func (e *evaluator) evalNode(expression node) (any, error) {
	if err := e.charge(1); err != nil {
		return nil, err
	}
	switch typed := expression.(type) {
	case literalNode:
		return typed.value, nil
	case identNode:
		return e.identifier(typed.name)
	case memberNode:
		return e.member(typed)
	case indexNode:
		return e.index(typed)
	case callNode:
		return e.call(typed)
	case unaryNode:
		return e.unary(typed)
	case binaryNode:
		return e.binary(typed)
	case conditionalNode:
		test, err := e.eval(typed.test)
		if err != nil {
			return nil, err
		}
		if truthy(test) {
			return e.eval(typed.then)
		}
		return e.eval(typed.otherwise)
	case arrayNode:
		if err := e.holdList(len(typed.elements)); err != nil {
			return nil, err
		}
		values := make([]any, 0, len(typed.elements))
		for _, element := range typed.elements {
			value, err := e.eval(element)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		return values, nil
	case objectNode:
		if err := e.holdFields(len(typed.keys)); err != nil {
			return nil, err
		}
		object := make(map[string]any, len(typed.keys))
		for index, key := range typed.keys {
			value, err := e.eval(typed.values[index])
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		return object, nil
	case templateNode:
		return e.template(typed)
	case arrowNode:
		if err := e.hold(functionSize); err != nil {
			return nil, err
		}
		return closure{params: typed.params, body: typed.body, scope: e.vars}, nil
	case nodeRefNode:
		name, err := e.eval(typed.name)
		if err != nil {
			return nil, err
		}
		text, ok := name.(string)
		if !ok {
			return nil, errNodeName
		}
		return e.node(text)
	default:
		return e.evalPart(expression)
	}
}

// template is a backtick literal.
func (e *evaluator) template(expression templateNode) (any, error) {
	var few [8]string
	pieces := few[:0]
	for index, text := range expression.texts {
		if text != "" {
			pieces = append(pieces, text)
		}
		if index == len(expression.exprs) {
			break
		}
		value, err := e.eval(expression.exprs[index])
		if err != nil {
			return nil, err
		}
		if text, err = e.text(value); err != nil {
			return nil, err
		}
		pieces = append(pieces, text)
	}
	return e.joined(pieces)
}

// node is `$('Name')`. A function that reads it for every entry of a list gets
// the same view each time: making one copies the node's item.
func (e *evaluator) node(name string) (any, error) {
	if e.kept != nil {
		if view, found := e.kept.nodes[name]; found {
			return view, nil
		}
	}
	e.shareLists()
	view, err := nodeRootValue(name, e.ctx)
	if err != nil {
		return nil, err
	}
	if e.vars != nil {
		kept := e.keep()
		if kept.nodes == nil {
			kept.nodes = make(map[string]any)
		}
		kept.nodes[name] = view
	}
	return view, e.holdView(view)
}

// isExecuted is `$('Name').isExecuted`. It is the one question about a node that
// has an answer before the node ran, or when this run did not take its branch.
// A name that no node has is still the error it is everywhere.
func (e *evaluator) isExecuted(reference nodeRefNode) (any, error) {
	name, err := e.eval(reference.name)
	if err != nil {
		return nil, err
	}
	text, ok := name.(string)
	if !ok {
		return nil, errNodeName
	}
	if _, ran := e.ctx.NodeItems[text]; ran {
		return true, nil
	}
	if has, known := e.ctx.Workflow.hasNode(text); known && !has {
		return nil, noOutputError(fmt.Sprintf("$('%s')", brief(text)), text, e.ctx)
	}
	return false, nil
}

// errNodeName refuses `$(…)` around anything but a name.
var errNodeName = errors.New("$(…) needs a node name as text")

// root is a `$` name that holds a value.
func (e *evaluator) root(name string) (any, error) {
	switch name {
	case "$node":
		if e.kept != nil && e.kept.allNodes != nil {
			return e.kept.allNodes, nil
		}
		e.shareLists()
	case "$input":
		e.shareLists()
	}
	value, err := resolveRoot(name, e.ctx)
	if err != nil {
		return nil, err
	}
	switch name {
	case "$node":
		if e.vars != nil {
			e.keep().allNodes = value
		}
		nodes, _ := value.(map[string]any)
		for _, node := range nodes {
			if err := e.holdView(node); err != nil {
				return nil, err
			}
		}
		return value, e.holdView(value)
	case "$vars", "$credentials", "$execution", "$workflow":
		return value, e.holdView(value)
	}
	return value, nil
}

func (e *evaluator) identifier(name string) (any, error) {
	if e.vars != nil {
		value, looked, found := e.vars.find(name)
		if looked > 16 {
			// Functions rarely have so many names around them.
			if err := e.charge(looked / 16); err != nil {
				return nil, err
			}
		}
		if found {
			return value, nil
		}
	}
	if global, found := globals[name]; found {
		return global, nil
	}
	if strings.HasPrefix(name, "$") {
		return e.root(name)
	}
	if _, found := builtins[name]; found {
		return nil, fmt.Errorf("%s is a function and has to be called: %s(…)", name, name)
	}
	return nil, unknownNameError(fmt.Sprintf("%s is not defined", name))
}

// unknownNameError is the error for a name that means nothing in an
// expression, as against one that means something but not here: a function
// that was not called, a root that belongs to another place. Inspect tells the
// two apart, because only the first needs to be told what there is to read.
type unknownNameError string

func (err unknownNameError) Error() string { return string(err) }

func (e *evaluator) member(expression memberNode) (any, error) {
	if reference, ok := expression.object.(nodeRefNode); ok && expression.name == "isExecuted" {
		return e.isExecuted(reference)
	}
	receiver, err := e.eval(expression.object)
	if err != nil {
		return nil, err
	}
	if expression.optional && isNullish(receiver) {
		return Undefined, nil
	}
	if expression.name == "length" && isItemDate(receiver) {
		receiver = storedText(receiver)
	}
	switch typed := receiver.(type) {
	case string:
		if expression.name == "length" {
			return e.length(typed)
		}
	case inputSource:
		value, err := typed.member(expression.name)
		if err != nil {
			return nil, err
		}
		return value, e.holdView(value)
	case []any:
		if value, found, err := e.matchField(typed, expression.name); found {
			return value, err
		}
	case float64:
		if call, isCall := expression.object.(callNode); isCall && durationUnit(expression.name) != "" {
			if callee, isMethod := call.callee.(memberNode); isMethod && (callee.name == "diff" || callee.name == "diffNow") {
				return e.differenceMember(call, typed, expression.name)
			}
		}
	}
	return readMember(receiver, expression.name)
}

// readMember is one property read with JavaScript's rules.
//
// A property that is not there is undefined, not an error — including on a
// scalar, where the old evaluator failed the whole node. n8n returns undefined
// for `$json.name.missingProp` and `$json.tags[5]`, and a workflow that reads an
// optional field off a value that turned out to be a string is a workflow that
// should keep running.
func readMember(receiver any, name string) (any, error) {
	switch typed := receiver.(type) {
	case nil, undefinedValue:
		return Undefined, nil
	case map[string]any:
		if value, found := member(typed, name); found {
			return value, nil
		}
		return Undefined, nil
	case envSource:
		value, found := typed[name]
		if !found {
			return nil, fmt.Errorf("$env.%s is not set; only variables exported as KILASFLOW_WORKFLOW_ENV_%s reach a workflow", name, name)
		}
		return value, nil
	case []any:
		if name == "length" {
			return float64(len(typed)), nil
		}
		return Undefined, nil
	case namespaceValue:
		if members, found := namespaceProps[typed.name]; found {
			if value, found := members[name]; found {
				return value, nil
			}
		}
		return Undefined, nil
	case dateValue:
		return typed.property(name)
	case time.Time:
		return dateValue{at: typed}.property(name)
	case *duration:
		return typed.property(name), nil
	case *interval:
		return typed.property(name), nil
	default:
		return Undefined, nil
	}
}

func (e *evaluator) index(expression indexNode) (any, error) {
	receiver, err := e.eval(expression.object)
	if err != nil {
		return nil, err
	}
	if expression.optional && isNullish(receiver) {
		return Undefined, nil
	}
	key, err := e.eval(expression.index)
	if err != nil {
		return nil, err
	}
	if text, ok := key.(string); ok {
		if err := e.scan(len(text), copyRate); err != nil {
			return nil, err
		}
	}
	if isItemDate(receiver) && partOfText(key) {
		receiver = storedText(receiver)
	}
	switch typed := receiver.(type) {
	case string:
		if name, ok := key.(string); ok && name == "length" {
			return e.length(typed)
		}
		if err := e.scanNumbers(key); err != nil {
			return nil, err
		}
		position, ok := indexOf(key)
		if !ok || position < 0 {
			return Undefined, nil
		}
		char, found, err := e.charAt(typed, position)
		if err != nil || !found {
			return Undefined, err
		}
		return char, nil
	case inputSource:
		text, ok := key.(string)
		if !ok {
			return Undefined, nil
		}
		value, err := typed.member(text)
		if err != nil {
			return nil, err
		}
		return value, e.holdView(value)
	case []any:
		if name, ok := key.(string); ok {
			if value, found, err := e.matchField(typed, name); found {
				return value, err
			}
			if err := e.scanNumbers(key); err != nil {
				return nil, err
			}
		}
	case dateValue, time.Time:
		if key, err = e.text(key); err != nil {
			return nil, err
		}
	}
	return readIndex(receiver, key)
}

func readIndex(receiver, key any) (any, error) {
	switch typed := receiver.(type) {
	case nil, undefinedValue:
		return Undefined, nil
	case map[string]any:
		if text, ok := key.(string); ok {
			if value, found := member(typed, text); found {
				return value, nil
			}
			return Undefined, nil
		}
		return Undefined, nil
	case envSource:
		text, ok := key.(string)
		if !ok {
			return Undefined, nil
		}
		if value, found := typed[text]; found {
			return value, nil
		}
		return nil, fmt.Errorf("$env[%q] is not set; only variables exported as KILASFLOW_WORKFLOW_ENV_%s reach a workflow", brief(text), brief(text))
	case []any:
		// `['length']` is the same read as `.length`: a key that arrives from
		// the item, or a computed property name, is how a workflow reaches the
		// length dynamically.
		if name, ok := key.(string); ok && name == "length" {
			return float64(len(typed)), nil
		}
		position, ok := indexOf(key)
		if !ok || position < 0 || position >= len(typed) {
			return Undefined, nil
		}
		return typed[position], nil
	case dateValue:
		return typed.property(jsString(key))
	case time.Time:
		return dateValue{at: typed}.property(jsString(key))
	default:
		return Undefined, nil
	}
}

// indexOf reads an array index, which JavaScript allows as a number or as the
// text of one: `arr['0']` and `arr[0]` are the same element.
func indexOf(key any) (int, bool) {
	switch typed := key.(type) {
	case float64:
		if typed != math.Trunc(typed) {
			return 0, false
		}
		// Past 2^53 a float no longer holds every integer, and converting
		// one beyond int's range is implementation-defined in Go: amd64 and
		// arm64 disagree. Saturate, so a huge count reads as huge on every
		// machine rather than as zero on some.
		if typed >= 1<<53 {
			return math.MaxInt, true
		}
		if typed <= -(1 << 53) {
			return math.MinInt, true
		}
		return int(typed), true
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func (e *evaluator) call(expression callNode) (any, error) {
	values, err := e.arguments(expression)
	if err != nil {
		return nil, err
	}
	switch target := expression.callee.(type) {
	case memberNode:
		receiver, err := e.eval(target.object)
		if err != nil {
			return nil, err
		}
		if target.optional && isNullish(receiver) {
			return Undefined, nil
		}
		if made, isCall := target.object.(callNode); isCall && durationMethods[target.name].call != nil {
			if receiver, err = e.differenceAsDuration(made, receiver, target.name); err != nil {
				return nil, err
			}
		}
		return e.method(target.name, receiver, values)
	case identNode:
		function, err := globalFunction(target.name)
		if err == nil {
			err = function.bounds.checkLeast(target.name, len(values))
		}
		if err != nil {
			return nil, err
		}
		return e.run(function, values)
	}
	callee, err := e.eval(expression.callee)
	if err != nil {
		return nil, err
	}
	if fn, ok := callee.(closure); ok {
		return e.callClosure(fn, values)
	}
	return nil, fmt.Errorf("expression calls a value that is not a function")
}

func (e *evaluator) arguments(call callNode) ([]any, error) {
	values := make([]any, 0, len(call.args))
	for index, argument := range call.args {
		if name, function, err := namedCallback(call, index, e.isBound); name != "" {
			values = append(values, closure{builtin: &function, refusal: err})
			continue
		}
		if spread, ok := argument.(spreadNode); ok {
			value, err := e.eval(spread.value)
			if err != nil {
				return nil, err
			}
			list, err := e.spread(value)
			if err != nil {
				return nil, err
			}
			values = append(values, list...)
			continue
		}
		value, err := e.eval(argument)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

// isBound reports whether an arrow function around this point has a parameter
// of that name.
func (e *evaluator) isBound(name string) bool {
	_, _, found := e.vars.find(name)
	return found
}

// callClosure calls a function and keeps no more of what it made than it
// answers with.
func (e *evaluator) callClosure(fn closure, args []any) (any, error) {
	before := e.live
	value, err := e.enter(fn, args)
	if err != nil || e.live == before {
		return value, err
	}
	return value, e.settle(before, value)
}

// ask calls a function for an answer that is looked at and not kept.
func (e *evaluator) ask(fn closure, args []any) (any, error) {
	before := e.live
	value, err := e.enter(fn, args)
	e.live = before
	return value, err
}

func (e *evaluator) enter(fn closure, args []any) (any, error) {
	if fn.builtin != nil {
		if err := e.charge(1); err != nil {
			return nil, err
		}
		// JavaScript hands a callback the index and the list as well, and a
		// function reads as many of them as it has parameters: `.map(String)`
		// one, `.map(parseInt)` the index too, as its radix.
		if limit := fn.builtin.bounds.max; limit >= 0 && len(args) > limit {
			args = args[:limit]
		}
		value, err := e.run(*fn.builtin, args)
		if err == nil && e.ctx.tracer != nil {
			e.ctx.tracer.ran(args, value)
		}
		return value, err
	}
	if e.depth > maxCallDepth {
		return nil, errCallDepth
	}
	saved := e.vars
	e.vars = &scope{parent: fn.scope, params: fn.params, args: args}
	if e.ctx.tracer != nil {
		e.vars.origins = map[string]origin{"": e.ctx.tracer.given()}
	}
	value, err := e.eval(fn.body)
	e.vars = saved
	if err == nil && e.ctx.tracer != nil {
		e.ctx.tracer.answered()
	}
	return value, err
}

// entryArgs is what a list method hands its function: the entry, its index and
// the list, or the first of them where the function reads no more.
func entryArgs(fn closure, entry any, index int, list any) []any {
	reads := len(fn.params)
	if fn.builtin != nil {
		reads = fn.builtin.bounds.max
	}
	switch reads {
	case 0:
		return nil
	case 1:
		return []any{entry}
	case 2:
		return []any{entry, float64(index)}
	default:
		return []any{entry, float64(index), list}
	}
}

// run calls one of the language's own functions.
func (e *evaluator) run(function builtinFunc, args []any) (any, error) {
	if err := e.scanArguments(args); err != nil {
		return nil, err
	}
	if err := needDates(args...); err != nil {
		return nil, err
	}
	return function.call(e, args)
}

// scanArguments counts reading the texts among the arguments once, a character
// at a time.
func (e *evaluator) scanArguments(args []any) error {
	for _, argument := range args {
		if text, ok := argument.(string); ok && len(text) >= convertRate {
			if err := e.scan(len(text), convertRate); err != nil {
				return err
			}
		}
	}
	return nil
}

// countsItself is the list methods that may leave most of the list alone. They
// count the entries they come to.
var countsItself = map[string]bool{"slice": true, "at": true, "find": true, "findIndex": true, "some": true, "every": true}

func (e *evaluator) method(name string, receiver any, args []any) (any, error) {
	if fn, ok := receiver.(closure); ok && name == "call" {
		return e.callClosure(fn, args)
	}
	// JSON.stringify, Object.keys, Math.round and DateTime.fromISO are members
	// of a namespace object rather than methods of a value.
	if namespace, ok := receiver.(namespaceValue); ok {
		function, err := namespace.function(name)
		if err == nil {
			err = function.bounds.checkLeast(name, len(args))
		}
		if err != nil {
			return nil, err
		}
		return e.run(function, args)
	}
	switch typed := receiver.(type) {
	case dateValue:
		if typed.invalid != nil {
			return typed.withoutDate(name)
		}
	case *duration:
		return e.ofDuration(typed, name, args)
	case *interval:
		return e.ofInterval(typed, name, args)
	}
	entry, found := methods[name]
	if !found {
		return nil, fmt.Errorf("%s is not a function", name)
	}
	if err := entry.bounds.checkLeast(name, len(args)); err != nil {
		return nil, err
	}
	// A list method such as indexOf or includes walks its receiver in Go,
	// where the step counter cannot see it. Charge one step per element so a
	// closure that calls one on every comparison still meets the budget, and a
	// text by its length.
	steps := 0
	switch typed := receiver.(type) {
	case string:
		steps = len(typed) / copyRate
	case []any:
		if !countsItself[name] {
			steps = len(typed)
		}
	case map[string]any:
		steps = len(typed)
	}
	if err := e.charge(steps); err != nil {
		return nil, err
	}
	if receiver == nil || IsUndefined(receiver) {
		return nil, fmt.Errorf("cannot read %s() of %s", name, describeValue(receiver))
	}
	if err := e.scanArguments(args); err != nil {
		return nil, err
	}
	return entry.apply(e, receiver, args)
}

func (e *evaluator) unary(expression unaryNode) (any, error) {
	value, err := e.eval(expression.operand)
	if err != nil {
		return nil, err
	}
	switch expression.op {
	case "!":
		return !truthy(value), nil
	case "-":
		number, err := e.number(value)
		return -number, err
	default:
		number, err := e.number(value)
		return number, err
	}
}

func (e *evaluator) binary(expression binaryNode) (any, error) {
	switch expression.op {
	case "&&":
		left, err := e.eval(expression.left)
		if err != nil {
			return nil, err
		}
		if !truthy(left) {
			return left, nil
		}
		return e.eval(expression.right)
	case "||":
		left, err := e.eval(expression.left)
		if err != nil {
			return nil, err
		}
		if truthy(left) {
			return left, nil
		}
		return e.eval(expression.right)
	case "??":
		left, err := e.eval(expression.left)
		if err != nil {
			return nil, err
		}
		if !isNullish(left) {
			return left, nil
		}
		return e.eval(expression.right)
	}

	if expression.op == "+" {
		return e.sum(expression)
	}
	left, err := e.eval(expression.left)
	if err != nil {
		return nil, err
	}
	right, err := e.eval(expression.right)
	if err != nil {
		return nil, err
	}
	if err := needDates(left, right); err != nil {
		return nil, err
	}
	switch expression.op {
	case "===", "!==":
		// Two texts of different lengths are different without a look at them.
		if textLength(left) == textLength(right) {
			err = e.scan(textLength(left), copyRate)
		}
		equal := strictlyEqual(left, right) || isStoredText(left, right)
		return equal == (expression.op == "==="), err
	case "==", "!=":
		if left, right, err = e.comparable(left, right); err != nil {
			return nil, err
		}
		equal := looselyEqual(left, right) || isStoredText(left, right)
		return equal == (expression.op == "=="), nil
	case "-", "*", "/", "%", "**":
		if err := e.scanNumbers(left, right); err != nil {
			return nil, err
		}
		return arithmetic(expression.op, left, right), nil
	case "<", "<=", ">", ">=":
		if err := e.scanComparison(left, right); err != nil {
			return nil, err
		}
		left, right = storedBesideText(left, right)
		return compare(expression.op, left, right), nil
	}
	return nil, fmt.Errorf("operator %q is not supported", expression.op)
}

// textLength is the length of a text, and zero for anything else.
func textLength(value any) int {
	text, _ := value.(string)
	return len(text)
}

// scanComparison counts comparing two values: two texts as they are, and a text
// beside anything else as the number it spells.
func (e *evaluator) scanComparison(left, right any) error {
	_, leftIsText := left.(string)
	_, rightIsText := right.(string)
	if leftIsText && rightIsText {
		return e.scan(min(textLength(left), textLength(right)), copyRate)
	}
	return e.scanNumbers(left, right)
}

// number is a value as a number, by JavaScript's rules (see toNumber).
func (e *evaluator) number(value any) (float64, error) {
	if err := e.scanNumbers(value); err != nil {
		return 0, err
	}
	number, _ := toNumber(value)
	return number, nil
}

// scanNumbers counts reading the texts among the values as numbers.
func (e *evaluator) scanNumbers(values ...any) error { return e.scanArguments(values) }

// comparable is the two sides of `==` with a collection beside a text or a
// number written out, which is what it is compared as (see looselyEqual).
func (e *evaluator) comparable(left, right any) (any, any, error) {
	if isNullish(left) || isNullish(right) {
		return left, right, nil
	}
	var err error
	switch {
	case isWrittenOut(left) && !isObjectValue(right):
		left, err = e.text(left)
	case isWrittenOut(right) && !isObjectValue(left):
		right, err = e.text(right)
	}
	if err != nil {
		return nil, nil, err
	}
	return left, right, e.scanComparison(left, right)
}

// isWrittenOut reports an object that is compared as the text it is written as,
// unlike a date of Luxon's.
func isWrittenOut(value any) bool {
	switch value.(type) {
	case []any, map[string]any, inputSource, envSource, *jsDate:
		return true
	}
	return false
}

// sum is JavaScript's `+`: text when either side is text, arithmetic otherwise.
//
// A date is a number here, as in every other operator, except beside text:
// there it is the ISO text it renders as everywhere else, where JavaScript
// writes its milliseconds. `'due ' + $today` has always read as a date.
//
// `a + b + c` is one sum of three: once it is a text the rest is added to it in
// one go, rather than copied again for every `+`. The order is left to right all
// the same, so `1 + 2 + 'a'` is '3a'.
func (e *evaluator) sum(expression binaryNode) (any, error) {
	var few [8]node
	rest := append(few[:0], expression.right)
	first := expression.left
	for {
		inner, ok := first.(binaryNode)
		if !ok || inner.op != "+" {
			break
		}
		if err := e.charge(1); err != nil {
			return nil, err
		}
		rest = append(rest, inner.right)
		first = inner.left
	}
	total, err := e.eval(first)
	if err != nil {
		return nil, err
	}
	var fewPieces [8]string
	pieces := fewPieces[:0]
	for index := len(rest) - 1; index >= 0; index-- {
		value, err := e.eval(rest[index])
		if err != nil {
			return nil, err
		}
		if len(pieces) == 0 {
			if err := needDates(total, value); err != nil {
				return nil, err
			}
			if isNumericOperand(total) && isNumericOperand(value) {
				left, _ := toNumber(total)
				right, _ := toNumber(value)
				total = left + right
				continue
			}
			text, err := e.text(total)
			if err != nil {
				return nil, err
			}
			pieces = append(pieces, text)
		}
		text, err := e.text(value)
		if err != nil {
			return nil, err
		}
		pieces = append(pieces, text)
	}
	if len(pieces) == 0 {
		return total, nil
	}
	return e.joined(pieces)
}

// isNumericOperand reports whether a value takes part in `+` as a number.
// Strings never do — `1 + '1'` is '11' in JavaScript — and neither do lists or
// objects, which stringify.
func isNumericOperand(value any) bool {
	switch value.(type) {
	case float64, int, int64, bool, nil, undefinedValue, dateValue, time.Time:
		return true
	default:
		return false
	}
}

func arithmetic(operator string, left, right any) float64 {
	leftNumber, _ := toNumber(left)
	rightNumber, _ := toNumber(right)
	switch operator {
	case "-":
		return leftNumber - rightNumber
	case "*":
		return leftNumber * rightNumber
	case "/":
		return leftNumber / rightNumber
	case "**":
		return jsmath.Pow(leftNumber, rightNumber)
	default:
		return math.Mod(leftNumber, rightNumber)
	}
}

// compare matches JavaScript's ordering: text against text is lexicographic,
// anything else is numeric — a date is its milliseconds — and anything
// involving undefined, or text that spells no number, is false.
func compare(operator string, left, right any) bool {
	leftText, leftIsText := left.(string)
	rightText, rightIsText := right.(string)
	if leftIsText && rightIsText {
		switch operator {
		case "<":
			return leftText < rightText
		case "<=":
			return leftText <= rightText
		case ">":
			return leftText > rightText
		default:
			return leftText >= rightText
		}
	}
	leftNumber, _ := toNumber(left)
	rightNumber, _ := toNumber(right)
	if math.IsNaN(leftNumber) || math.IsNaN(rightNumber) {
		return false
	}
	switch operator {
	case "<":
		return leftNumber < rightNumber
	case "<=":
		return leftNumber <= rightNumber
	case ">":
		return leftNumber > rightNumber
	default:
		return leftNumber >= rightNumber
	}
}

func strictlyEqual(left, right any) bool {
	if isNullish(left) || isNullish(right) {
		return isNullish(left) && isNullish(right) && IsUndefined(left) == IsUndefined(right)
	}
	switch leftValue := left.(type) {
	case string:
		rightValue, ok := right.(string)
		return ok && leftValue == rightValue
	case float64, int, int64:
		leftNumber, _ := numberValue(leftValue)
		rightNumber, ok := numberValue(right)
		return ok && leftNumber == rightNumber
	case bool:
		rightValue, ok := right.(bool)
		return ok && leftValue == rightValue
	case dateValue, time.Time:
		// Two dates are equal at the same instant. JavaScript would ask
		// whether they are one object, which is false for any two dates an
		// expression makes and never what the author of a condition meant.
		return sameInstant(left, right)
	case *jsDate:
		// One made by new Date() is an object as in JavaScript, and is only
		// itself.
		return left == right
	}
	return false
}

// looselyEqual is JavaScript's abstract equality (`==`).
//
// It is not "strict equality with a text conversion": a boolean is a number
// here, and a collection becomes a primitive, so `true == 1`, `false == 0`,
// `[] == false` and `[1,2] == '1,2'` are all true. The old version fell through
// to strict equality for everything that was not text, which turned every one
// of those into a false that a workflow branched on.
func looselyEqual(left, right any) bool {
	if isNullish(left) || isNullish(right) {
		// null and undefined are equal to each other and to nothing else —
		// in particular not to 0 or to ''.
		return isNullish(left) && isNullish(right)
	}
	if _, isBool := left.(bool); isBool {
		number, _ := toNumber(left)
		return looselyEqual(number, right)
	}
	if _, isBool := right.(bool); isBool {
		number, _ := toNumber(right)
		return looselyEqual(left, number)
	}
	leftNumber, leftIsNumber := numberValue(left)
	rightNumber, rightIsNumber := numberValue(right)
	if leftIsNumber && rightIsNumber {
		return leftNumber == rightNumber
	}
	leftText, leftIsText := left.(string)
	rightText, rightIsText := right.(string)
	switch {
	case leftIsText && rightIsText:
		return leftText == rightText
	case leftIsText && rightIsNumber:
		number, ok := toNumber(leftText)
		return ok && number == rightNumber
	case leftIsNumber && rightIsText:
		number, ok := toNumber(rightText)
		return ok && leftNumber == number
	case isObjectValue(left) && isObjectValue(right):
		// Two objects are equal only when they are the same object, and this
		// evaluator never hands out two references to one object. Dates are
		// compared by their instant.
		return strictlyEqual(left, right)
	case isDate(left) && rightIsNumber, leftIsNumber && isDate(right):
		// Beside a number a date is its milliseconds. Beside text it is the
		// ISO text it renders as, below, as `+` has it.
		leftMillis, _ := toNumber(left)
		rightMillis, _ := toNumber(right)
		return leftMillis == rightMillis
	case isObjectValue(left):
		// ToPrimitive: a collection is compared as the text it renders as.
		return looselyEqual(jsString(left), right)
	case isObjectValue(right):
		return looselyEqual(left, jsString(right))
	}
	return strictlyEqual(left, right)
}

// numberValue reads the numeric types an expression can hold. Text is
// deliberately excluded: `'42'` is only a number once the other side is one.
func numberValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	default:
		return 0, false
	}
}

// isObjectValue reports whether a value is a collection or a wrapper rather
// than a primitive, which is what decides whether `==` has to convert it.
func isObjectValue(value any) bool {
	switch value.(type) {
	case []any, map[string]any, dateValue, time.Time, closure, inputSource, envSource, namespaceValue, FromAIRequest, *jsDate, *pattern, *duration, *interval:
		return true
	default:
		return false
	}
}

func isNullish(value any) bool {
	return value == nil || IsUndefined(value)
}

// truthy is JavaScript's truth table. An empty list and an empty object are
// both true, which is where a Go-shaped intuition gets it wrong.
func truthy(value any) bool {
	switch typed := value.(type) {
	case nil, undefinedValue:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0 && !math.IsNaN(typed)
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case string:
		return typed != ""
	default:
		return true
	}
}

func toNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	case string:
		return numberFromText(typed)
	case nil:
		return 0, true
	case dateValue:
		// valueOf: a date is its milliseconds wherever JavaScript wants a
		// number, which is what makes `$now > $today` a comparison and
		// `$now - $today` a length of time.
		if typed.invalid != nil {
			return math.NaN(), true
		}
		return float64(typed.at.UnixMilli()), true
	case time.Time:
		return float64(typed.UnixMilli()), true
	case *jsDate:
		return typed.time, true
	case *duration:
		return typed.in("millisecond"), true
	default:
		return math.NaN(), false
	}
}

// toCount is toNumber for an argument that is an amount of something. A date's
// milliseconds are not one, so `$now.plusDays($today)` stays an error rather
// than a year in the billions.
func toCount(value any) (float64, bool) {
	if _, isObject := value.(*jsDate); isObject || isDate(value) {
		return math.NaN(), false
	}
	return toNumber(value)
}

// jsString renders a value the way JavaScript's string conversion does.
//
// Arrays join with commas and objects are JSON, which is not what `String({})`
// does in a browser — but it is what n8n produces when an object lands in a
// prompt or a request body, and it is never the Go syntax `map[city:London]`
// that KilasFlow used to emit.
func jsString(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case undefinedValue:
		return "undefined"
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case float64:
		return jsNumber(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case dateValue:
		return typed.String()
	case time.Time:
		return dateValue{at: typed}.String()
	case *jsDate:
		return typed.String()
	case *pattern:
		return typed.String()
	case *duration:
		return typed.String()
	case *interval:
		return typed.String()
	case []any:
		return joinList(typed, ",")
	case map[string]any:
		if encoded, err := encodeJSON(typed, true, ""); err == nil {
			return encoded
		}
		return notJSON
	case inputSource:
		// An object of ports rather than a value, so it follows the same rule
		// as any other object here: JSON, never Go's own map syntax.
		return jsString(typed.plain())
	case envSource:
		return jsString(fieldsOfEnv(typed))
	case namespaceValue:
		return "[object " + typed.tag() + "]"
	case closure:
		return "function"
	default:
		return fmt.Sprintf("%v", typed)
	}
}

// jsNumber renders a float the way JavaScript's Number::toString does.
//
// Two spellings come out of the magnitude: decimal notation while the value is
// at least 1e-6 and below 1e21, and exponent notation outside it — so 1e-5 is
// "0.00001" and 1e-7 is "1e-7", where Go's shortest form would give "1e-05" and
// "1e-07". Go pads an exponent to two digits and JavaScript does not, so the
// exponent is rewritten; and negative zero prints as "0", which is what
// String(-0) is.
func jsNumber(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 1):
		return "Infinity"
	case math.IsInf(value, -1):
		return "-Infinity"
	case value == 0:
		return "0"
	case math.Abs(value) < 1e-6 || math.Abs(value) >= 1e21:
		return trimExponent(strconv.FormatFloat(value, 'e', -1, 64))
	default:
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
}

// trimExponent drops the zero padding Go writes into an exponent: "1e-07" is
// JavaScript's "1e-7", and the sign JavaScript writes is kept either way.
func trimExponent(text string) string {
	marker := strings.IndexByte(text, 'e')
	if marker < 0 {
		return text
	}
	mantissa, exponent := text[:marker], text[marker+1:]
	sign := ""
	if exponent != "" && (exponent[0] == '+' || exponent[0] == '-') {
		sign, exponent = exponent[:1], exponent[1:]
	}
	exponent = strings.TrimLeft(exponent, "0")
	if exponent == "" {
		exponent = "0"
	}
	return mantissa + "e" + sign + exponent
}

// fixedDecimal renders a number with a fixed number of decimals the way
// Number.prototype.toFixed does.
//
// strconv cannot: it rounds a tie to the even digit, so (2.5).toFixed(0) was
// "2" where JavaScript gives "3", and every exactly representable half was one
// unit off in the last digit. JavaScript picks the n-digit decimal nearest the
// exact value of the float and, when two are equally close, the larger one —
// with the sign taken off first, so a negative half goes away from zero:
// (-2.5).toFixed(0) is "-3" while (-0.4).toFixed(0) is "-0". big.Rat holds the
// float64 exactly, so no tie is decided by a binary approximation.
func fixedDecimal(value float64, digits int) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 1):
		return "Infinity"
	case math.IsInf(value, -1):
		return "-Infinity"
	case math.Abs(value) >= 1e21:
		// JavaScript has no integer for a magnitude this large and falls back
		// to ToString.
		return jsNumber(value)
	}
	scaled := new(big.Rat).SetFloat64(math.Abs(value))
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	scaled.Mul(scaled, new(big.Rat).SetInt(scale))
	scaled.Add(scaled, big.NewRat(1, 2))
	// The denominator of the sum is positive, so Quo truncates towards zero,
	// which is the floor of the value the half already nudged upwards.
	text := new(big.Int).Quo(scaled.Num(), scaled.Denom()).String()
	if digits > 0 {
		if len(text) <= digits {
			text = strings.Repeat("0", digits-len(text)+1) + text
		}
		text = text[:len(text)-digits] + "." + text[len(text)-digits:]
	}
	if value < 0 {
		return "-" + text
	}
	return text
}

// describeValue names a value in an error. What a list or an object holds is
// the workflow's data, and may be all of it: it stays out of there.
func describeValue(value any) string {
	if text, ok := value.(string); ok {
		return strconv.Quote(brief(text))
	}
	return brief(value)
}

// brief is a value for an error: a text or a number as it is, a long text cut
// short, and what kind of thing anything else is.
func brief(value any) string {
	switch typed := value.(type) {
	case string:
		const most = 100
		if len(typed) <= most {
			return typed
		}
		cut := most
		for cut > 0 && !utf8.RuneStart(typed[cut]) {
			cut--
		}
		return typed[:cut] + "…"
	case []any:
		return "a list"
	case nil, undefinedValue, bool, float64, int, int64, dateValue, time.Time, closure:
		return jsString(value)
	case *jsDate:
		return "a Date"
	case *pattern:
		return "a regular expression"
	case *duration:
		return "a length of time"
	case *interval:
		return "a stretch of time"
	default:
		return "an object"
	}
}

// notJSON is what an object is as text where it holds something that JSON
// cannot carry.
const notJSON = "[object Object]"

// encodeJSON is the JSON half of stringification. special says that the value
// may hold one of the sentinels of this package, which are normalised to what
// JSON can carry.
func encodeJSON(value any, special bool, indent string) (string, error) {
	if special {
		value = normalizeJSON(value)
	}
	var text strings.Builder
	encoder := json.NewEncoder(&text)
	// As JSON.stringify: Tom & Jerry stays so in a message, and not \u0026.
	encoder.SetEscapeHTML(false)
	if indent != "" {
		encoder.SetIndent("", indent)
	}
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	// The encoder ends a value with a line break.
	return strings.TrimSuffix(text.String(), "\n"), nil
}

func normalizeJSON(value any) any {
	switch typed := value.(type) {
	case *jsDate:
		return typed.json()
	case *pattern:
		// Nothing of it is a field.
		return map[string]any{}
	case *duration, *interval:
		return jsString(typed)
	case undefinedValue, lineageError, closure:
		// Only an array slot keeps a placeholder for these. An object property
		// whose value is undefined or a function is not written at all:
		// `JSON.stringify({a: undefined, b: 1})` is `{"b":1}` in JavaScript, and
		// writing an explicit null there sends an upstream a deliberate clear
		// that no workflow asked for.
		return nil
	case []any:
		normalized := make([]any, len(typed))
		for index, entry := range typed {
			normalized[index] = normalizeJSON(entry)
		}
		return normalized
	case map[string]any:
		normalized := make(map[string]any, len(typed))
		for key, entry := range members(typed) {
			if dropped(entry) {
				continue
			}
			normalized[key] = normalizeJSON(entry)
		}
		return normalized
	case float64:
		// JSON cannot carry NaN or Infinity, and JavaScript's own encoding of
		// them is null. Without this the whole execution failed after the
		// node's side effects with Go's "json: unsupported value: +Inf".
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return nil
		}
		return typed
	case inputSource:
		return typed.plain()
	case envSource:
		return fieldsOfEnv(typed)
	default:
		return value
	}
}

// dropped reports a property value JSON has no place for, which is therefore
// left out of the object rather than written as null.
func dropped(value any) bool {
	switch value.(type) {
	case undefinedValue, lineageError, closure:
		return true
	default:
		return false
	}
}
