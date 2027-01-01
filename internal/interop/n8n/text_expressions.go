package n8n

import (
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// TextExpression is an expression that was written as plain text, where the node
// would have evaluated it with the mark.
type TextExpression struct {
	// Path is where it is in the node's parameters.
	Path []any
	Text string
}

// evaluatesBraces are the node types that evaluate a {{ }} without the mark too, in
// every text they have. The editor has the same list (written-as-text.ts).
var evaluatesBraces = nodeTypeSet(
	nodes.GmailNodeType, nodes.GmailToolNodeType, nodes.GoogleSheetsNodeType, nodes.GoogleSheetsToolNodeType,
	nodes.GoogleDriveNodeType, nodes.AirtableNodeType, nodes.AirtableToolNodeType, nodes.MicrosoftExcelNodeType,
	nodes.MicrosoftOutlookNodeType, nodes.SlackNodeType, nodes.SlackToolNodeType, nodes.DiscordNodeType,
	nodes.WhatsAppNodeType, nodes.VectorStorePineconeNodeType, nodes.GitHubNodeType, nodes.NotionNodeType,
	nodes.LinkedInNodeType, nodes.RedditNodeType, nodes.SupabaseNodeType, nodes.SupabaseToolNodeType,
	nodes.WordPressNodeType, nodes.FacebookGraphAPINodeType, nodes.HackerNewsNodeType, nodes.OpenWeatherMapNodeType,
	nodes.KilasFlowNodeType, nodes.APITemplateIoNodeType, nodes.CodingAgentNodeType, nodes.ExecutionDataNodeType,
	nodes.StopAndErrorNodeType, nodes.RemoveDuplicatesNodeType,
)

// TextExpressions finds the texts in a node's parameters that hold a {{ }} reading
// something only an expression knows ($json, $now) and that lack the expression mark,
// so the node takes the braces for what was written.
//
// It is for a hint, so it leaves out every place where text may be meant: programs,
// boxes of field names, notes, text without such a name ("Hi {{name}}" is some other
// service's template), what the node reads without evaluating anything, and a trigger,
// which has no item yet. A parameter that the node does not show does not count.
func TextExpressions(catalog workflow.Catalog, candidate workflow.Node) []TextExpression {
	definitions, answers := catalog.(operationCatalog)
	if !answers || candidate.Type == nodes.StickyNoteNodeType || evaluatesBraces[candidate.Type] {
		return nil
	}
	definition, found := definitions.Resolve(candidate.Type, candidate.TypeVersion)
	if !found || slices.Contains(definition.Group, node.GroupTrigger) {
		return nil
	}
	var sites []TextExpression
	filled := property.WithDefaults(definition.Parameters, candidate.Parameters)
	for _, declared := range definition.Parameters {
		value, stored := candidate.Parameters[declared.Key]
		if !stored || keptAsWritten(candidate, declared.Key) || !property.VisibleProperty(declared, filled, candidate.TypeVersion.String()) {
			continue
		}
		sites = append(sites, textExpressionsIn(declared, value, []any{declared.Key})...)
	}
	if readsMarkedText[candidate.Type] {
		sites = slices.DeleteFunc(sites, func(site TextExpression) bool { return isMarkedExpression(site.Text) })
	}
	return sites
}

func textExpressionsIn(declared node.PropertyDefinition, value any, path []any) []TextExpression {
	if expression.IsExpression(value) || declared.Kind == node.PropertyNotice {
		return nil
	}
	if options := declared.TypeOptions; options != nil &&
		(options.Password || options.FieldNames != "" || options.Editor == node.EditorCode || options.Editor == node.EditorJSONSchema) {
		return nil
	}
	switch declared.Kind {
	case node.PropertyCollection:
		return textExpressionsInRows(declared.Fields, value, path)
	case node.PropertyFixedCollection:
		var sites []TextExpression
		groups, _ := value.(map[string]any)
		for _, group := range declared.Groups {
			sites = append(sites, textExpressionsInRows(group.Fields, groups[group.Key], append(slices.Clone(path), group.Key))...)
		}
		return sites
	}
	return bracedTexts(value, path)
}

// textExpressionsInRows looks in the fields of one object, or of each in a list.
func textExpressionsInRows(fields []node.PropertyDefinition, value any, path []any) []TextExpression {
	var sites []TextExpression
	switch typed := value.(type) {
	case []any:
		for index, row := range typed {
			sites = append(sites, textExpressionsInRows(fields, row, append(slices.Clone(path), index))...)
		}
	case map[string]any:
		if expression.IsExpression(typed) {
			return nil
		}
		for _, field := range fields {
			if inner, stored := typed[field.Key]; stored {
				sites = append(sites, textExpressionsIn(field, inner, append(slices.Clone(path), field.Key))...)
			}
		}
	}
	return sites
}

// bracedTexts looks in a value as it is stored: the rows of a filter or of Edit Fields,
// a header's text, a column's value.
func bracedTexts(value any, path []any) []TextExpression {
	var sites []TextExpression
	switch typed := value.(type) {
	case string:
		if nodes.HoldsExpression(typed) {
			sites = append(sites, TextExpression{Path: path, Text: typed})
		}
	case []any:
		for index, inner := range typed {
			sites = append(sites, bracedTexts(inner, append(slices.Clone(path), index))...)
		}
	case map[string]any:
		if expression.IsExpression(typed) {
			return nil
		}
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			// What a picker showed for the value beside it, which nothing runs.
			if !strings.HasPrefix(key, "cachedResult") {
				sites = append(sites, bracedTexts(typed[key], append(slices.Clone(path), key))...)
			}
		}
	}
	return sites
}
