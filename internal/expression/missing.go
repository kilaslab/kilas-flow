package expression

import (
	"math"
	"slices"
	"strings"
)

// Origin is what the value of an expression was made of. What an expression only looked at
// to decide, as in `$json.plan === 'pro' ? 'a' : 'b'`, is no part of its value.
type Origin struct {
	// Present is whether a value of the data is in it.
	Present bool
	// Missing is whether one went in that is not there: "docs-undefined", or an object
	// without the member that was meant.
	Missing bool
	// Asked is whether it asked for data at all, also where the expression says what to
	// use instead: `$json.lang || ''`.
	Asked bool
	// Blank is whether nothing came out: null, or a text without a character in it.
	Blank bool
}

// Origins answers for each `{{ … }}` of a template. An expression that fails is Missing.
func Origins(template string, ctx Context) []Origin {
	bodies, err := Bodies(template)
	if err != nil {
		return nil
	}
	all := newEvaluation(&ctx)
	defer all.leave()
	origins := make([]Origin, len(bodies))
	for index, body := range bodies {
		all.ctx.tracer = &tracer{}
		value, err := all.run(body, 0)
		if err != nil {
			origins[index] = Origin{Missing: true, Asked: true}
			continue
		}
		from := all.ctx.tracer.settled(all.ctx.tracer.last())
		if value == nil {
			from |= absent
		}
		origins[index] = Origin{Present: from&present != 0, Missing: from&(absent|written) != 0, Asked: from != 0, Blank: isAbsent(value)}
	}
	return origins
}

// origin is what one value was made of, 0 for what the expression itself says.
type origin uint8

const (
	present origin = 1 << iota
	// unread is data as it came: what of it is missing counts once it is used.
	unread
	// absent is a value that is not there, or a list or an object with one in it.
	absent
	// written is a value that is not there and became a part of another: "docs-undefined".
	written
	// replaced is one that was not there, and that the expression left out or has an
	// empty text for.
	replaced
)

// tracer keeps the origins of an evaluation. Every node leaves one part to the node around
// it, and what it makes of them is its own origin.
type tracer struct {
	// parts are those of all nodes that are being run, and first is where the parts of the
	// innermost one, node, begin.
	parts []part
	first int
	node  node
	// torn is whether that node wrote a list or an object as text that lacks a value.
	torn bool
	// looked is how many values of lists and objects it took to tell, which count as steps.
	looked int
}

type part struct {
	value any
	from  origin
	// answer is whether it is what a function answered.
	answer bool
}

// last is the newest part of the innermost node, which may have none.
func (t *tracer) last() part {
	if len(t.parts) == t.first {
		return part{}
	}
	return t.parts[len(t.parts)-1]
}

// traced is evalNode with a tracer.
func (e *evaluator) traced(expression node) (any, error) {
	t := e.ctx.tracer
	first, around, torn := t.first, t.node, t.torn
	t.first, t.node, t.torn = len(t.parts), expression, false
	value, err := e.evalNode(expression)
	from := origin(0)
	if err == nil {
		from = t.origin(e, value)
	}
	t.parts = t.parts[:t.first]
	t.first, t.node, t.torn = first, around, torn
	if err != nil {
		return nil, err
	}
	t.parts = append(t.parts, part{value: value, from: from})
	looked := t.looked
	t.looked = 0
	return value, e.charge(looked / entryRate)
}

func (t *tracer) origin(e *evaluator, value any) origin {
	parts := t.parts[t.first:]
	switch typed := t.node.(type) {
	case literalNode, patternNode, arrowNode, typeofNode:
		return 0
	case identNode:
		return t.judge(value, e.originOf(typed.name))
	case nodeRefNode:
		return t.judge(value, unread)
	case memberNode:
		return t.judge(value, t.given())
	case indexNode:
		from := parts[0].from
		if isAbsent(value) {
			from = t.given()
		}
		return t.judge(value, from)
	case conditionalNode, localNode, apartNode, *blockNode:
		return t.judge(value, t.last().from)
	case binaryNode:
		switch typed.op {
		case "&&":
			return t.last().from
		case "||", "??":
			if len(parts) == 1 {
				return parts[0].from
			}
			return standIn(parts[0], parts[1])
		case "===", "!==", "==", "!=", "<", "<=", ">", ">=":
			return 0
		}
	case arrayNode, listPartsNode, objectNode:
		from := origin(0)
		for _, part := range parts {
			from |= t.settled(part)
		}
		return from
	case objectPartsNode:
		return t.fieldsFrom(typed, parts)
	case callNode:
		name, _ := typed.callee.(identNode)
		switch {
		case name.name == "$if" && len(parts) == 3:
			if truthy(parts[0].value) {
				return parts[1].from
			}
			return parts[2].from
		case name.name == "$ifEmpty" && len(parts) == 2:
			if !isEmptyValue(parts[0].value) {
				return parts[0].from
			}
			return standIn(parts[0], parts[1])
		case strings.HasPrefix(name.name, "$item"), slices.Contains(fromAISpellings, name.name):
			return t.judge(value, unread)
		}
	}
	return t.made(value)
}

// made is the origin of what a call or an operator made of its parts.
func (t *tracer) made(value any) origin {
	if _, decides := value.(bool); decides {
		return 0
	}
	parts := t.parts[t.first:]
	if len(parts) > 0 && t.last().answer {
		// What these were given went through the parameters of the function.
		if call, _ := t.node.(callNode); throughFunction[methodName(call)] {
			parts = parts[len(parts)-1:]
		}
	}
	from := origin(0)
	for _, part := range parts {
		of := part.from
		if of&unread != 0 && t.torn || part.value == nil && of == 0 && t.writes() {
			of |= written
		}
		if of&absent != 0 && !isCollection(value) && (t.torn || !t.isEntry(part.value, value)) {
			of = of&^absent | written
		}
		from |= of
	}
	return t.judge(value, from)
}

// writes is whether the node puts a text together of all its parts.
func (t *tracer) writes() bool {
	if sum, ok := t.node.(binaryNode); ok {
		return sum.op == "+"
	}
	_, ok := t.node.(templateNode)
	return ok
}

// throughFunction are the calls whose value is made of what their function answers. ""
// is that of a function the expression has a name for.
var throughFunction = map[string]bool{"map": true, "flatMap": true, "reduce": true, "": true}

func methodName(call callNode) string {
	method, _ := call.callee.(memberNode)
	return method.name
}

// judge is an origin once the value is known: a text that came out empty is not there, and
// a list that has no gap any more was made without what is missing.
func (t *tracer) judge(value any, from origin) origin {
	if number, isNumber := value.(float64); IsUndefined(value) || isNumber && math.IsNaN(number) {
		return absent
	}
	if from&^replaced == 0 {
		return from
	}
	if isAbsent(value) {
		return absent
	}
	whole := isCollection(value)
	if from&absent != 0 && !(whole && t.hasGap(value, 0)) {
		from = from&^absent | replaced
	}
	if from&unread != 0 && !whole {
		from = from&^unread | present
	}
	return from
}

// standIn is the origin of what an expression has for a value that is not there.
func standIn(value, instead part) origin {
	if instead.from != 0 || value.from == 0 || !isAbsent(instead.value) {
		return instead.from
	}
	if _, isText := instead.value.(string); isText {
		return replaced
	}
	return absent
}

// settled is the origin of a part that is put into a list or an object.
func (t *tracer) settled(p part) origin {
	if p.from&unread == 0 {
		return p.from
	}
	if t.hasGap(p.value, 0) {
		return p.from&^unread | present | absent
	}
	return p.from&^unread | present
}

// fieldsFrom is the origin of an object with a `...value` or a `[name]` in it.
func (t *tracer) fieldsFrom(object objectPartsNode, parts []part) origin {
	from := origin(0)
	for _, field := range object.parts {
		if field.computed != nil {
			if parts[0].from&absent != 0 {
				from |= written
			}
			parts = parts[1:]
		}
		of := t.settled(parts[0])
		if field.spread && of&absent != 0 && isAbsent(parts[0].value) {
			// It leaves nothing behind, which `...($json.a && {…})` says and `...$json.a` does not.
			of = written
			if guard, ok := field.value.(binaryNode); ok && guard.op == "&&" {
				of = replaced
			}
		}
		from |= of
		parts = parts[1:]
	}
	return from
}

// given is the origins of all there is for the innermost node so far.
func (t *tracer) given() origin {
	from := origin(0)
	for _, part := range t.parts[t.first:] {
		from |= part.from
	}
	return from
}

// answered notes that the last part is what a function answered for the innermost node.
func (t *tracer) answered() {
	call, _ := t.node.(callNode)
	method := methodName(call)
	if callbackMethods[method] && !throughFunction[method] {
		// filter() and the like only look at it.
		t.parts = t.parts[:len(t.parts)-1]
		return
	}
	answer := t.last()
	answer.answer = true
	if before := len(t.parts) - 2; before >= t.first && t.parts[before].answer {
		if method != "reduce" {
			answer.from |= t.parts[before].from
		}
		t.parts = t.parts[:before+1]
	}
	t.parts[len(t.parts)-1] = answer
}

// ran is answered for one of the language's own functions: `.map(String)`.
func (t *tracer) ran(args []any, value any) {
	given := part{from: t.given()}
	if len(args) > 0 {
		given.value = args[0]
		given.from = t.judge(given.value, given.from)
	}
	inner := tracer{parts: []part{given}}
	t.parts = append(t.parts, part{value: value, from: inner.made(value)})
	t.looked += inner.looked
	t.answered()
}

// originOf is the origin of what a name stands for.
func (e *evaluator) originOf(name string) origin {
	for here := e.vars; here != nil; here = here.parent {
		if slices.Contains(here.params, name) {
			if from, found := here.origins[name]; found {
				return from
			}
			return here.origins[""]
		}
	}
	if strings.HasPrefix(name, "$") && name != "$now" && name != "$today" {
		return unread
	}
	return 0
}

// note gives names of a scope the origin of the last part.
func (t *tracer) note(here *scope, names []string) {
	if here.origins == nil {
		here.origins = map[string]origin{}
	}
	for _, name := range names {
		here.origins[name] = t.last().from
	}
}

// isAbsent reports a value that says nothing.
func isAbsent(value any) bool {
	switch typed := value.(type) {
	case nil, undefinedValue:
		return true
	case float64:
		return math.IsNaN(typed)
	case string:
		return strings.TrimSpace(typed) == ""
	}
	return false
}

func isCollection(value any) bool {
	switch value.(type) {
	case []any, map[string]any, inputSource, envSource:
		return true
	}
	return false
}

// hasGap reports a value that is not there, also in a list or an object. An empty list is a
// value.
func (t *tracer) hasGap(value any, depth int) bool {
	t.looked++
	switch typed := value.(type) {
	case []any:
		return depth < 1000 && slices.ContainsFunc(typed, func(entry any) bool { return t.hasGap(entry, depth+1) })
	case map[string]any:
		for _, entry := range typed {
			if depth < 1000 && t.hasGap(entry, depth+1) {
				return true
			}
		}
		return false
	}
	return isAbsent(value)
}

// isEntry reports a value that was picked from a list and not made of it.
func (t *tracer) isEntry(list, value any) bool {
	entries, _ := list.([]any)
	t.looked += len(entries)
	return slices.ContainsFunc(entries, func(entry any) bool { return strictlyEqual(entry, value) })
}
