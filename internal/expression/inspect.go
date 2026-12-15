package expression

import (
	"sort"
)

// This file reads expressions without running them, for a caller that checks
// a workflow before it runs: `POST /workflows/validate`, and through it
// `kilasflow workflow validate`. What it reports is what evaluation would
// fail on no matter which item arrives — a template that does not parse — and
// the node names a template reads, which only the caller can check against
// the workflow.

// Inspection is what one template reads, found by parsing it.
type Inspection struct {
	// NodeNames are the nodes the template names by a literal: `$('Name')`,
	// `$items('Name')`, `$node["Name"]` and `$node.Name`, in the order
	// written and each once. A name built at run time — `$('Row ' + n)`, a
	// template literal with a `${…}` — is not a literal and is not listed.
	NodeNames []string
}

// Inspect parses every `{{ … }}` segment of a template without evaluating it.
//
// The error is the one evaluation would return for the first segment that
// does not parse, which every item reaching the parameter would hit: a
// missing `}}`, broken syntax, or a call to a function that is not on the
// allowlist (calls resolve at parse time). A template that parses can still
// fail on a particular item; that is not decidable here.
func Inspect(template string) (Inspection, error) {
	segments, err := split(template)
	if err != nil {
		return Inspection{}, err
	}
	var inspection Inspection
	seen := map[string]bool{}
	for _, segment := range segments {
		if !segment.isExpression {
			continue
		}
		parsed, err := parseExpression(segment.text)
		if err != nil {
			return Inspection{}, err
		}
		walkNodeNames(parsed, func(name string) {
			if !seen[name] {
				seen[name] = true
				inspection.NodeNames = append(inspection.NodeNames, name)
			}
		})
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

// walkNodeNames calls found for every literal node name a tree reads.
func walkNodeNames(tree node, found func(string)) {
	walker := nameWalker{found: found, bound: map[string]int{}}
	walker.walk(tree)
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
	found func(string)
	// bound counts the enclosing arrows binding each parameter name.
	bound map[string]int
}

// readsNodeRoot reports whether tree is the `$node` root itself, rather than
// an arrow parameter spelled the same.
func (walker nameWalker) readsNodeRoot(tree node) bool {
	root, ok := tree.(identNode)
	return ok && root.name == "$node" && walker.bound["$node"] == 0
}

func (walker nameWalker) walk(tree node) {
	switch typed := tree.(type) {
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
		walker.walk(typed.callee)
		for _, argument := range typed.args {
			walker.walk(argument)
		}
	case indexNode:
		if walker.readsNodeRoot(typed.object) {
			if name, ok := literalText(typed.index); ok {
				walker.found(name)
			}
		}
		walker.walk(typed.object)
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
		walker.walk(typed.right)
	case conditionalNode:
		walker.walk(typed.test)
		walker.walk(typed.then)
		walker.walk(typed.otherwise)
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
		walker.walk(typed.body)
		for _, param := range typed.params {
			walker.bound[param]--
		}
	case spreadNode:
		walker.walk(typed.value)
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
