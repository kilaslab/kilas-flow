package expression

import (
	"math"
	"strings"
)

// lacks notes, for Context.Missing, that value went into a text and is not there.
// from is where the value was written, or nil. An empty text counts too, unless the
// author wrote it: `$json.draft ? '-draft' : ”` leaves nothing out.
func (e *evaluator) lacks(value any, from node) {
	if e.ctx.Missing == nil {
		return
	}
	switch typed := value.(type) {
	case nil, undefinedValue:
		*e.ctx.Missing = true
	case float64:
		*e.ctx.Missing = *e.ctx.Missing || math.IsNaN(typed)
	case string:
		*e.ctx.Missing = *e.ctx.Missing || from != nil && strings.TrimSpace(typed) == "" && !writesText(from)
	}
}

func writesText(from node) bool {
	switch typed := from.(type) {
	case literalNode:
		return true
	case conditionalNode:
		return writesText(typed.then) || writesText(typed.otherwise)
	}
	return false
}

// dropsMember is lacks for an object that is handed back or written as JSON, which
// leaves a member out whose value is not there.
func (ctx *Context) dropsMember(value any) {
	if ctx.Missing == nil || *ctx.Missing {
		return
	}
	switch typed := value.(type) {
	case undefinedValue:
		*ctx.Missing = true
	case map[string]any:
		for _, member := range typed {
			ctx.dropsMember(member)
		}
	case []any:
		for _, entry := range typed {
			ctx.dropsMember(entry)
		}
	}
}

// OnlyText reports whether the body of an expression puts a text together in which every
// value that is not written there is missing: 'wa-' + $json.phone for an item without a
// phone is "wa-undefined", as it is for the next one.
func OnlyText(body string, ctx Context) bool {
	tree, err := parsed.get(body)
	if err != nil {
		return false
	}
	all := newEvaluation(&ctx)
	defer all.leave()
	values, missing := 0, 0
	for parts := []node{tree}; len(parts) > 0; {
		part := parts[len(parts)-1]
		parts = parts[:len(parts)-1]
		switch typed := part.(type) {
		case binaryNode:
			if typed.op == "+" {
				parts = append(parts, typed.left, typed.right)
				continue
			}
			if (typed.op == "||" || typed.op == "??") && writesText(typed.right) {
				return false // What to use without the value is written there.
			}
		case templateNode:
			parts = append(parts, typed.exprs...)
			continue
		}
		if writesText(part) {
			continue
		}
		values++
		all.leave()
		all.engine = evaluator{ctx: &all.ctx}
		value, err := all.engine.eval(part)
		if err != nil || all.refusal() != nil {
			return false
		}
		if text, isText := value.(string); isNullish(value) || isText && strings.TrimSpace(text) == "" {
			missing++
		}
	}
	return values > 0 && missing == values
}
