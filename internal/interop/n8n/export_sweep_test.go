package n8n_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// exportOf is one node as the export writes it, and what was reported on it.
func exportOf(t *testing.T, catalogue workflow.Catalog, exported workflow.Node) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	result, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{exported}}, catalogue)
	if err != nil {
		t.Fatal(err)
	}
	return result.Document.Nodes[0], result.Lossy
}

// leftOutOfExports are fields the export drops without a line in its report,
// each for a reason a reader of the report would not miss.
var leftOutOfExports = map[string][]string{
	// Fields from before the one the form shows now, which wins.
	"kilasflow.agent": {"systemPrompt"}, "kilasflow.calculatorTool": {"expression"}, "kilasflow.memoryBuffer": {"sessionId"},
	// The report says the whole operation has no equal.
	"kilasflow.crypto": {"password", "passwordHash"}, "kilasflow.datastore": {"counterColumn"}, "kilasflow.datastoreTool": {"counterColumn"}, "kilasflow.respondToWebhook": {"channel", "firstEvent"},
	"kilasflow.vectorStore": {"queryVector", "ids"},
	// One of several fields is used at a time, and the form shows them all.
	"kilasflow.foreignCode": {"mode", "jsCode", "pythonCode"}, "kilasflow.mcpClientTool": {"excludeTools"}, "kilasflow.outputParser": {"exampleJson"},
	"kilasflow.stopAndError": {"errorObject"}, "kilasflow.vectorStorePinecone": {"toolName"},
	// A transaction's values are in its statements.
	"kilasflow.postgres": {"parameters"}, "kilasflow.mysql": {"parameters"},
	// Only a column that joins its values has a separator.
	"kilasflow.summarize": {"separator"},
	// The original is what goes back.
	"kilasflow.unsupported": {"originalType"},
	// This server's own setting for repeated deliveries.
	"kilasflow.webhook": {"deliveryIdHeader"},
}

// Every node type of the catalogue, with each of its operations and the fields
// that operation shows, goes out with no null and no marker of this server's,
// and a text somebody filled in is in the file or in the report.
func TestNoExportLosesAFieldInSilence(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	for _, definition := range catalogue.List() {
		version := definition.Version.String()
		for _, chosen := range selectorChoices(definition) {
			parameters := filledParameters(definition, chosen)
			exported, lossy := exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters})
			if exported.Type == definition.Type {
				// n8n has no such node, and the report says so.
				continue
			}
			name := fmt.Sprintf("%s %s %v", definition.Type, version, chosen)
			for _, place := range unreadableIn(exported.Parameters, "") {
				t.Errorf("%s: %s", name, place)
			}
			encoded, _ := json.Marshal(exported.Parameters)
			for key, value := range parameters {
				if text, _ := value.(string); !strings.Contains(text, filled+key) || strings.Contains(string(encoded), filled+key) ||
					slices.Contains(leftOutOfExports[definition.Type], key) ||
					slices.ContainsFunc(lossy, func(loss n8n.Lossy) bool { return strings.Contains(loss.Field+loss.Reason, key) }) {
					continue
				}
				t.Errorf("%s: %s is neither in the file nor in the report", name, key)
			}
		}
	}
}

// A node of every type comes back from its own export as the same type, for each
// of its operations and with each option of its form set, and as one the node
// accepts when it accepted the first. It is not part of the sweeps above, which
// look at the file alone and at nodes without the defaults the editor stores.
func TestEveryNodeComesBackFromItsExport(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	// A node of an installed pack, which n8n does not have.
	pack, _ := catalogue.Get("kilasflow.noOp", workflow.V(1))
	pack.Type = "pack.acme.crm"
	if err := catalogue.RegisterFrom(node.SourcePack, pack); err != nil {
		t.Fatal(err)
	}
	for _, definition := range catalogue.List() {
		stored := map[string]any{}
		for _, parameter := range definition.Parameters {
			if stored[parameter.Key] = parameter.Initial; parameter.Initial == nil {
				stored[parameter.Key] = parameter.Default
			}
		}
		for _, chosen := range selectorChoices(definition) {
			if !offeredTogether(definition, chosen) {
				continue
			}
			parameters := maps.Clone(stored)
			maps.Copy(parameters, filledParameters(definition, chosen))
			comeBack := func(set string, parameters map[string]any) {
				held := asJSON(t, parameters)
				exported, lossy := exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters})
				if asJSON(t, parameters) != held {
					t.Errorf("%s %v %s: the export changed the node itself", definition.Type, chosen, set)
				}
				payload, err := json.Marshal(n8n.Document{Nodes: []n8n.Node{exported}})
				if err != nil {
					t.Fatal(err)
				}
				result, err := n8n.Import(payload, catalogue)
				if err != nil {
					t.Fatal(err)
				}
				if back := result.Document.Nodes[0]; back.Type != definition.Type && !slices.Contains(comesBackAsAnother[definition.Type], set) {
					t.Errorf("%s %v %s comes back as %s: %s\nexport report: %v", definition.Type, chosen, set, back.Type, back.Parameters["reason"], lossy)
				}
			}
			comeBack("", parameters)
			for _, parameter := range definition.Parameters {
				if parameter.Kind != property.KindCollection || !property.VisibleProperty(parameter, parameters, definition.Version.String()) {
					continue
				}
				for _, field := range parameter.Fields {
					for _, value := range otherValues(field) {
						comeBack(parameter.Key+"."+field.Key, with(parameters, parameter.Key, map[string]any{field.Key: value}))
					}
				}
			}
		}
	}
}

// comesBackAsAnother are the settings with which the import refuses what the
// node here does not run either, or what the export report says n8n cannot do.
var comesBackAsAnother = map[string][]string{
	// Sent through a webhook, and this is a bot's.
	"kilasflow.discord": {"", "options.avatar_url", "options.flags", "options.message_reference", "options.tts", "options.username"},
	// The delimiter and the detail of this test are none.
	"kilasflow.extractFromFile": {""}, "kilasflow.reddit": {""},
	// Python is an experiment, and off on the server of this test.
	"kilasflow.pyCode":           {""},
	"kilasflow.kilasflow":        {"filters.status"},
	"kilasflow.microsoftOutlook": {"additionalFields.bodyContentType"},
	"kilasflow.notion":           {"options.downloadFiles", "options.sort"},
	// Each category is an output, so an expression for them runs nowhere.
	"kilasflow.sentimentAnalysis": {"options.categories"},
}

// filled is what a text of each field starts with, and its key what it ends in.
const filled = "written_in_"

// filledParameters are a node's choices with every field they show filled in: a
// default as it is, the first option, and a text that names its field.
func filledParameters(definition node.Definition, chosen map[string]any) map[string]any {
	parameters := maps.Clone(chosen)
	// A field may show another, which may show one more.
	for range 3 {
		for _, parameter := range definition.Parameters {
			if _, set := parameters[parameter.Key]; set || !property.VisibleProperty(parameter, parameters, definition.Version.String()) {
				continue
			}
			switch {
			case parameter.Default != nil && parameter.Default != "":
				parameters[parameter.Key] = parameter.Default
			case len(parameter.Options) > 0:
				parameters[parameter.Key] = parameter.Options[0].Value
			case parameter.Kind == node.PropertyJSON:
				parameters[parameter.Key] = `{"` + filled + parameter.Key + `":1}`
			case parameter.Kind == node.PropertyString || parameter.Kind == property.KindResourceLocator:
				parameters[parameter.Key] = filled + parameter.Key
			}
		}
	}
	return parameters
}

// leftToTheReport are the settings the export does not write, which the report
// names by itself when somebody changed one. A new setting that shows up here is
// n8n's as well, and the export has to write it, or it belongs on this list.
var leftToTheReport = map[string][]string{
	"kilasflow.calculatorTool": {"expression"},
	"kilasflow.chainLlm":       {"passthroughBinaryImages"},
	"kilasflow.dateTime":       {"locale"},
	"kilasflow.dateTimeTool":   {"locale"},
	"kilasflow.formTrigger":    {"formMethods", "options.allowedOrigins"},
	"kilasflow.googleGemini":   {"options.maxRetries", "options.timeout"},
	// n8n's tool has no such settings.
	"kilasflow.httpTool": {
		"followRedirects", "fullResponse", "maxPages", "nextPageUrl", "pageIntervalMs", "pageParameters", "pagesDoneExpression", "pagesDoneStatusCodes",
		"requestTimeoutSeconds", "responseFormat",
	},
	"kilasflow.jsCode":                     {"scriptTimeoutSeconds"},
	"kilasflow.pyCode":                     {"scriptTimeoutSeconds"},
	"kilasflow.lmChatAnthropic":            {"stream"},
	"kilasflow.lmChatAzureOpenAi":          {"stream"},
	"kilasflow.lmChatOpenAi":               {"stream"},
	"kilasflow.lmChatOpenRouter":           {"stream"},
	"kilasflow.lmOpenHuggingFaceInference": {"stream"},
	"kilasflow.memoryBuffer":               {"maxAgeMinutes"},
	"kilasflow.mysql":                      {"maxRows", "statementTimeoutSeconds"},
	"kilasflow.openAi":                     {"options.maxRetries"},
	// How often, where n8n has whether.
	"kilasflow.outputParser": {"maxRetries"},
	"kilasflow.postgres":     {"maxRows", "statementTimeoutSeconds"},
	"kilasflow.postgresTool": {"maxRows", "statementTimeoutSeconds"},
	// n8n's write the description themselves.
	"kilasflow.serpApiTool": {"toolDescription"}, "kilasflow.wikipediaTool": {"language", "toolDescription"},
	"kilasflow.vectorStore": {"indexType"},
	"kilasflow.webhook":     {"deliveryIdHeader", "triggerFilter"},
	"pack.wahaTrigger":      {"triggerFilter"},
}

// Every setting of every node type, changed alone from what it was, makes the
// export or its report another one.
func TestNoExportLosesAChangedSettingInSilence(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	reported, written := map[string][]string{}, map[string]bool{}
	for _, definition := range catalogue.List() {
		version := definition.Version.String()
		for _, chosen := range selectorChoices(definition) {
			if !offeredTogether(definition, chosen) {
				continue
			}
			parameters := filledParameters(definition, chosen)
			export := func(parameters map[string]any) (n8n.Node, []n8n.Lossy) {
				return exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters})
			}
			before, saidBefore := export(parameters)
			if before.Type == definition.Type {
				break
			}
			change := func(field string, value any, changed map[string]any) {
				if asJSON(t, changed) == asJSON(t, parameters) {
					return
				}
				after, said := export(changed)
				if !reflect.DeepEqual(before, after) {
					written[definition.Type+" "+field] = true
				}
				for _, loss := range said {
					if loss.Field == field && strings.Contains(loss.Reason, "was not written to the n8n node; set it there") && !slices.Contains(reported[definition.Type], field) {
						reported[definition.Type] = append(reported[definition.Type], field)
					}
				}
				key := field[strings.LastIndexByte(field, '.')+1:]
				if reflect.DeepEqual(before, after) && reflect.DeepEqual(saidBefore, said) && !slices.Contains(changesNothing[definition.Type], field) &&
					!slices.ContainsFunc(said, func(loss n8n.Lossy) bool { return strings.Contains(loss.Field+loss.Reason, key) }) {
					t.Errorf("%s %s %v: %s = %v is neither in the file nor in the report", definition.Type, version, chosen, field, value)
				}
			}
			for _, parameter := range definition.Parameters {
				if _, selects := chosen[parameter.Key]; selects || !property.VisibleProperty(parameter, parameters, version) {
					continue
				}
				if parameter.Kind != property.KindCollection {
					for _, value := range otherValues(parameter) {
						change(parameter.Key, value, with(parameters, parameter.Key, value))
					}
					continue
				}
				for _, field := range parameter.Fields {
					if !property.VisibleProperty(field, parameters, version) {
						continue
					}
					for _, value := range otherValues(field) {
						change(parameter.Key+"."+field.Key, value, with(parameters, parameter.Key, map[string]any{field.Key: value}))
					}
				}
			}
		}
	}
	for nodeType, fields := range reported {
		// One that another operation writes is left out where it is not read.
		fields = slices.DeleteFunc(fields, func(field string) bool { return written[nodeType+" "+field] })
		if slices.Sort(fields); len(fields) == 0 {
			delete(reported, nodeType)
		} else {
			reported[nodeType] = fields
		}
	}
	if !reflect.DeepEqual(reported, leftToTheReport) {
		encoded, _ := json.MarshalIndent(reported, "", " ")
		t.Errorf("the report names %s, want those of leftToTheReport", encoded)
	}
}

// offeredTogether reports whether a form offers these choices together.
func offeredTogether(definition node.Definition, chosen map[string]any) bool {
	for _, parameter := range definition.Parameters {
		for _, option := range parameter.Options {
			if any(option.Value) == chosen[parameter.Key] && !property.VisibleProperty(node.PropertyDefinition{VisibleWhen: option.VisibleWhen}, chosen, "") {
				return false
			}
		}
	}
	return true
}

func with(parameters map[string]any, key string, value any) map[string]any {
	changed := maps.Clone(parameters)
	changed[key] = value
	return changed
}

// changesNothing are the settings that make no difference to an export because
// they make none to the node, or are n8n's own way already.
var changesNothing = map[string][]string{
	// An import is set to n8n's names for the parts of a mail, which n8n has no setting for.
	"kilasflow.gmail": {"messageFields"}, "kilasflow.gmailTool": {"messageFields"}, "kilasflow.gmailTrigger": {"messageFields"},
	// Another field says the same and wins, or says which of two is read.
	"kilasflow.agent": {"systemPrompt"}, "kilasflow.memoryBuffer": {"sessionId"}, "kilasflow.stopAndError": {"errorObject"},
	"kilasflow.mcpClientTool": {"excludeTools"}, "kilasflow.outputParser": {"exampleJson"}, "kilasflow.webhook": {"multipleMethods", "options.receiveFiles"},
	"kilasflow.foreignCode": {"language", "mode", "jsCode", "pythonCode"}, "kilasflow.vectorStorePinecone": {"toolName"},
	// The mode says what the store does, and a transaction's values are in its statements.
	"kilasflow.vectorStore": {"queryVector", "ids", "indexType", "resultsAs"}, "kilasflow.postgres": {"parameters"}, "kilasflow.mysql": {"parameters"},
	// A node of n8n's that is none here, as it came.
	"kilasflow.unsupported": {"originalTypeVersion"},
	// The report says that the whole choice has no equal.
	"kilasflow.crypto": {"password", "passwordHash"}, "kilasflow.datastore": {"counterColumn", "amount"}, "kilasflow.datastoreTool": {"counterColumn", "amount"}, "kilasflow.respondToWebhook": {"channel", "firstEvent"},
	// n8n's tool follows redirects, and one copy of an item is the item.
	"kilasflow.httpTool": {"followRedirects", "jsonSource"}, "kilasflow.workflowTool": {"jsonSource"}, "kilasflow.openAi": {"answerAs"},
	"kilasflow.set": {"duplicateItem"},
	// n8n's stores give an item for each document.
	"kilasflow.vectorStorePGVector": {"resultsAs"}, "kilasflow.vectorStoreQdrant": {"resultsAs"}, "kilasflow.vectorStoreSupabase": {"resultsAs"},
	// n8n's forms always read their answers so.
	"kilasflow.form": {"options.typedAnswers"}, "kilasflow.formTrigger": {"typedAnswers"}, "kilasflow.wait": {"typedAnswers"},
	// The other choice is what n8n's node does, and what an import is set to.
	"kilasflow.summarize": {"emptyGroups", "separator"},
	"kilasflow.notion":    {"propertyValues"}, "kilasflow.extractFromFile": {"base64As"},
	"kilasflow.rssFeedRead": {"entryText"}, "kilasflow.rssFeedReadTool": {"entryText"}, "kilasflow.rssFeedReadTrigger": {"entryText"},
}

// otherValues are values for a field that are not its default.
func otherValues(field node.PropertyDefinition) []any {
	switch field.Kind {
	case node.PropertyOptions, property.KindMultiOptions:
		var values []any
		for _, option := range field.Options {
			if any(option.Value) == field.Default {
				continue
			}
			if field.Kind == property.KindMultiOptions {
				values = append(values, []any{option.Value})
			} else {
				values = append(values, option.Value)
			}
		}
		return values
	case node.PropertyBoolean:
		return []any{field.Default != true}
	case node.PropertyNumber:
		return []any{7.0, map[string]any{"mode": "expression", "value": "{{ $json.other_" + field.Key + " }}"}}
	case node.PropertyJSON:
		return []any{`{"other_` + field.Key + `":1}`}
	case node.PropertyString, property.KindResourceLocator:
		return []any{"other_" + field.Key, map[string]any{"mode": "expression", "value": "{{ $json.other_" + field.Key + " }}"}}
	case property.KindDateTime:
		return []any{"2026-03-01T09:00:00"}
	case property.KindKeyValue:
		return []any{map[string]any{"other_" + field.Key: "x"}}
	case property.KindConditions:
		return []any{[]any{map[string]any{"field": "other_" + field.Key, "operator": "equals", "value": "x"}}}
	case property.KindFixedCollection:
		var values []any
		for _, group := range field.Groups {
			row := map[string]any{}
			for _, nested := range group.Fields {
				if others := otherValues(nested); len(others) > 0 {
					row[nested.Key] = others[0]
				}
			}
			var rows any = row
			if field.TypeOptions != nil && field.TypeOptions.MultipleValues {
				rows = []any{row}
			}
			values = append(values, map[string]any{group.Key: rows})
		}
		return values
	}
	return nil
}

// selectorChoices are the ways to choose what a node does.
func selectorChoices(definition node.Definition) []map[string]any {
	choices := []map[string]any{{}}
	for _, parameter := range definition.Parameters {
		if !slices.Contains([]string{"resource", "operation", "mode", "action", "schemaType", "bodyType", "promptType", "respondWith", "messageType", "pagination", "pagesDoneWhen"}, parameter.Key) ||
			len(parameter.Options) == 0 {
			continue
		}
		next := make([]map[string]any, 0, len(choices))
		for _, chosen := range choices {
			if _, set := chosen[parameter.Key]; set || !property.VisibleProperty(parameter, chosen, definition.Version.String()) {
				next = append(next, chosen)
				continue
			}
			for _, option := range parameter.Options {
				with := map[string]any{parameter.Key: option.Value}
				for key, value := range chosen {
					with[key] = value
				}
				next = append(next, with)
			}
		}
		choices = next
	}
	return choices
}

// unreadableIn are the places in an exported value that hold what n8n's nodes
// do not read: a null, or an expression in this server's spelling.
func unreadableIn(value any, at string) []string {
	switch typed := value.(type) {
	case nil:
		if at == "" {
			return nil
		}
		return []string{at + " is null"}
	case map[string]any:
		if typed["mode"] == "expression" {
			return []string{at + " is an expression marker"}
		}
		var found []string
		for key, nested := range typed {
			found = append(found, unreadableIn(nested, at+"."+key)...)
		}
		return found
	case []any:
		var found []string
		for index, nested := range typed {
			found = append(found, unreadableIn(nested, fmt.Sprintf("%s[%d]", at, index))...)
		}
		return found
	}
	return nil
}
