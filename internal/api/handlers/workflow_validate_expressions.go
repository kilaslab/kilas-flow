package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// expressionDiagnostics reports the expressions in a document that cannot do
// what their author meant, whatever item reaches them: a template that does
// not parse, which fails on every item, one that reads a name that means
// nothing (`{{ $foo.x }}`, `{{ foo }}`) or calls a function that never
// answers, and one that names a node the workflow does not have. `$('Name')` and `$items('Name')` fail on such a
// name; the legacy `$node["Name"]` reads nothing from it, which is no better.
// Each names the node and the parameter, by the label the editor shows
// (`Fields to Set → x`).
//
// A meaningless name that only some items get to, such as the right side of
// `{{ $json.a || foo }}`, is a warning instead: the workflow may have run for
// a year without reaching it, so calling the document invalid would be wrong,
// and saying nothing hides why the first item without an `a` will fail.
//
// The rest are blocking, like a Go Code node that does not compile, and like that
// check they belong to the dry run alone, not to the compiler. The compiler
// runs on every production run, so a rule added there would turn a workflow
// whose rarely-taken branch reads a deleted node into one that refuses every
// run, and would refuse a manual run of one node while another is half-typed.
//
// A node that exists but is not upstream of the reader is not reported:
// `$('Name')` reads whatever that node produced earlier in the run, which a
// tool of an agent, a node after a Merge or one reached by a loop can do
// without being upstream in the drawn graph. Whether it ran is the run's to
// say, and the run says it ("did not run before this one").
//
// A disabled node is skipped, because it never evaluates its parameters. Only
// expression markers are read, so a Code node's source is not.
func expressionDiagnostics(document workflow.Document, catalog workflow.Catalog) ([]n8n.ImportIssue, []ValidationWarning) {
	names := make(map[string]bool, len(document.Nodes))
	for _, candidate := range document.Nodes {
		names[candidate.Name] = true
	}
	var diagnostics []n8n.ImportIssue
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Disabled {
			continue
		}
		var label func(path []any) string
		if definition, found := catalog.Lookup(candidate.Type, candidate.TypeVersion); found && definition.ParameterLabel != nil {
			// A label only dresses the diagnostic, so a labeller that panics
			// costs the label and the stored path is reported instead.
			label = func(path []any) (named string) {
				defer func() {
					if recover() != nil {
						named = ""
					}
				}()
				return definition.ParameterLabel(candidate.Parameters, candidate.TypeVersion, path)
			}
		}
		for _, site := range expression.ParameterExpressions(candidate.Parameters) {
			parameter := expression.PathString(site.Path)
			if label != nil {
				if named := label(site.Path); named != "" {
					parameter = named
				}
			}
			issue := func(reason string) n8n.ImportIssue {
				return n8n.ImportIssue{
					Severity: n8n.SeverityBlocking,
					NodeID:   candidate.ID,
					NodeName: candidate.Name,
					Field:    parameterPointer(index, site.Path),
					Reason:   fmt.Sprintf("node %q: parameter %q: %s", candidate.Name, parameter, reason),
				}
			}
			if site.Err != nil {
				diagnostics = append(diagnostics, issue(site.Err.Error()))
				continue
			}
			unresolved := site.Unresolved
			if key, _ := site.Path[0].(string); !nodes.ReadsPages(candidate.Type, key) {
				unresolved = append(unresolved, site.PageNames...)
			}
			for _, name := range unresolved {
				found := issue(name.Reason)
				if name.Always {
					diagnostics = append(diagnostics, found)
					continue
				}
				warnings = append(warnings, ValidationWarning{
					NodeID: found.NodeID, Field: found.Field,
					Reason: found.Reason + " (the node fails for an item that gets to this part of the expression)",
				})
			}
			for _, name := range site.NodeNames {
				if !names[name] {
					diagnostics = append(diagnostics, issue(fmt.Sprintf("no node named %q in this workflow", name)))
				}
			}
		}
	}
	return diagnostics, warnings
}

// textExpressionWarnings names each {{ $json… }} that was written as plain text. A
// filter compares the braces themselves then, so no item matches, and a message goes
// out with them in it. It is a warning because a text may hold braces on purpose. The
// text is not repeated: a header can have a key in front of its expression, and a
// warning ends up in a log.
func textExpressionWarnings(document workflow.Document, catalog workflow.Catalog) []ValidationWarning {
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		if candidate.Disabled {
			continue
		}
		for _, site := range n8n.TextExpressions(catalog, candidate) {
			parameter := expression.PathString(site.Path)
			if definition, found := catalog.Lookup(candidate.Type, candidate.TypeVersion); found && definition.ParameterLabel != nil {
				if named := definition.ParameterLabel(candidate.Parameters, candidate.TypeVersion, site.Path); named != "" {
					parameter = named
				}
			}
			warnings = append(warnings, ValidationWarning{
				NodeID: candidate.ID, Field: parameterPointer(index, site.Path),
				Reason: fmt.Sprintf("node %q: parameter %q holds {{ }} as plain text, so it is used as it is written and never evaluated. "+
					"To have its value, write {\"mode\":\"expression\",\"value\":\"…\"} with the text in it", candidate.Name, parameter),
			})
		}
	}
	return warnings
}

// unreadTextWarnings names each text in an on/off or a number setting that is no such
// value: the step runs as if nobody had set it. The text is not repeated.
func unreadTextWarnings(document workflow.Document, catalog workflow.Catalog) []ValidationWarning {
	var warnings []ValidationWarning
	for index, candidate := range document.Nodes {
		definition, found := catalog.Lookup(candidate.Type, candidate.TypeVersion)
		if candidate.Disabled || !found || definition.UnreadTexts == nil {
			continue
		}
		for _, unread := range definition.UnreadTexts(candidate.Parameters) {
			parameter := expression.PathString(unread.Path)
			if definition.ParameterLabel != nil {
				if named := definition.ParameterLabel(candidate.Parameters, candidate.TypeVersion, unread.Path); named != "" {
					parameter = named
				}
			}
			warnings = append(warnings, ValidationWarning{
				NodeID: candidate.ID, Field: parameterPointer(index, unread.Path),
				Reason: fmt.Sprintf("node %q: parameter %q takes %s and holds another text, so it may count as not set", candidate.Name, parameter, unread.Takes),
			})
		}
	}
	return warnings
}

// parameterPointer is the JSON pointer to a place in node index's parameters.
func parameterPointer(index int, path []any) string {
	var builder strings.Builder
	builder.WriteString("/nodes/")
	builder.WriteString(strconv.Itoa(index))
	builder.WriteString("/parameters")
	for _, step := range path {
		builder.WriteByte('/')
		switch typed := step.(type) {
		case int:
			builder.WriteString(strconv.Itoa(typed))
		case string:
			builder.WriteString(strings.NewReplacer("~", "~0", "/", "~1").Replace(typed))
		}
	}
	return builder.String()
}
