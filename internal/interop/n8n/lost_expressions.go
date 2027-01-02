package n8n

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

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
	nodes.RenameKeysNodeType, nodes.WebhookNodeType, nodes.FormTriggerNodeType,
	// A polling trigger looks between runs, where nothing can be evaluated.
	nodes.GmailTriggerNodeType, nodes.GoogleDriveTriggerNodeType, nodes.GoogleSheetsTriggerNodeType,
	nodes.GoogleCalendarTriggerNodeType, nodes.EmailReadImapNodeType, nodes.RssFeedReadTriggerNodeType,
)

// settlesConstants are the node types that work their expressions out, and whose
// fields are easier to edit as the fixed value that an expression always says.
var settlesConstants = nodeTypeSet(
	nodes.EmbeddingsNodeType, nodes.AzureOpenAIEmbeddingsNodeType, nodes.CohereEmbeddingsNodeType,
	nodes.HuggingFaceEmbeddingsNodeType, nodes.MistralCloudEmbeddingsNodeType, nodes.AWSBedrockEmbeddingsNodeType,
	nodes.GoogleVertexEmbeddingsNodeType,
	nodes.TextSplitterNodeType, nodes.CharacterTextSplitterNodeType, nodes.TokenTextSplitterNodeType,
	nodes.OutputParserNodeType,
)

// evaluatedOnce are the parameters, by their top-level key, that a step of the whole
// batch works out on its first item. What else such a step has, it reads as written:
// the names of fields, the comparator of a sort.
var evaluatedOnce = map[string][]string{
	nodes.LimitNodeType:            {"maxItems", "keep"},
	nodes.LoopNodeType:             {"batchSize", "maxIterations", "reset"},
	nodes.AggregateNodeType:        {"aggregate", "outputNames", "mergeLists", "keepMissing", "dotNotation", "destinationFieldName", "itemFields", "includeFiles"},
	nodes.SplitOutNodeType:         {"include", "destinationFieldName", "objects", "includeFiles"},
	nodes.SortNodeType:             {"type"},
	nodes.SummarizeNodeType:        {"separator", "emptyGroups", "skipEmptyGroups", "stopOnMissing", "output"},
	nodes.CompareDatasetsNodeType:  {"resolve"},
	nodes.RemoveDuplicatesNodeType: {"operation", "compare", "logic", "scope", "historySize", "dedupeValue", "incrementalDedupeValue", "dateDedupeValue"},
	"kilasflow.merge":              {"mode", "joinMode", "outputDataFrom", "chooseBranch", "multipleMatches", "fuzzyCompare", "clash", "mergeNested", "skipEmpty", "matchesFirst", "markSource"},
}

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
	if evaluated, known := evaluatedOnce[converted.Type]; known {
		return !slices.Contains(evaluated, key)
	}
	switch {
	case readsAsWritten[converted.Type]:
		return true
	case converted.Type == nodes.DocumentLoaderNodeType:
		return key != "text" && key != "metadata" && key != "binaryDataKey"
	case converted.Type == nodes.TextClassifierNodeType:
		// The categories are the node's outputs, so they are read once, before
		// any item.
		return key == "categories"
	case converted.Type == nodes.InformationExtractorNodeType:
		// So is the shape every answer is held to.
		return key == "attributes"
	}
	return false
}

// sitePath names a place in a parameter tree. It is worked out on the way
// down and holds only what is asked of it, so a file nested thousands of
// levels deep costs no more than its size.
type sitePath struct {
	// top is the parameter the place is in, leaf the key it sits under.
	top, leaf string
	// field is the place as the report's other entries name one:
	// `columns.value.id`, `valuesToSend.values[0].value`.
	field string
	depth int
}

// deepestNamed is how far down a place is still spelled out. No n8n parameter
// comes near it, and past it the field names the place it is under.
const deepestNamed = 64

func (path sitePath) in(step string) sitePath {
	under := sitePath{top: path.top, leaf: step, field: path.field, depth: path.depth + 1}
	switch {
	case path.depth == 0:
		under.top, under.field = step, step
	case path.depth >= deepestNamed:
	case strings.HasPrefix(step, "["):
		under.field += step
	default:
		under.field += "." + step
	}
	return under
}

// textSite is one string in a parameter tree and where it sits.
type textSite struct {
	sitePath
	text string
	// marked is a string under this server's expression marker.
	marked bool
}

// textSites lists every string in a node's parameters, in a stable order.
//
// The parameters themselves are never read as an expression marker: a node may
// have two called mode and value.
func textSites(parameters map[string]any) []textSite {
	return appendMapSites(nil, parameters, sitePath{})
}

func appendMapSites(sites []textSite, parameters map[string]any, at sitePath) []textSite {
	for _, key := range sortedKeys(parameters) {
		// What a picker showed for the value beside it, which nothing runs.
		if !strings.HasPrefix(key, "cachedResult") {
			sites = appendTextSites(sites, parameters[key], at.in(key))
		}
	}
	return sites
}

func appendTextSites(sites []textSite, value any, at sitePath) []textSite {
	if expression.IsExpression(value) {
		template, _ := value.(map[string]any)["value"].(string)
		return append(sites, textSite{sitePath: at, text: template, marked: true})
	}
	switch typed := value.(type) {
	case string:
		sites = append(sites, textSite{sitePath: at, text: typed})
	case map[string]any:
		sites = appendMapSites(sites, typed, at)
	case []any:
		for index, nested := range typed {
			sites = appendTextSites(sites, nested, at.in("["+strconv.Itoa(index)+"]"))
		}
	}
	return sites
}

// saysItself reports an expression without a template in it, such as =chatInput, which
// is the text behind the `=`. An operator such as == or => is not one, and neither is
// the displayName of a column, which n8n only shows.
func saysItself(text string) bool {
	after, found := strings.CutPrefix(text, "=")
	return found && after != "" && !strings.ContainsRune("=<>~", rune(after[0])) && !strings.Contains(after, "{{")
}

// withNestedMarkers turns the n8n expressions a translator copied as text into
// this server's markers, which every node that evaluates anything evaluates at
// any depth. Only text the n8n node holds as an expression is touched: a
// column labelled "={{" or a script is not one.
func withNestedMarkers(value any, written map[string]bool) any {
	switch typed := value.(type) {
	case string:
		if written[typed] {
			if saysItself(typed) {
				return typed[1:]
			}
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
// copied as n8n's text become markers, and where the node evaluates nothing, or
// settlesConstants names it, an expression that always says the same thing becomes
// the value it says. So does a tool's description, which n8n often writes as one.
func settleExpressions(source Node, converted *workflow.Node) {
	if len(converted.Parameters) == 0 {
		return
	}
	// A translator may have carried a branch of the source as it stands, and
	// the source is still read after this, by the report and by an export.
	parameters, _ := copyTree(converted.Parameters).(map[string]any)
	if !readsMarkedText[converted.Type] {
		written := map[string]bool{}
		for _, site := range textSites(source.Parameters) {
			if isMarkedExpression(site.text) || saysItself(site.text) && site.leaf != "displayName" {
				written[site.text] = true
			}
		}
		if len(written) > 0 {
			for key, value := range parameters {
				parameters[key] = withNestedMarkers(value, written)
			}
		}
	}
	for key, value := range parameters {
		if settlesConstants[converted.Type] || key == "toolDescription" || keptAsWritten(*converted, key) {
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
	carried := newCarriedTexts(appendMapSites(textSites(converted.Parameters), converted.Settings, sitePath{}.in("settings")))
	constants := heldConstants(converted.Parameters)
	said := newSaidFields(reported)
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
			!keptAsWritten(converted, there.top) &&
			(definition == nil || there.top == "settings" || declared[there.top])
	}
	var issues []ImportIssue
	report := func(field, kilasType, reason string) {
		issues = append(issues, ImportIssue{Severity: lostExpressionSeverity(kilasType, field), Field: field, Reason: reason})
	}
	// find counts the places a carried expression has already answered for, so
	// that of two fields holding the same expression the one that was dropped
	// is still missed; a place under the field's own name goes to that field.
	var sites, renamed []textSite
	for _, site := range expressionSites(source) {
		if carried.named[namedText{site.leaf, wholeExpression(site.text)}] {
			sites = append(sites, site)
		} else {
			renamed = append(renamed, site)
		}
	}
	unchecked := 0
	for _, site := range append(sites, renamed...) {
		if said.cover(site.field) {
			continue
		}
		if constant, fixed := constantValue(fromN8NValue(site.text)); fixed && constants[textOf(constant)] {
			// It says one thing whatever item arrives, and the node was given it.
			continue
		}
		found, evaluated := carried.find(site, works)
		if !found {
			if carried.budget <= 0 {
				unchecked++
				continue
			}
			report(site.field, converted.Type, fmt.Sprintf(
				"the expression %s was not carried: %s has no field it was imported into, so the node runs without it. "+
					"Set it on the node, or work around it, before activating", shownText(site.text), name))
			continue
		}
		into := evaluated.top
		switch {
		case !evaluated.marked && !readsMarkedText[converted.Type]:
			report(site.field, converted.Type, fmt.Sprintf(
				"the expression %s arrived as plain text in %q, and would be used as that text. Write the expression again on the node "+
					"before activating", shownText(site.text), evaluated.field))
		case keptAsWritten(converted, into):
			report(site.field, converted.Type, fmt.Sprintf(
				"this is the expression %s, and %s reads %q as it is written, without evaluating an expression in it. Set a fixed value "+
					"before activating", shownText(site.text), name, into))
		case definition != nil && into != "settings" && !declared[into]:
			report(site.field, converted.Type, fmt.Sprintf(
				"the expression %s has no field on %s: the import keeps it so an export returns it, and the node runs without it",
				shownText(site.text), name))
		}
	}
	if unchecked > 0 {
		issues = append(issues, ImportIssue{Severity: SeverityLossy, Field: "parameters", Reason: fmt.Sprintf(
			"this node holds more expressions than an import looks up one by one: %d of them were not looked for, so compare the node "+
				"with the original before activating", unchecked)})
	}
	return issues
}

// unreadableExpressionIssues reports each expression that arrived and that this
// server cannot run: n8n runs any JavaScript in one, and here a loop, a pattern
// that looks ahead (/a(?=b)/) or a function this server does not have fails the
// node on its first item. `POST /workflows/validate` says the same of a saved
// workflow; whoever imports one should not need the first run to find out.
func unreadableExpressionIssues(converted workflow.Node, reported []ImportIssue) []ImportIssue {
	var issues []ImportIssue
	said := newSaidFields(reported)
	for _, site := range textSites(converted.Parameters) {
		template := site.text
		if !site.marked {
			if !readsMarkedText[converted.Type] || !isMarkedExpression(site.text) {
				continue
			}
			template = strings.TrimPrefix(site.text, "=")
		}
		if keptAsWritten(converted, site.top) || said.cover(site.field) {
			continue
		}
		severity, reason := SeverityBlocking, ""
		read, err := expression.Inspect(template)
		if err != nil {
			reason = err.Error()
		}
		if !nodes.ReadsPages(converted.Type, site.top) {
			read.Unresolved = append(read.Unresolved, read.PageNames...)
		}
		for _, name := range read.Unresolved {
			if reason == "" || severity == SeverityLossy && name.Always {
				reason = name.Reason
				if severity = SeverityLossy; name.Always {
					severity = SeverityBlocking
				}
			}
		}
		if reason == "" {
			continue
		}
		fails := "so the node fails when it runs"
		if severity == SeverityLossy {
			fails = "so the node fails for an item that gets to that part of it"
		}
		issues = append(issues, ImportIssue{Severity: severity, Field: site.field, Reason: fmt.Sprintf(
			"the expression %s cannot be evaluated here, %s: %s. Write it another way, or work the value out in a Code node before this one",
			shownText("="+template), fails, reason)})
	}
	return issues
}

// heldConstants are the texts that the values in a parameter tree read as, and
// the names in a list of them (`id,age:desc`).
func heldConstants(parameters map[string]any) map[string]bool {
	held := map[string]bool{}
	var walk func(value any)
	walk = func(value any) {
		if value == nil || expression.IsExpression(value) {
			return
		}
		switch typed := value.(type) {
		case map[string]any:
			for _, nested := range typed {
				walk(nested)
			}
		case []any:
			for _, nested := range typed {
				walk(nested)
			}
		default:
			text := textOf(value)
			held[text] = true
			for _, name := range splitList(text) {
				held[strings.TrimSuffix(name, ":desc")] = true
			}
		}
	}
	for _, value := range parameters {
		walk(value)
	}
	return held
}

// expressionSites are the n8n node's expressions that n8n would evaluate.
func expressionSites(source Node) []textSite {
	hidden := hiddenParameters(source)
	var sites []textSite
	for _, site := range textSites(source.Parameters) {
		if !isMarkedExpression(site.text) || hidden[site.top] || hidden[site.field] {
			continue
		}
		// n8n fills some rows with an expression of its own that reads the row
		// being edited ($parameter["&key"]), to know which input to show. It
		// is no part of what the author asked for.
		if strings.Contains(site.text, `$parameter["&`) {
			continue
		}
		// The two zones of a date are one here, so an expression that is both
		// arrives once.
		if options, _ := source.Parameters["options"].(map[string]any); site.field == "options.fromTimezone" && site.text == stringParameter(options, "toTimezone") {
			continue
		}
		sites = append(sites, site)
	}
	return sites
}

// hiddenParameters are the parameters, by their top-level key or their whole
// path, that a node still holds from another setting, which n8n hides and does
// not read. Its editor drops them when it saves, so this covers the nodes whose
// files are most often written by hand or by a program; the net would call them
// lost.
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
	case "@n8n/n8n-nodes-langchain.toolHttpRequest", "n8n-nodes-base.httpRequestTool":
		// The entry on Optimize Response says what became of them.
		hide(toolResponseFields...)
	case "@n8n/n8n-nodes-langchain.informationExtractor":
		if !extractorReadsAttributes(source) {
			hide("attributes")
		}
		if !is("schemaType", "fromAttributes", "fromJson") {
			hide("jsonSchemaExample")
		}
		if !is("schemaType", "fromAttributes", "manual") {
			hide("inputSchema")
		}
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
	case "n8n-nodes-base.dateTime", "n8n-nodes-base.dateTimeTool":
		if is("action", "", "calculate") {
			hide("options.fromTimezone", "options.toTimezone")
		} else if is("operation", "", "formatDate") {
			// A switch here, which formatDateZone answers for.
			hide("options.timezone")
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

// namedText is an expression and the name of the field that holds it.
type namedText struct{ leaf, whole string }

// wholeExpression is an expression as two copies of it are compared.
func wholeExpression(text string) string { return strings.TrimPrefix(withoutSpaces(text), "=") }

// carriedTexts are the imported node's strings, to look the source's
// expressions up in.
type carriedTexts struct {
	sites []textSite
	// said is each site's text without its spaces.
	said []string
	// whole lists the sites with exactly this expression, in their order,
	// and named holds the ones under a field of a given name.
	whole map[string][]int
	named map[namedText]bool
	// used are the places that have already answered for an expression.
	used map[int]bool
	// budget is how much text may still be read for expressions that no field
	// holds as they stand. Each such one is looked for in every text, which on
	// a file made for it would take minutes.
	budget int
}

// lookupBudget is far above what a node a person wrote needs.
const lookupBudget = 64 << 20

func newCarriedTexts(sites []textSite) *carriedTexts {
	carried := &carriedTexts{
		sites: sites, said: make([]string, len(sites)), whole: map[string][]int{}, named: map[namedText]bool{},
		used: map[int]bool{}, budget: lookupBudget,
	}
	for index, site := range sites {
		carried.said[index] = withoutSpaces(site.text)
		whole := strings.TrimPrefix(carried.said[index], "=")
		carried.whole[whole] = append(carried.whole[whole], index)
		carried.named[namedText{site.leaf, whole}] = true
	}
	return carried
}

// find looks a source expression up. An expression counts as carried when
// every {{ }} of it is in one of the texts: a translator may put text around
// it, join it to others, or write it inside a longer one. A place that works is
// preferred to one that does not, since a translator may keep the n8n form
// beside its own for an export, and a field of the same name to another,
// because one expression is often used in several fields.
func (carried *carriedTexts) find(site textSite, works func(textSite) bool) (bool, textSite) {
	whole := wholeExpression(site.text)
	if index, found := carried.copyOf(site, whole, works); found {
		carried.used[index] = true
		return true, carried.sites[index]
	}
	template := strings.TrimPrefix(site.text, "=")
	bodies, err := expression.Bodies(template)
	if err != nil || len(bodies) == 0 {
		// It does not parse here, which the editor and the run say themselves;
		// what matters is that it is still there.
		bodies = []string{template}
	}
	for index, body := range bodies {
		bodies[index] = withoutSpaces(body)
	}
	best, bestScore := -1, 0
	for index, candidate := range carried.sites {
		if carried.budget <= 0 {
			break // Nothing more is read, so no other place can hold it.
		}
		if slices.ContainsFunc(bodies, func(body string) bool { return !carried.holds(index, body) }) {
			continue
		}
		exact := strings.TrimPrefix(carried.said[index], "=") == whole
		if carried.used[index] && exact {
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
		if candidate.leaf == site.leaf {
			score++
		}
		if score > bestScore {
			best, bestScore = index, score
		}
	}
	if best >= 0 {
		carried.used[best] = true
		return true, carried.sites[best]
	}
	// Several markers may hold it between them: a query's replacements are
	// bound one {{ }} at a time.
	if len(bodies) < 2 {
		return false, textSite{}
	}
	last := -1
	for _, body := range bodies {
		last = -1
		for index, candidate := range carried.sites {
			if candidate.marked && carried.holds(index, body) {
				last = index
				break
			}
		}
		if last < 0 {
			return false, textSite{}
		}
	}
	return true, carried.sites[last]
}

// copyOf is a place that evaluates exactly this expression and has not
// answered for one yet, the one under the same name if there is one.
func (carried *carriedTexts) copyOf(site textSite, whole string, works func(textSite) bool) (int, bool) {
	copies := carried.whole[whole]
	for len(copies) > 0 && carried.used[copies[0]] {
		copies = copies[1:]
	}
	carried.whole[whole] = copies
	found := -1
	for _, index := range copies {
		if carried.budget <= 0 {
			break
		}
		carried.budget -= perLookup
		if carried.used[index] || !works(carried.sites[index]) {
			continue
		}
		if carried.sites[index].leaf == site.leaf {
			return index, true
		}
		if found < 0 {
			found = index
		}
	}
	return found, found >= 0
}

// perLookup is what looking at one text costs beside reading it.
const perLookup = 32

// holds reports whether a text has this {{ }} body in it, and not only the
// start of a longer name: $json.id is not in $json.idCard.
func (carried *carriedTexts) holds(index int, body string) bool {
	if carried.budget <= 0 {
		return false
	}
	text := carried.said[index]
	carried.budget -= perLookup + len(text)
	for body != "" {
		at := strings.Index(text, body)
		if at < 0 {
			return false
		}
		rest := text[at+len(body):]
		if rest == "" || !inName(rest[0]) || !inName(body[len(body)-1]) {
			return true
		}
		text = text[at+1:]
		carried.budget -= len(text)
		if carried.budget <= 0 {
			return false
		}
	}
	return true
}

func inName(letter byte) bool {
	return letter == '_' || letter == '$' || letter >= 0x80 ||
		'0' <= letter && letter <= '9' || 'a' <= letter && letter <= 'z' || 'A' <= letter && letter <= 'Z'
}

// withoutSpaces compares two templates by what they say: a translator may
// tidy the spaces, and n8n's note on a model-filled value is taken out.
func withoutSpaces(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, n8nFromAIMarker, "")), "")
}

// saidFields are the fields a node's entries are about.
type saidFields struct {
	// reasons are what was said about each field.
	reasons map[string][]string
	// around are the places those fields are in.
	around map[string]bool
}

func newSaidFields(reported []ImportIssue) saidFields {
	said := saidFields{reasons: map[string][]string{}, around: map[string]bool{}}
	for _, issue := range reported {
		if issue.Field == "" {
			continue
		}
		said.reasons[issue.Field] = append(said.reasons[issue.Field], issue.Reason)
		for _, place := range placesAround(issue.Field) {
			said.around[place] = true
		}
	}
	return said
}

// placesAround are the fields a field is part of, outermost first.
func placesAround(field string) []string {
	var places []string
	for index := 1; index < len(field) && len(places) <= 2*deepestNamed; index++ {
		if field[index] == '.' || field[index] == '[' {
			places = append(places, field[:index])
		}
	}
	return places
}

// cover reports whether one of the node's entries is about this field: the
// field itself, something inside it, or the parameter it is part of. An entry
// about a whole options collection covers only the options it names.
func (said saidFields) cover(field string) bool {
	if len(said.reasons[field]) > 0 || said.around[field] {
		return true
	}
	for _, place := range placesAround(field) {
		reasons := said.reasons[place]
		if place != "options" {
			if len(reasons) > 0 {
				return true
			}
			continue
		}
		option, _, _ := strings.Cut(strings.TrimPrefix(field, "options."), ".")
		if slices.ContainsFunc(reasons, func(reason string) bool { return strings.Contains(reason, option) }) {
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

// shownText quotes an n8n value for the report, cut where it stops helping
// anyone find the field it is in. A report is copied into tickets and chats, so
// of an expression it shows what is computed and not the fixed text beside it,
// which in a header or a body can be a key.
func shownText(text string) string {
	const longest = 160
	if isMarkedExpression(text) {
		text = withoutFixedText(text)
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > longest {
		return strconv.Quote(string(runes[:longest]) + "…")
	}
	return strconv.Quote(string(runes))
}

// withoutFixedText puts an ellipsis for the words outside an expression's
// {{ }} and for each quoted text inside that could be a secret.
func withoutFixedText(text string) string {
	var shown strings.Builder
	outside := func(fixed string) {
		if strings.ContainsFunc(fixed, func(letter rune) bool { return unicode.IsLetter(letter) || unicode.IsDigit(letter) }) {
			fixed = "…"
		}
		shown.WriteString(fixed)
	}
	rest, _ := strings.CutPrefix(text, "=")
	shown.WriteByte('=')
	for {
		before, after, opened := strings.Cut(rest, "{{")
		outside(before)
		if !opened {
			return shown.String()
		}
		body, following, closed := strings.Cut(after, "}}")
		shown.WriteString("{{")
		shown.WriteString(withoutSecretTexts(body))
		if !closed {
			return shown.String()
		}
		shown.WriteString("}}")
		rest = following
	}
}

// withoutSecretTexts replaces the quoted texts of an expression that could be a
// secret. A name in $json["..."] or $('...') is looked up, not sent.
func withoutSecretTexts(body string) string {
	var shown strings.Builder
	for index := 0; index < len(body); index++ {
		quote := body[index]
		shown.WriteByte(quote)
		if quote != '"' && quote != '\'' && quote != '`' {
			continue
		}
		end := index + 1
		for end < len(body) && body[end] != quote {
			if body[end] == '\\' {
				end++
			}
			end++
		}
		end = min(end, len(body))
		quoted := body[index+1 : end]
		lookedUp := strings.HasSuffix(body[:index], "[") || strings.HasSuffix(body[:index], "$(")
		if !lookedUp && couldBeSecret(quoted) {
			quoted = "…"
		}
		shown.WriteString(quoted)
		if end < len(body) {
			shown.WriteByte(quote)
		}
		index = end
	}
	return shown.String()
}

// couldBeSecret is a text with a long run of letters and digits without a
// space in it, or one after the name of a way to sign in.
func couldBeSecret(text string) bool {
	lower := strings.ToLower(text)
	for _, scheme := range []string{"bearer ", "basic ", "token ", "apikey ", "sk-", "pk-"} {
		if rest, found := strings.CutPrefix(strings.TrimSpace(lower), scheme); found && rest != "" {
			return true
		}
	}
	const shortest = 16
	for _, word := range strings.FieldsFunc(text, func(letter rune) bool {
		return !unicode.IsLetter(letter) && !unicode.IsDigit(letter) && !strings.ContainsRune("-_.~+/=", letter)
	}) {
		if len(word) >= shortest && strings.ContainsFunc(word, unicode.IsLetter) && strings.ContainsFunc(word, unicode.IsDigit) {
			return true
		}
	}
	return false
}
