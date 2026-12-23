package n8n

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// This file is the net under the per-node translators.
//
// A translator is written one n8n parameter at a time, so what it does not
// know about it also does not report: an insert whose column values arrived as
// the text of their expressions, a model temperature that vanished. An
// expression is the part of a node an author wrote for their own data, it is
// recognisable whatever node it is in, and losing one is losing something the
// workflow computes with. So after a node is translated every one of its n8n
// expressions is looked for in the result, and one that is not there, or is
// there where nothing evaluates it, is reported unless the translator has
// already said something about it.

// readsMarkedText are the node types whose executors evaluate n8n's own
// spelling, a string starting with `=`, wherever it sits in their parameters.
// Every other node evaluates only this server's expression marker, and sends
// such a string as the text it is.
var readsMarkedText = nodeTypeSet(
	nodes.GmailNodeType, nodes.GoogleSheetsNodeType, nodes.GoogleDriveNodeType, nodes.GoogleCalendarNodeType,
	nodes.GoogleDocsNodeType, nodes.GoogleTasksNodeType, nodes.GoogleAnalyticsNodeType, nodes.AirtableNodeType,
	nodes.MicrosoftExcelNodeType, nodes.MicrosoftOutlookNodeType, nodes.SlackNodeType, nodes.DiscordNodeType,
	nodes.WhatsAppNodeType, nodes.VectorStorePineconeNodeType, nodes.GitHubNodeType, nodes.NotionNodeType,
	nodes.LinkedInNodeType, nodes.RedditNodeType, nodes.SupabaseNodeType, nodes.WordPressNodeType,
	nodes.YouTubeNodeType, nodes.FacebookGraphAPINodeType, nodes.HackerNewsNodeType, nodes.OpenWeatherMapNodeType,
	nodes.KilasFlowNodeType, nodes.APITemplateIoNodeType, nodes.ExecutionDataNodeType, nodes.StopAndErrorNodeType,
)

// readsAsWritten are the node types whose executors read their parameters
// without evaluating an expression in any of them, though the editor lets one
// be typed there. Most are read once for the whole batch or for no item at
// all, so there is no item an expression could be about.
var readsAsWritten = nodeTypeSet(
	nodes.LimitNodeType, nodes.LoopNodeType, nodes.AggregateNodeType, nodes.SortNodeType, nodes.SplitOutNodeType,
	nodes.SummarizeNodeType, nodes.RenameKeysNodeType, nodes.CompareDatasetsNodeType, "kilasflow.merge",
	nodes.WebhookNodeType, nodes.FormTriggerNodeType,
	nodes.ChatModelNodeType, nodes.OpenAIChatModelNodeType, nodes.OpenRouterChatModelNodeType,
	nodes.AnthropicChatModelNodeType, nodes.AzureOpenAIChatModelNodeType, nodes.HuggingFaceInferenceModelNodeType,
	nodes.EmbeddingsNodeType, nodes.AzureOpenAIEmbeddingsNodeType, nodes.CohereEmbeddingsNodeType,
	nodes.HuggingFaceEmbeddingsNodeType, nodes.MistralCloudEmbeddingsNodeType, nodes.AWSBedrockEmbeddingsNodeType,
	nodes.GoogleVertexEmbeddingsNodeType,
	nodes.VectorStoreNodeType, nodes.VectorStorePGVectorNodeType, nodes.VectorStoreQdrantNodeType,
	nodes.VectorStoreSupabaseNodeType,
	nodes.DocumentLoaderNodeType, nodes.TextSplitterNodeType, nodes.CharacterTextSplitterNodeType,
	nodes.TokenTextSplitterNodeType,
)

func nodeTypeSet(types ...string) map[string]bool {
	set := make(map[string]bool, len(types))
	for _, nodeType := range types {
		set[nodeType] = true
	}
	return set
}

// keptAsWritten reports a parameter, by its top-level key, that the node reads
// without evaluating it.
func keptAsWritten(converted workflow.Node, key string) bool {
	switch {
	case readsAsWritten[converted.Type]:
		return true
	case key == "toolDescription":
		// The model is shown a tool's description before there is a call to
		// evaluate anything for.
		return true
	case converted.Type == nodes.RemoveDuplicatesNodeType:
		return key == "fieldsToCompare" || key == "fieldsToExclude"
	}
	return false
}

// textSite is one string in a parameter tree and where it sits.
type textSite struct {
	path []string
	text string
	// marked is a string under this server's expression marker.
	marked bool
}

func (site textSite) field() string { return fieldPath(site.path) }

// fieldPath names a place in a parameter tree the way the report's other
// entries do: `columns.value.id`, `valuesToSend.values[0].value`.
func fieldPath(path []string) string {
	var built strings.Builder
	for index, step := range path {
		if index > 0 && !strings.HasPrefix(step, "[") {
			built.WriteByte('.')
		}
		built.WriteString(step)
	}
	return built.String()
}

// textSites lists every string in a parameter tree, in a stable order.
func textSites(value any, path []string) []textSite {
	if expression.IsExpression(value) {
		template, _ := value.(map[string]any)["value"].(string)
		return []textSite{{path: path, text: template, marked: true}}
	}
	var sites []textSite
	switch typed := value.(type) {
	case string:
		sites = append(sites, textSite{path: path, text: typed})
	case map[string]any:
		for _, key := range sortedKeys(typed) {
			// What a picker showed for the value beside it, which nothing runs.
			if strings.HasPrefix(key, "cachedResult") {
				continue
			}
			sites = append(sites, textSites(typed[key], append(slices.Clone(path), key))...)
		}
	case []any:
		for index, nested := range typed {
			sites = append(sites, textSites(nested, append(slices.Clone(path), "["+strconv.Itoa(index)+"]"))...)
		}
	}
	return sites
}

// withNestedMarkers turns the n8n expressions a translator copied as text into
// this server's markers, which every node that evaluates anything evaluates at
// any depth. Only text the n8n node holds as an expression is touched: a
// column labelled "={{" or a script is not one.
func withNestedMarkers(value any, written map[string]bool) any {
	switch typed := value.(type) {
	case string:
		if written[typed] {
			return fromN8NValue(typed)
		}
	case map[string]any:
		if expression.IsExpression(typed) {
			return value
		}
		for key, nested := range typed {
			typed[key] = withNestedMarkers(nested, written)
		}
	case []any:
		for index, nested := range typed {
			typed[index] = withNestedMarkers(nested, written)
		}
	}
	return value
}

// settleExpressions finishes a translated node's parameters: expressions
// copied as n8n's text become markers, and where the node evaluates nothing an
// expression that always says the same thing becomes the value it says.
func settleExpressions(source Node, converted *workflow.Node) {
	if len(converted.Parameters) == 0 {
		return
	}
	// A translator may have carried a branch of the source as it stands, and
	// the source is still read after this, by the report and by an export.
	parameters, _ := copyTree(converted.Parameters).(map[string]any)
	if !readsMarkedText[converted.Type] {
		written := map[string]bool{}
		for _, site := range textSites(source.Parameters, nil) {
			if isMarkedExpression(site.text) {
				written[site.text] = true
			}
		}
		if len(written) > 0 {
			parameters, _ = withNestedMarkers(parameters, written).(map[string]any)
		}
	}
	for key, value := range parameters {
		if keptAsWritten(*converted, key) {
			parameters[key] = withConstantsSettled(value)
		}
	}
	converted.Parameters = parameters
}

// definitionFor is the imported node's definition, or nil when the catalogue
// has none to give. A community package's is left out: its node was built from
// the package's own description, which may be older than the workflow, and its
// parameters travel under the names the package reads.
func definitionFor(catalog workflow.Catalog, entry mapping, converted workflow.Node) *node.Definition {
	definitions, answers := catalog.(operationCatalog)
	if !answers || entry.sharedVersion && entry.importOnly {
		return nil
	}
	definition, found := definitions.Resolve(converted.Type, converted.TypeVersion)
	if !found {
		return nil
	}
	return &definition
}

// lostExpressionIssues reports each expression of the n8n node that the
// imported one will not evaluate, unless the node's entries already say what
// became of it.
//
// The severity is one rule rather than a judgement per field, because the net
// knows only that a value is gone and not what it was for. A node's own
// parameters say what it sends, writes or picks, so without one it does
// something else than its author asked: blocking. Its options say how, and a
// trigger's fields how it answers: lossy.
func lostExpressionIssues(definition *node.Definition, source Node, converted workflow.Node, reported []ImportIssue) []ImportIssue {
	carried := append(textSites(converted.Parameters, nil), textSites(converted.Settings, []string{"settings"})...)
	declared := map[string]bool{}
	name := converted.Type
	if definition != nil {
		name = definition.DisplayName
		for _, parameter := range definition.Parameters {
			declared[parameter.Key] = true
		}
	}

	// works is a place the node evaluates an expression in when it runs.
	works := func(there textSite) bool {
		return (there.marked || readsMarkedText[converted.Type] && isMarkedExpression(there.text)) &&
			!keptAsWritten(converted, there.path[0]) &&
			(definition == nil || there.path[0] == "settings" || declared[there.path[0]])
	}
	var issues []ImportIssue
	report := func(field, kilasType, reason string) {
		issues = append(issues, ImportIssue{Severity: lostExpressionSeverity(kilasType, field), Field: field, Reason: reason})
	}
	// used counts the places a carried expression has already answered for, so
	// that of two fields holding the same expression the one that was dropped
	// is still missed; a place under the field's own name goes to that field.
	used := map[int]bool{}
	sites := expressionSites(source)
	slices.SortStableFunc(sites, func(left, right textSite) int {
		return cmp.Compare(boolRank(keepsItsName(left, carried)), boolRank(keepsItsName(right, carried)))
	})
	for _, site := range sites {
		if saidAlready(site.field(), reported) {
			continue
		}
		if constant, fixed := constantValue(fromN8NValue(site.text)); fixed && holdsConstant(converted.Parameters, textOf(constant)) {
			// It says one thing whatever item arrives, and the node was given it.
			continue
		}
		found, evaluated := findExpression(site, carried, used, works)
		if !found {
			report(site.field(), converted.Type, fmt.Sprintf(
				"the expression %s was not carried: %s has no field it was imported into, so the node runs without it. "+
					"Set it on the node, or work around it, before activating", shownText(site.text), name))
			continue
		}
		into := evaluated.path[0]
		switch {
		case !evaluated.marked && !readsMarkedText[converted.Type]:
			report(site.field(), converted.Type, fmt.Sprintf(
				"the expression %s arrived as plain text in %q, and would be used as that text. Write the expression again on the node "+
					"before activating", shownText(site.text), evaluated.field()))
		case keptAsWritten(converted, into):
			report(site.field(), converted.Type, fmt.Sprintf(
				"this is the expression %s, and %s reads %q as it is written, without evaluating an expression in it. Set a fixed value "+
					"before activating", shownText(site.text), name, into))
		case definition != nil && into != "settings" && !declared[into]:
			report(site.field(), converted.Type, fmt.Sprintf(
				"the expression %s has no field on %s: the import keeps it so an export returns it, and the node runs without it",
				shownText(site.text), name))
		}
	}
	return issues
}

// holdsConstant reports whether a parameter tree has a value that reads as the
// given text, or a list of names (`id,age:desc`) with it in.
func holdsConstant(value any, text string) bool {
	if expression.IsExpression(value) {
		return false
	}
	switch typed := value.(type) {
	case map[string]any:
		for _, nested := range typed {
			if holdsConstant(nested, text) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(typed, func(nested any) bool { return holdsConstant(nested, text) })
	}
	if value == nil {
		return false
	}
	held := textOf(value)
	return held == text || slices.ContainsFunc(splitList(held), func(name string) bool {
		return strings.TrimSuffix(name, ":desc") == text
	})
}

// expressionSites are the n8n node's expressions that n8n would evaluate.
func expressionSites(source Node) []textSite {
	hidden := hiddenParameters(source)
	var sites []textSite
	for _, site := range textSites(source.Parameters, nil) {
		if !isMarkedExpression(site.text) || hidden[site.path[0]] {
			continue
		}
		// n8n fills some rows with an expression of its own that reads the row
		// being edited ($parameter["&key"]), to know which input to show. It
		// is no part of what the author asked for.
		if strings.Contains(site.text, `$parameter["&`) {
			continue
		}
		sites = append(sites, site)
	}
	return sites
}

// hiddenParameters are the top-level parameters a node still holds from
// another setting, which n8n hides and does not read. Its editor drops them
// when it saves, so this covers the nodes whose files are most often written
// by hand or by a program; the net would call them lost.
func hiddenParameters(source Node) map[string]bool {
	hidden := map[string]bool{}
	hide := func(keys ...string) {
		for _, key := range keys {
			hidden[key] = true
		}
	}
	is := func(key, fallback, value string) bool {
		return defaultString(stringParameter(source.Parameters, key), fallback) == value
	}
	switch source.Type {
	case "n8n-nodes-base.httpRequest", "n8n-nodes-base.httpRequestTool":
		if httpBeforeVersion3(source) {
			if usesJSON, _ := source.Parameters["jsonParameters"].(bool); usesJSON {
				hide("queryParametersUi", "headerParametersUi", "bodyParametersUi")
			} else {
				hide("queryParametersJson", "headerParametersJson", "bodyParametersJson", "binaryPropertyName")
			}
			if httpLegacyBodyless(defaultValue(source.Parameters["requestMethod"], defaultValue(source.Parameters["method"], "GET"))) {
				hide("bodyParametersUi", "bodyParametersJson", "binaryPropertyName")
			}
			if file, _ := source.Parameters["sendBinaryData"].(bool); !file {
				hide("binaryPropertyName")
			}
			break
		}
		for flag, keys := range map[string][]string{
			"sendQuery":   {"specifyQuery", "queryParameters", "jsonQuery"},
			"sendHeaders": {"specifyHeaders", "headerParameters", "jsonHeaders"},
			"sendBody":    {"contentType", "specifyBody", "bodyParameters", "jsonBody", "body", "rawContentType", "inputDataFieldName"},
		} {
			switch {
			case source.Parameters[flag] == nil || source.Parameters[flag] == false:
				hide(keys...)
			case flag != "sendBody" && is(keys[0], "keypair", "json"):
				hide(keys[1])
			case flag != "sendBody":
				hide(keys[2])
			}
		}
		if body := defaultString(stringParameter(source.Parameters, "contentType"), "json"); body == "json" {
			hide("body", "rawContentType", "inputDataFieldName")
			if is("specifyBody", "keypair", "json") {
				hide("bodyParameters")
			} else if source.Parameters["bodyParameters"] != nil {
				hide("jsonBody")
			}
		}
		if !is("authentication", "none", nodes.HTTPAuthGeneric) {
			hide("genericAuthType")
		}
		if !is("authentication", "none", nodes.HTTPAuthPredefined) {
			hide("nodeCredentialType")
		}
	case "n8n-nodes-base.postgres", "n8n-nodes-base.mySql", "n8n-nodes-base.postgresTool":
		operation := defaultString(stringParameter(source.Parameters, "operation"), nodes.PostgresOperationInsert)
		if operation != nodes.PostgresOperationExecuteQuery {
			hide("query")
		} else {
			hide("schema", "table")
		}
		if !sqlWritesColumns(operation) {
			hide("columns", "dataMode", "valuesToSend", "updateKey", "returnFields")
		}
		if operation == nodes.PostgresOperationInsert || !sqlWritesColumns(operation) {
			hide("columnToMatchOn", "valueToMatchOn", "updateKey")
		}
		if _, hasMapper := source.Parameters["columns"].(map[string]any); hasMapper {
			hide("dataMode", "valuesToSend", "columnToMatchOn", "valueToMatchOn")
		}
		if is("dataMode", "autoMapInputData", "autoMapInputData") {
			hide("valuesToSend", "valueToMatchOn")
		}
		if operation != nodes.PostgresOperationSelect && operation != nodes.PostgresOperationDeleteTable {
			hide("where", "combineConditions")
		}
		if operation != nodes.PostgresOperationSelect || source.Parameters["returnAll"] == true {
			hide("limit")
		}
	case "n8n-nodes-base.wait":
		resume := defaultString(stringParameter(source.Parameters, "resume"), "timeInterval")
		if resume != "timeInterval" {
			hide("amount", "unit")
		}
		if resume != "specificTime" {
			hide("dateTime")
		}
		if resume != "form" {
			hide("formTitle", "formDescription", "formFields")
		}
		limited := source.Parameters["limitWaitTime"]
		if resume != "webhook" && resume != "form" {
			hide("limitWaitTime")
			limited = false
		}
		if limited == nil || limited == false {
			hide("limitType", "resumeAmount", "resumeUnit", "maxDateAndTime")
		} else if is("limitType", "afterTimeInterval", "afterTimeInterval") {
			hide("maxDateAndTime")
		} else {
			hide("resumeAmount", "resumeUnit")
		}
	case "n8n-nodes-base.respondToWebhook":
		respondWith := defaultString(stringParameter(source.Parameters, "respondWith"), "firstIncomingItem")
		if respondWith != "text" && respondWith != "json" {
			hide("responseBody")
		}
		if respondWith != "redirect" {
			hide("redirectURL")
		}
		if respondWith != "binary" {
			hide("inputFieldName")
		}
	case "n8n-nodes-base.set":
		if is("mode", "manual", "raw") {
			hide("assignments", "fields", "values")
		} else {
			hide("jsonOutput")
		}
	case "n8n-nodes-base.airtable":
		// Writing every field to the record named by the item's own id is what
		// the imported automatic mapping does, so the id is not carried.
		if id := stringParameter(source.Parameters, "id"); source.Parameters["updateAllFields"] != false && airtableIDExpression.MatchString(id) {
			hide("id")
		}
	case communityMCPClientToolType:
		// The model fills the arguments itself here, so the call that asked it
		// to has nothing left to do.
		if holdsFromAICall(source.Parameters["toolParameters"]) {
			hide("toolParameters")
		}
	case "@n8n/n8n-nodes-langchain.documentDefaultDataLoader":
		if !is("jsonMode", "allInputData", "expressionData") || is("dataType", "json", "binary") {
			hide("jsonData")
		}
	}
	return hidden
}

// keepsItsName reports an expression that is carried under the name of the
// field it was in.
func keepsItsName(site textSite, carried []textSite) bool {
	whole := withoutSpaces(strings.TrimPrefix(site.text, "="))
	return slices.ContainsFunc(carried, func(candidate textSite) bool {
		return candidate.path[len(candidate.path)-1] == site.path[len(site.path)-1] &&
			strings.TrimPrefix(withoutSpaces(candidate.text), "=") == whole
	})
}

func boolRank(first bool) int {
	if first {
		return 0
	}
	return 1
}

// findExpression looks a source expression up among the imported node's
// strings. An expression counts as carried when every {{ }} of it is in one of
// them: a translator may put text around it, join it to others, or write it
// inside a longer one. A place that works is preferred to one that does not,
// since a translator may keep the n8n form beside its own for an export, and
// a field of the same name to another, because one expression is often used in
// several fields.
func findExpression(site textSite, carried []textSite, used map[int]bool, works func(textSite) bool) (bool, textSite) {
	template := strings.TrimPrefix(site.text, "=")
	bodies, err := expression.Bodies(template)
	if err != nil || len(bodies) == 0 {
		// It does not parse here, which the editor and the run say themselves;
		// what matters is that it is still there.
		bodies = []string{template}
	}
	whole := withoutSpaces(template)
	leaf := site.path[len(site.path)-1]
	best, bestScore := -1, 0
	for index, candidate := range carried {
		text := withoutSpaces(candidate.text)
		holds := !slices.ContainsFunc(bodies, func(body string) bool { return !strings.Contains(text, withoutSpaces(body)) })
		if !holds {
			continue
		}
		exact := strings.TrimPrefix(text, "=") == whole
		if used[index] && exact {
			continue
		}
		score := 1
		if works(candidate) {
			score += 8
		}
		if candidate.marked {
			score += 4
		}
		if exact {
			score += 2
		}
		if candidate.path[len(candidate.path)-1] == leaf {
			score++
		}
		if score > bestScore {
			best, bestScore = index, score
		}
	}
	if best >= 0 {
		used[best] = true
		return true, carried[best]
	}
	// Several markers may hold it between them: a query's replacements are
	// bound one {{ }} at a time.
	if len(bodies) < 2 {
		return false, textSite{}
	}
	last := -1
	for _, body := range bodies {
		last = slices.IndexFunc(carried, func(candidate textSite) bool {
			return candidate.marked && strings.Contains(withoutSpaces(candidate.text), withoutSpaces(body))
		})
		if last < 0 {
			return false, textSite{}
		}
	}
	return true, carried[last]
}

// withoutSpaces compares two templates by what they say: a translator may
// tidy the spaces, and n8n's note on a model-filled value is taken out.
func withoutSpaces(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, n8nFromAIMarker, "")), "")
}

// saidAlready reports whether one of the node's entries is about this field:
// the field itself, something inside it, or the parameter it is part of. An
// entry about a whole options collection covers only the options it names.
func saidAlready(field string, reported []ImportIssue) bool {
	for _, issue := range reported {
		if issue.Field == "" {
			continue
		}
		if issue.Field == field || strings.HasPrefix(issue.Field, field+".") || strings.HasPrefix(issue.Field, field+"[") {
			return true
		}
		rest, inside := strings.CutPrefix(field, issue.Field)
		if !inside || !strings.HasPrefix(rest, ".") && !strings.HasPrefix(rest, "[") {
			continue
		}
		option, _, _ := strings.Cut(strings.TrimPrefix(rest, "."), ".")
		if issue.Field != "options" || strings.Contains(issue.Reason, option) {
			return true
		}
	}
	return false
}

func lostExpressionSeverity(kilasType, field string) IssueSeverity {
	top, _, _ := strings.Cut(field, ".")
	switch {
	case top == "options" || top == "additionalFields" || top == "additionalOptions",
		top == "toolDescription" || top == "description",
		kilasType == nodes.WebhookNodeType || kilasType == nodes.FormTriggerNodeType:
		return SeverityLossy
	}
	return SeverityBlocking
}

// shownText quotes an expression for the report, cut where it stops helping
// anyone find the field it is in.
func shownText(text string) string {
	const longest = 160
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > longest {
		return strconv.Quote(string(runes[:longest]) + "…")
	}
	return strconv.Quote(string(runes))
}
