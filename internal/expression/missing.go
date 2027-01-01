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
