package n8n

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file is the net under the exporting translators, as lost_expressions.go
// is the one under the importing ones.
//
// A translator is written one parameter at a time, so a setting it does not
// know of it also does not report. What it did with one shows in what it wrote:
// a node exported again without the setting, and once more with its default,
// comes out the same three times when the setting had no part in it.

// writtenNode is a node as n8n gets it, and what was said about it.
type writtenNode struct {
	nodeType   string
	version    float64
	parameters map[string]any
	lossy      []Lossy
}

// writeNode translates a node through its mapping.
func writeNode(node workflow.Node, entry mapping, settings map[string]any) writtenNode {
	if node.Type == DateTimeNodeType || node.Type == DateTimeToolNodeType {
		node.Parameters = inWorkflowZone(node.Parameters, settings)
	}
	written := writtenNode{nodeType: entry.n8nType, version: exportVersion(entry, node)}
	if entry.toN8N == nil {
		return written
	}
	parameters, lossy := entry.toN8N(node)
	// A marker is this server's; one a translator copied inside a nested value
	// would reach n8n as an object with a mode. The parameters themselves are
	// never one, whatever they are called.
	written.parameters, written.lossy = make(map[string]any, len(parameters)), lossy
	for key, value := range parameters {
		// A setting nobody filled in is left out, as n8n leaves it: a null is no
		// default there, and an expression reads it as text.
		if value != nil {
			written.parameters[key] = toN8NTree(value)
		}
	}
	// No trigger of n8n's has a filter of this kind, and one copied with the
	// rest would be read by nobody.
	delete(written.parameters, triggerfilter.ParameterKey)
	return written
}

// withoutHiddenFields leaves out of a node's collections what its form does not
// show for the operation it runs: a field set for one operation stays stored when
// another is chosen, and the import refuses a file that sets one the operation
// does not take.
func withoutHiddenFields(exported workflow.Node, catalog workflow.Catalog) workflow.Node {
	definitions, answers := catalog.(operationCatalog)
	if !answers {
		return exported
	}
	definition, found := definitions.Resolve(exported.Type, exported.TypeVersion)
	if !found {
		return exported
	}
	version := exported.TypeVersion.String()
	filled := property.WithDefaults(definition.Parameters, exported.Parameters)
	for _, declared := range definition.Parameters {
		group, isGroup := exported.Parameters[declared.Key].(map[string]any)
		if declared.Kind != property.KindCollection || !isGroup || expression.IsExpression(group) || !property.VisibleProperty(declared, filled, version) {
			continue
		}
		beside := maps.Clone(filled)
		maps.Copy(beside, property.WithDefaults(declared.Fields, group))
		shown := maps.Clone(group)
		maps.DeleteFunc(shown, func(key string, _ any) bool {
			hidden := false
			for _, field := range declared.Fields {
				if field.Key == key {
					if property.VisibleProperty(field, beside, version) {
						return false
					}
					hidden = true
				}
			}
			return hidden
		})
		if len(shown) < len(group) {
			exported.Parameters = withSetting(exported.Parameters, declared.Key, shown, true)
		}
	}
	return exported
}

// unwrittenSettings names the settings somebody changed that the export neither
// wrote nor reported.
func unwrittenSettings(exported workflow.Node, written writtenNode, settings map[string]any, catalog workflow.Catalog) []Lossy {
	definitions, answers := catalog.(operationCatalog)
	if !answers {
		return nil
	}
	definition, found := definitions.Resolve(exported.Type, exported.TypeVersion)
	if !found {
		return nil
	}
	// sameWith reports whether the node goes out the same with other parameters.
	sameWith := func(parameters map[string]any) bool {
		other := exported
		other.Parameters = parameters
		entry, supported := exportMappingFor(other, catalog)
		return supported && reflect.DeepEqual(writeNode(other, entry, settings), written)
	}
	// A choice n8n cannot make is said to be one, and what belongs to it needs
	// no word of its own.
	for _, issue := range written.lossy {
		switch issue.Field {
		case "action":
			return nil
		case "operation", "respondWith":
			if issue.Severity != SeverityLossy {
				return nil
			}
		}
	}
	said := func(field string) bool {
		return slices.ContainsFunc(written.lossy, func(issue Lossy) bool { return issue.Field == field })
	}
	var lossy []Lossy
	check := func(field string, declared node.PropertyDefinition, value any, with func(value any, present bool) map[string]any) {
		if unsetSetting(declared, value) || said(field) || settingUnread(exported, field) ||
			holdsSetting(written.parameters, declared.Key, toN8NTree(value)) ||
			!sameWith(with(nil, false)) || declared.Default != nil && !expression.IsExpression(value) && !sameWith(with(declared.Default, true)) {
			return
		}
		if text, isText := value.(string); isText && declared.Kind == property.KindString && !sameWith(with(text+"_", true)) {
			// Another text would have gone out, so this one did, in the words
			// the default has too.
			return
		}
		lossy = append(lossy, Lossy{
			Severity: SeverityLossy, Field: field,
			Reason: fmt.Sprintf("%q was not written to the n8n node; set it there if you need it", declared.Label),
		})
	}
	version := exported.TypeVersion.String()
	filled := property.WithDefaults(definition.Parameters, exported.Parameters)
	shown := func(declared node.PropertyDefinition) bool {
		// The default of a field that is hidden itself may hide another, which
		// a form that skips the hidden one shows.
		return property.VisibleProperty(declared, filled, version) || property.VisibleProperty(declared, exported.Parameters, version)
	}
	for _, declared := range definition.Parameters {
		value, present := exported.Parameters[declared.Key]
		if !present || declared.Kind == property.KindNotice || !shown(declared) {
			continue
		}
		replaced := func(value any, present bool) map[string]any {
			return withSetting(exported.Parameters, declared.Key, value, present)
		}
		group, isGroup := value.(map[string]any)
		if declared.Kind != property.KindCollection || !isGroup || expression.IsExpression(value) {
			check(declared.Key, declared, value, replaced)
			continue
		}
		beside := maps.Clone(filled)
		maps.Copy(beside, property.WithDefaults(declared.Fields, group))
		for _, field := range declared.Fields {
			if nested, present := group[field.Key]; present && property.VisibleProperty(field, beside, version) {
				check(declared.Key+"."+field.Key, field, nested, func(value any, present bool) map[string]any {
					return replaced(withSetting(group, field.Key, value, present), true)
				})
			}
		}
	}
	return lossy
}

// settingUnread reports a setting that this node's form shows and that does
// nothing beside the others, or whose meaning n8n's node has anyway.
func settingUnread(exported workflow.Node, field string) bool {
	filled := func(key string) bool {
		value := exported.Parameters[key]
		return value != nil && value != ""
	}
	text := func(key string) string { return stringParameter(exported.Parameters, key) }
	if field == "toolName" && nodes.NormalizeToolName(exported.Name) == text(field) {
		// n8n calls a tool by the node's name.
		return true
	}
	switch exported.Type + " " + field {
	case "kilasflow.agent systemPrompt", "kilasflow.agentTool systemPrompt":
		return filled("systemMessage")
	case "kilasflow.memoryBuffer sessionId":
		return filled("sessionKey")
	case nodes.GmailNodeType + " messageFields", nodes.GmailToolNodeType + " messageFields", nodes.GmailTriggerNodeType + " messageFields":
		// n8n has one set of names, and the setting of an import is that one.
		return text(field) == gmailMessageFields
	case nodes.GmailNodeType + " simple", nodes.GmailToolNodeType + " simple":
		// n8n reads a draft in one way, which is this node's with Simplify off.
		return text("resource") == "draft" && exported.Parameters[field] == false
	case nodes.StopAndErrorNodeType + " errorObject":
		// The message comes first, and an object without one is an entry of its own.
		return true
	case nodes.OutputParserNodeType + " exampleJson":
		return text("schemaType") != ai.OutputSchemaExample
	case nodes.OutputParserNodeType + " jsonSchema":
		return text("schemaType") == ai.OutputSchemaExample
	case ForeignCodeNodeType + " language", ForeignCodeNodeType + " mode", ForeignCodeNodeType + " jsCode", ForeignCodeNodeType + " pythonCode":
		return filled("functionCode")
	case "kilasflow.mcpClientTool excludeTools":
		// Both servers offer the tools that are listed and not hidden.
		return filled("tools")
	case ChainSummarizationType + " options.binaryDataKey":
		return text("operationMode") != "nodeInputBinary"
	case SummarizeNodeType + " separator":
		// Nothing is joined.
		return !slices.ContainsFunc(groupedRows(exported.Parameters["fieldsToSummarize"]), func(row any) bool {
			column, _ := row.(map[string]any)
			return column["aggregation"] == "concatenate"
		})
	case SummarizeNodeType + " emptyGroups":
		return text(field) == nodes.SummarizeEmptyApart
	case DateTimeToolNodeType + " includeInputFields":
		// A tool answers with the result alone.
		return true
	case RssFeedReadNodeType + " entryText", RssFeedReadToolNodeType + " entryText", RssFeedReadTriggerNodeType + " entryText":
		return text(field) == "feed"
	case "kilasflow.notion propertyValues":
		return text(field) == "detailed"
	case "kilasflow.httpTool followRedirects":
		// n8n's tool always does.
		return exported.Parameters["followRedirects"] == true
	case OpenAIAppNodeType + " " + nodes.AppAnswerKey:
		// Where n8n's node writes its answer.
		return text(field) == nodes.AppAnswerMessage
	case GoogleGeminiAppNodeType + " " + nodes.AppAnswerKey:
		return text(field) == nodes.AppAnswerParts
	case "kilasflow.httpTool " + nodes.ToolItemSourceKey, "kilasflow.workflowTool " + nodes.ToolItemSourceKey:
		// The agent's item is what `$json` is in every tool there.
		return true
	case nodes.DocumentLoaderNodeType + " text":
		// The whole item, which n8n's loader reads in its default mode.
		return text("text") == "="+loaderWholeItem
	case nodes.FormTriggerNodeType + " typedAnswers", nodes.FormNodeType + " options.typedAnswers", nodes.WaitNodeType + " typedAnswers":
		// n8n's forms always read them so.
		return true
	case "kilasflow.webhook multipleMethods", "kilasflow.webhook options.receiveFiles":
		// It says which of two fields counts, and that one is written. n8n's
		// webhook always receives files.
		return true
	case nodes.VectorStoreNodeType + " ids", nodes.VectorStoreNodeType + " queryVector", nodes.VectorStoreNodeType + " operation":
		// The store works by its mode, or its mode's entry says what to do.
		return true
	case nodes.VectorStoreNodeType + " " + nodes.VectorResultsKey, nodes.VectorStorePGVectorNodeType + " " + nodes.VectorResultsKey,
		nodes.VectorStoreQdrantNodeType + " " + nodes.VectorResultsKey, nodes.VectorStoreSupabaseNodeType + " " + nodes.VectorResultsKey:
		// An item for each document is what n8n's stores give.
		return text(field) == nodes.VectorResultsDocuments
	case nodes.VectorStorePineconeNodeType + " toolName":
		return text("mode") != nodes.VectorModeRetrieveAsTool
	case nodes.DatastoreToolNodeType + " operation":
		// It goes out as what the tool does, which without values is to read.
		return true
	case "kilasflow.set duplicateItem", "kilasflow.set duplicateCount":
		// Once is no duplicate.
		count, readable := numberParameter(exported.Parameters, "duplicateCount")
		return !filled("duplicateCount") || readable && count <= 1
	case nodes.RedditNodeType + " details":
		// n8n's own default, which a file leaves out.
		return text("details") == redditChoices[defaultString(text("resource"), redditDefaultResource)+"."+text("operation")]["details"].fallback
	case nodes.PostgresNodeType + " operation", nodes.MySQLNodeType + " operation":
		// To run and to query are two operations here and one there.
		return exported.TypeVersion == workflow.V(1)
	case nodes.PostgresNodeType + " parameters", nodes.MySQLNodeType + " parameters":
		// A transaction's values are in its statements.
		return text("operation") == "transaction"
	}
	return false
}

// holdsSetting reports a value written under the setting's own name, at any
// depth: it went out, though the translator writes the same without it.
func holdsSetting(written any, key string, value any) bool {
	switch typed := written.(type) {
	case map[string]any:
		if held, present := typed[key]; present && sameSetting(held, value) {
			return true
		}
		for _, nested := range typed {
			if holdsSetting(nested, key, value) {
				return true
			}
		}
	case []any:
		for _, nested := range typed {
			if holdsSetting(nested, key, value) {
				return true
			}
		}
	}
	return false
}

// withSetting copies parameters with one of them set, or left out.
func withSetting(parameters map[string]any, key string, value any, present bool) map[string]any {
	changed := maps.Clone(parameters)
	if delete(changed, key); present {
		changed[key] = value
	}
	return changed
}

// jsonField is a field of JSON without a default, such as a metadata filter.
var jsonField = node.PropertyDefinition{Kind: property.KindJSON}

// unsetSetting reports a stored value that says no more than the default does.
func unsetSetting(declared node.PropertyDefinition, value any) bool {
	value = asDeclared(declared.Kind, value)
	group, isGroup := value.(map[string]any)
	if isGroup && len(group) == 0 || value == false && declared.Default == nil {
		return true
	}
	if rows, _ := group["conditions"].([]any); isGroup && declared.Kind == property.KindConditions && len(rows) == 0 && !expression.IsExpression(value) {
		// The panel after its last row was taken out.
		return true
	}
	return property.RequiredValueMissing(declared, value) || sameSetting(value, asDeclared(declared.Kind, declared.Default))
}

// asDeclared reads a value stored as text as what its field holds, so that "30"
// in a number's field is the number 30. Any other text stays one.
func asDeclared(kind property.Kind, value any) any {
	text, isText := value.(string)
	if !isText {
		return value
	}
	text = strings.TrimSpace(text)
	switch kind {
	case property.KindNumber:
		if number, readable := numberInText(text); readable {
			return number
		}
	case property.KindBoolean:
		switch text {
		case "true":
			return true
		case "false":
			return false
		}
	case property.KindJSON, property.KindKeyValue, property.KindCollection, property.KindFixedCollection, property.KindMultiOptions,
		property.KindAssignmentCollection:
		// Not conditions: a trigger refuses every event when its filter is a text.
		var held any
		if json.Unmarshal([]byte(text), &held) == nil {
			return held
		}
	}
	return value
}

// sameSetting compares a stored value with a declared default, which may hold
// the same number as another type.
func sameSetting(value, declared any) bool {
	if reflect.DeepEqual(value, declared) {
		return true
	}
	left, leftErr := json.Marshal(value)
	right, rightErr := json.Marshal(declared)
	return leftErr == nil && rightErr == nil && string(left) == string(right)
}
