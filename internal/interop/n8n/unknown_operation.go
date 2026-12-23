package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An n8n app node does one of several things, and its resource and operation
// say which. A node that names one its KilasFlow node does not have must not
// import as that node: it would activate, and do another thing than its author
// chose or fail on its first run. The case that hurts is a send and wait
// imported as a plain send. It mostly failed for want of a message to send,
// but with a body left over from an earlier setting that went out in place of
// the question, and the run carried on as if it had been approved.
//
// Most mappings refuse such a node themselves (refuseKilas), in words of their
// own. This is the rule for every one that does not, held against the target
// node's own definition rather than a list per mapping, so a mapping or a pack
// added later is covered without anybody remembering to.

// operationCatalog is implemented by a catalogue that can say which options a
// node's parameters offer. Optional, as n8nSourceCatalog is: a stub catalogue
// has no options to hold a node against.
type operationCatalog interface {
	Resolve(nodeType string, version workflow.TypeVersion) (node.Definition, bool)
}

// The catalogues a server imports with. One that stopped answering would turn
// the rule off without a word.
var (
	_ operationCatalog = (*node.Registry)(nil)
	_ operationCatalog = node.TenantView{}
)

// unknownOperation names the selector, resource or operation, whose value the
// imported node has no option for, and why the node cannot be imported as that
// type. An expression is let through: its value is only known per item, and
// the node checks it when it runs.
func unknownOperation(catalog workflow.Catalog, entry mapping, source Node, converted workflow.Node) (field, reason string) {
	definitions, answers := catalog.(operationCatalog)
	if !answers || entry.refusesUnknown {
		return "", ""
	}
	definition, found := definitions.Resolve(converted.Type, converted.TypeVersion)
	if !found {
		return "", ""
	}
	for _, key := range []string{"resource", "operation"} {
		value, isText := converted.Parameters[key].(string)
		if !isText || value == "" || entry.alsoRuns[value] {
			continue
		}
		offered, known := selectorOptions(definition, key)
		if len(offered) == 0 || known[value] {
			continue
		}
		reason := fmt.Sprintf("this %s node's %s is %q, which KilasFlow's %s node does not have", source.Type, key, value, definition.DisplayName)
		if len(offered) <= 12 {
			reason += " (it has " + strings.Join(offered, ", ") + ")"
		}
		return key, reason
	}
	return "", ""
}

// selectorOptions are the values a definition offers for one of its selectors,
// and none when it takes them from somewhere else, such as a list it loads.
func selectorOptions(definition node.Definition, key string) (offered []string, known map[string]bool) {
	known = map[string]bool{}
	for _, parameter := range definition.Parameters {
		if parameter.Key != key {
			continue
		}
		if len(parameter.Options) == 0 {
			return nil, nil
		}
		for _, option := range parameter.Options {
			value := fmt.Sprint(option.Value)
			if !known[value] {
				known[value] = true
				offered = append(offered, value)
			}
		}
	}
	return offered, known
}
