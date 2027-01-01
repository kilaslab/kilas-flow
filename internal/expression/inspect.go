package expression

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file reads expressions without running them, for a caller that checks
// a workflow before it runs: `POST /workflows/validate`, and through it
// `kilasflow workflow validate`. What it reports is what evaluation would
// fail on no matter which item arrives — a template that does not parse, a
// name that means nothing — and the node names a template reads, which only
// the caller can check against the workflow.

// Inspection is what one template reads, found by parsing it.
type Inspection struct {
	// NodeNames are the nodes the template names by a literal: `$('Name')`,
	// `$items('Name')`, `$node["Name"]` and `$node.Name`, in the order
	// written and each once. A name built at run time — `$('Row ' + n)`, a
	// template literal with a `${…}` — is not a literal and is not listed.
	NodeNames []string
	// Unresolved are the names the template reads, and the functions it
	// calls, that fail whatever item and node they are evaluated for, in the
	// order written and each once.
	Unresolved []UnresolvedName
	// PageRoot is a root the template reads that only the page settings of an
	// HTTP Request have (see Context.Page), or "". The caller knows whether the
	// template is one of those.
	PageRoot string
}

// UnresolvedName is a name no evaluation can give a value to.
type UnresolvedName struct {
	Name string
	// Reason is the error evaluation returns for it, and what to write
	// instead when the name means nothing at all.
	Reason string
	// Always is whether every evaluation of the template reads the name. It
	// is false for one behind `&&`, `||`, `??`, `?.[…]`, a side of a `?:` or
	// in the body of an arrow function: a template such as
	// `{{ $json.a || foo }}` works for as long as nothing gets that far.
	Always bool
}

// Inspect parses every `{{ … }}` segment of a template without evaluating it.
//
// The error is the one evaluation would return for the first segment that
// does not parse, which every item reaching the parameter would hit: a
// missing `}}`, broken syntax, or a call to a function that is not on the
// allowlist (calls resolve at parse time). A template that parses can still
// read a name that means nothing (Unresolved), or fail on a particular item;
// the second is not decidable here.
func Inspect(template string) (Inspection, error) {
	segments, err := split(template)
	if err != nil {
		return Inspection{}, err
	}
	var inspection Inspection
	seen := map[string]bool{}
	unresolved := map[string]int{}
	for _, segment := range segments {
		if !segment.isExpression {
			continue
		}
		parsed, err := parseExpression(segment.text)
		if err != nil {
			return Inspection{}, err
		}
		walker := nameWalker{bound: map[string]int{}, always: true}
		walker.found = func(name string) {
			if !seen[name] {
				seen[name] = true
				inspection.NodeNames = append(inspection.NodeNames, name)
			}
		}
		walker.page = func(root string) {
			if inspection.PageRoot == "" {
				inspection.PageRoot = root
			}
		}
		walker.unresolved = func(found UnresolvedName) {
			if at, listed := unresolved[found.Name]; listed {
				inspection.Unresolved[at].Always = inspection.Unresolved[at].Always || found.Always
				return
			}
			unresolved[found.Name] = len(inspection.Unresolved)
			inspection.Unresolved = append(inspection.Unresolved, found)
		}
		walker.walk(parsed)
	}
	return inspection, nil
}

// ExpressionSite is one expression marker in a node's parameter tree.
type ExpressionSite struct {
	// Path is where the marker sits: the parameter's key, then the keys and
	// list positions below it, as ParameterError carries it.
	Path []any
	// Template is the marker's text.
	Template string
	Inspection
	// Err is why the template does not parse, or nil.
	Err error
}

// ParameterExpressions inspects every expression marker in a parameter tree,
// in a stable order: keys sorted at each level, list entries in order.
//
// Only the explicit marker `{"mode":"expression","value":"…"}` is read, which
// is what Resolve evaluates. A fixed string holding `{{ }}` is data, and so is
// a Code node's source: neither is an expression, and reporting either would
// flag text that never runs as one.
func ParameterExpressions(parameters map[string]any) []ExpressionSite {
	var sites []ExpressionSite
	for _, key := range sortedKeys(parameters) {
		collectSites(parameters[key], []any{key}, &sites)
	}
	return sites
}

func collectSites(value any, path []any, sites *[]ExpressionSite) {
	if IsExpression(value) {
		template, _ := value.(map[string]any)[valueKey].(string)
		inspection, err := Inspect(template)
		*sites = append(*sites, ExpressionSite{Path: path, Template: template, Inspection: inspection, Err: err})
		return
	}
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range sortedKeys(typed) {
			collectSites(typed[key], appendPath(path, key), sites)
		}
	case []any:
		for index, nested := range typed {
			collectSites(nested, appendPath(path, index), sites)
		}
	}
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// anywhere is an evaluation in the most permissive place a workflow has: a
// Human Review node, asked about a tool call, in a parameter an agent fills, and
// the page settings of an HTTP Request.
// What fails even here fails in every node. The roots of a node pack's own
// templates (AllowRouting) are left out, because an author's parameters are
// never evaluated with them, not even a pack node's.
//
// Asking the evaluator itself is the point: a root, a global or a function
// added there is known here with no second list to keep.
var anywhere = Context{AllowFromAI: true, Tool: map[string]any{}, Page: &Page{}}

// unresolvable is why a name that is read never has a value, or "".
func unresolvable(name string) string {
	place := anywhere
	asked := evaluator{ctx: &place}
	_, err := asked.identifier(name)
	if err == nil {
		return ""
	}
	var unknown unknownNameError
	if !errors.As(err, &unknown) {
		return err.Error()
	}
	if first, _ := utf8.DecodeRuneInString(name); first != '$' && !unicode.IsUpper(first) {
		return fmt.Sprintf("%s; to read a field of the item, write $json.%s", err, name)
	}
	var known []string
	if strings.HasPrefix(name, "$") {
		for _, root := range Roots() {
			if !IsCallableRoot(root) {
				known = append(known, root)
			}
		}
	} else {
		for global := range globals {
			known = append(known, global)
		}
		sort.Strings(known)
	}
	return fmt.Sprintf("%s; an expression can read %s", err, strings.Join(known, ", "))
}

// nameWalker carries the arrow parameters in scope through a walk, because a
// parameter can shadow a root: in `$input.all().map($node => $node.json.a)`,
// `$node.json` reads the item the arrow was given, not a node named "json".
//
// Only `$node` is read through the scope, matching the evaluator: a bare name
// is looked up in the arrows' parameters before the roots, but `$('Name')`
// and `$items('Name')` are resolved as node reads whatever is bound, so they
// are reported even inside an arrow whose parameter is spelled `$` or
// `$items`.
type nameWalker struct {
	found      func(string)
	unresolved func(UnresolvedName)
	page       func(string)
	// always is whether every evaluation reaches the part being walked.
	always bool
	// bound counts the enclosing arrows binding each parameter name.
	bound map[string]int
}

// readsNodeRoot reports whether tree is the `$node` root itself, rather than
// an arrow parameter spelled the same.
func (walker nameWalker) readsNodeRoot(tree node) bool {
	if member, ok := tree.(memberNode); ok && member.name == "$node" {
		// $item(0).$node["Name"]
		call, isCall := member.object.(callNode)
		return isCall && callName(call.callee) == "$item"
	}
	root, ok := tree.(identNode)
	return ok && root.name == "$node" && walker.bound["$node"] == 0
}

// binds reports whether an enclosing arrow has a parameter of that name.
func (walker nameWalker) binds(name string) bool { return walker.bound[name] > 0 }

// report lists a name that has no value, for the reason given; none is none.
func (walker nameWalker) report(name, reason string) {
	if reason != "" && walker.bound[name] == 0 {
		walker.unresolved(UnresolvedName{Name: name, Reason: reason, Always: walker.always})
	}
}

// maybe walks a part that only some evaluations reach.
func (walker nameWalker) maybe(tree node) {
	walker.always = false
	walker.walk(tree)
}

// walkCallee reads what a call calls. A bare name is a function rather than a
// value, and so is a member of a namespace such as Math; anything else is an
// ordinary value whose method is looked up when it runs.
func (walker nameWalker) walkCallee(callee node) {
	switch typed := callee.(type) {
	case identNode:
		if _, err := globalFunction(typed.name); err != nil {
			walker.report(typed.name, err.Error())
		}
		return
	case memberNode:
		if owner, ok := typed.object.(identNode); ok && walker.bound[owner.name] == 0 {
			if namespace, ok := globals[owner.name].(namespaceValue); ok {
				if _, err := namespace.function(typed.name); err != nil {
					walker.report(owner.name+"."+typed.name, err.Error())
				}
				return
			}
		}
	}
	walker.walk(callee)
}

func (walker nameWalker) walk(tree node) {
	switch typed := tree.(type) {
	case identNode:
		if slices.Contains(pageRoots, typed.name) && !walker.binds(typed.name) {
			walker.page(typed.name)
		}
		walker.report(typed.name, unresolvable(typed.name))
	case nodeRefNode:
		if name, ok := literalText(typed.name); ok {
			walker.found(name)
		}
		walker.walk(typed.name)
	case callNode:
		if root, ok := typed.callee.(identNode); ok && root.name == "$items" && len(typed.args) > 0 {
			if name, ok := literalText(typed.args[0]); ok {
				walker.found(name)
			}
		}
		walker.walkCallee(typed.callee)
		for index, argument := range typed.args {
			name, _, err := namedCallback(typed, index, walker.binds)
			switch {
			case name == "":
				walker.walk(argument)
			case err != nil:
				reached := walker
				if method, ok := typed.callee.(memberNode); ok && method.optional {
					reached.always = false
				}
				reached.report(name, err.Error())
			}
		}
	case indexNode:
		if walker.readsNodeRoot(typed.object) {
			if name, ok := literalText(typed.index); ok {
				walker.found(name)
			}
		}
		walker.walk(typed.object)
		if typed.optional {
			walker.maybe(typed.index)
			return
		}
		walker.walk(typed.index)
	case memberNode:
		if walker.readsNodeRoot(typed.object) {
			walker.found(typed.name)
		}
		walker.walk(typed.object)
	case unaryNode:
		walker.walk(typed.operand)
	case binaryNode:
		walker.walk(typed.left)
		switch typed.op {
		case "&&", "||", "??":
			walker.maybe(typed.right)
		default:
			walker.walk(typed.right)
		}
	case conditionalNode:
		walker.walk(typed.test)
		walker.maybe(typed.then)
		walker.maybe(typed.otherwise)
	case arrayNode:
		for _, element := range typed.elements {
			walker.walk(element)
		}
	case objectNode:
		for _, value := range typed.values {
			walker.walk(value)
		}
	case templateNode:
		for _, expression := range typed.exprs {
			walker.walk(expression)
		}
	case arrowNode:
		for _, param := range typed.params {
			walker.bound[param]++
		}
		walker.maybe(typed.body)
		for _, param := range typed.params {
			walker.bound[param]--
		}
	case spreadNode:
		walker.walk(typed.value)
	default:
		walker.walkPart(tree)
	}
}

// within walks something with more names in scope.
func (walker nameWalker) within(names []string, walk func()) {
	for _, name := range names {
		walker.bound[name]++
	}
	walk()
	for _, name := range names {
		walker.bound[name]--
	}
}

// walkPart is walk for the nodes that few expressions have (see syntax.go).
func (walker nameWalker) walkPart(tree node) {
	switch typed := tree.(type) {
	case listPartsNode:
		for _, element := range typed.elements {
			walker.walk(element)
		}
	case objectPartsNode:
		for _, part := range typed.parts {
			if part.computed != nil {
				walker.walk(part.computed)
			}
			walker.walk(part.value)
		}
	case typeofNode:
		// A name that means nothing is undefined there, and no error.
		if name, ok := typed.operand.(identNode); !ok || strings.HasPrefix(name.name, "$") {
			walker.walk(typed.operand)
		}
	case newDateNode:
		for _, argument := range typed.args {
			walker.walk(argument)
		}
	case newPatternNode:
		for _, argument := range typed.args {
			walker.walk(argument)
		}
	case setNode:
		walker.walk(typed.values)
	case arrayOfNode:
		walker.walk(typed.length)
	case apartNode:
		walker.within(typed.names, func() {
			for _, pattern := range typed.patterns {
				pattern.walk(walker.maybe)
			}
			walker.walk(typed.body)
		})
	case *blockNode:
		walker.within(typed.names, func() {
			for _, statement := range typed.statements {
				walker.maybe(statement)
			}
		})
	case declareNode:
		walker.walk(typed.value)
		typed.to.walk(walker.maybe)
	case returnNode:
		walker.walk(typed.value)
	case changeNode:
		walker.walk(typed.call)
	case ifNode:
		walker.walk(typed.test)
		for _, branch := range []node{typed.then, typed.otherwise} {
			if branch != nil {
				walker.maybe(branch)
			}
		}
	}
}

// literalText is the text of a string literal, or of a template literal with
// no interpolation in it.
func literalText(tree node) (string, bool) {
	switch typed := tree.(type) {
	case literalNode:
		text, ok := typed.value.(string)
		return text, ok
	case templateNode:
		if len(typed.exprs) == 0 && len(typed.texts) == 1 {
			return typed.texts[0], true
		}
	}
	return "", false
}
