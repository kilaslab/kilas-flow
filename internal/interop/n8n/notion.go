package n8n

import (
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// NotionNodeType is the Notion node's canonical type.
const NotionNodeType = nodes.NotionNodeType

// The n8n side's defaults, which an export leaves out.
const (
	notionDefaultAuth     = "apiKey"
	notionDefaultResource = nodes.NotionDefaultResource
)

const notionRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not read or write Notion differently from how it was written"

const notionRuns = "it creates, reads, lists and updates database pages, creates, reads, trashes and searches pages, reads, lists and searches databases, and lists and appends blocks"

var (
	// notionParameters are the parameters each operation of n8n's version 2
	// reads at its top level, beside resource, operation and the sign-in
	// selector, and notionOptions the keys of its options collection.
	notionParameters = map[string]map[string]bool{
		"block.append":        {"blockId": true, "blockUi": true},
		"block.getAll":        {"blockId": true, "returnAll": true, "limit": true, "fetchNestedBlocks": true, "simplifyOutput": true},
		"database.get":        {"databaseId": true, "simple": true},
		"database.getAll":     {"returnAll": true, "limit": true, "simple": true},
		"database.search":     {"text": true, "returnAll": true, "limit": true, "simple": true, "options": true},
		"databasePage.create": {"databaseId": true, "title": true, "simple": true, "propertiesUi": true, "blockUi": true, "options": true},
		"databasePage.get":    {"pageId": true, "simple": true},
		"databasePage.getAll": {"databaseId": true, "returnAll": true, "limit": true, "filterType": true, "matchType": true,
			"filters": true, "filterJson": true, "simple": true, "options": true},
		"databasePage.update": {"pageId": true, "simple": true, "propertiesUi": true, "options": true},
		"page.create":         {"pageId": true, "title": true, "simple": true, "blockUi": true, "options": true},
		"page.get":            {"pageId": true, "simple": true},
		"page.archive":        {"pageId": true, "simple": true},
		"page.search":         {"text": true, "returnAll": true, "limit": true, "simple": true, "options": true},
	}
	notionOptions = map[string]map[string]bool{
		"database.search":     {"sort": true},
		"databasePage.create": {"icon": true, "iconType": true},
		"databasePage.getAll": {"downloadFiles": true, "sort": true},
		"databasePage.update": {"icon": true, "iconType": true},
		"page.create":         {"icon": true, "iconType": true},
		"page.search":         {"filter": true, "sort": true},
	}

	// The keys of a row of each collection the node reads. A key outside
	// these is something n8n's node would honour and this one would not.
	notionPropertyRowKeys = map[string]bool{
		"key": true, "type": true, "title": true, "richText": true, "textContent": true, "text": true,
		"numberValue": true, "selectValue": true, "multiSelectValue": true, "statusValue": true,
		"range": true, "includeTime": true, "date": true, "dateStart": true, "dateEnd": true, "timezone": true,
		"checkboxValue": true, "urlValue": true, "emailValue": true, "phoneValue": true,
		"peopleValue": true, "relationValue": true, "fileUrls": true,
	}
	notionBlockRowKeys     = map[string]bool{"type": true, "richText": true, "textContent": true, "text": true, "checked": true}
	notionTextRunKeys      = map[string]bool{"textType": true, "text": true, "isLink": true, "textLink": true, "annotationUi": true}
	notionAnnotationKeys   = map[string]bool{"bold": true, "italic": true, "strikethrough": true, "underline": true, "code": true, "color": true}
	notionFileRowKeys      = map[string]bool{"name": true, "url": true}
	notionConditionRowKeys = map[string]bool{
		"key": true, "type": true, "condition": true, "titleValue": true, "richTextValue": true, "numberValue": true,
		"checkboxValue": true, "selectValue": true, "multiSelectValue": true, "statusValue": true, "date": true,
		"urlValue": true, "emailValue": true, "phoneNumberValue": true, "peopleValue": true, "createdByValue": true,
		"lastEditedByValue": true, "relationValue": true,
	}
	notionSortRowKeys   = map[string]bool{"timestamp": true, "key": true, "direction": true}
	notionSearchSortKey = map[string]bool{"timestamp": true, "direction": true}
)

func notionIsV1(node Node) bool {
	return node.TypeVersion > 0 && node.TypeVersion < 2
}

// notionSelection reads the resource and operation with the defaults an
// export leaves out written in.
func notionSelection(node Node) (resource, operation string, expression bool) {
	resource, resourceIsExpression := chatSelector(node, "resource", notionDefaultResource)
	if resourceIsExpression {
		return resource, "", true
	}
	operation, operationIsExpression := chatSelector(node, "operation", nodes.NotionDefaultOperation(resource))
	return resource, operation, operationIsExpression
}

// refuseUnsupportedNotion names what the native node does not do. Version
// 1, an OAuth2 sign-in, a resource or operation it lacks, or a parameter,
// property type, block type or filter it would not honour arrives as the
// placeholder: pages written or read differently are worse than none.
func refuseUnsupportedNotion(node Node) string {
	if notionIsV1(node) {
		return "this Notion node is version 1, whose parameters KilasFlow's Notion node does not read; it reads version 2's (2 to 2.2), so the node can be re-added in n8n at its current version before importing" + notionRefusalTail
	}
	authentication, authenticationIsExpression := chatSelector(node, "authentication", notionDefaultAuth)
	if authenticationIsExpression || authentication != notionDefaultAuth {
		return "this Notion node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's Notion node signs in with an internal integration's secret (a notionApi credential)" + notionRefusalTail
	}
	resource, operation, expression := notionSelection(node)
	if expression {
		// The names are n8n's own, so an expression picks among them as it
		// does in n8n, and one the node lacks fails by name at run time.
		return ""
	}
	if !nodes.NotionSupports(resource, operation) {
		return fmt.Sprintf("this Notion node runs %s: %s, which KilasFlow's Notion node does not: %s", resource, operation, notionRuns) + notionRefusalTail
	}
	selected := resource + "." + operation
	var unknown []string
	for key := range node.Parameters {
		switch {
		case key == "resource" || key == "operation" || key == "authentication" || key == "notice":
		case strings.HasPrefix(key, "notice"):
		case !notionParameters[selected][key]:
			unknown = append(unknown, key)
		}
	}
	unknown = append(unknown, unknownKeys(node.Parameters["options"], notionOptions[selected])...)
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Sprintf("this Notion node sets %s, which KilasFlow's Notion node does not read for %s %s: %s",
			strings.Join(unknown, ", "), resource, operation, notionRuns) + notionRefusalTail
	}
	for _, check := range []func(Node, string) string{notionCheckOptions, notionCheckProperties, notionCheckBlocks, notionCheckFilters} {
		if reason := check(node, selected); reason != "" {
			return "this Notion node " + reason + notionRefusalTail
		}
	}
	return ""
}

// notionLiteral reads a parameter that is literal text, and reports an
// expression, which is judged only when it runs.
func notionLiteral(value any) (string, bool) {
	text, isText := value.(string)
	if !isText || strings.HasPrefix(text, "=") {
		return "", false
	}
	return strings.TrimSpace(text), true
}

// notionRows reads the rows of a fixed collection's group: absent is none,
// and anything not a list of objects is reported.
func notionRows(collection any, group string) ([]map[string]any, bool) {
	if collection == nil {
		return nil, true
	}
	object, isObject := collection.(map[string]any)
	if !isObject {
		return nil, false
	}
	raw, present := object[group]
	if !present || raw == nil {
		return nil, true
	}
	if single, isObject := raw.(map[string]any); isObject {
		return []map[string]any{single}, true
	}
	list, isList := raw.([]any)
	if !isList {
		return nil, false
	}
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		row, isRow := entry.(map[string]any)
		if !isRow {
			return nil, false
		}
		rows = append(rows, row)
	}
	return rows, true
}

func notionRowUnknown(row map[string]any, known map[string]bool) []string {
	unknown := make([]string, 0)
	for _, key := range sortedKeys(row) {
		if !known[key] {
			unknown = append(unknown, key)
		}
	}
	return unknown
}

// notionTypeField is a row's hidden type field: n8n fills it from the key
// with this expression, which says nothing the key does not.
func notionTypeField(row map[string]any) (kept bool, reason string) {
	value, present := row["type"]
	if !present {
		return false, ""
	}
	_, kind := nodes.NotionPropertyKey(stringFrom(row["key"]))
	if text, literal := notionLiteral(value); literal {
		if text == kind || text == "" {
			return false, ""
		}
		return true, fmt.Sprintf("gives a row keyed %q the type %q", stringFrom(row["key"]), text)
	}
	text := stringFrom(value)
	if marker, isMarker := value.(map[string]any); isMarker && isExpressionMarker(marker) {
		text = stringFrom(marker["value"])
	}
	if strings.Contains(text, "&key") && strings.Contains(text, `split("|")[1]`) {
		return false, ""
	}
	return true, fmt.Sprintf("gives a row keyed %q its type by an expression of its own", stringFrom(row["key"]))
}

// notionCheckRichText checks a row's formatted text runs: plain text only,
// since a mention or an equation is not written here.
func notionCheckRichText(row map[string]any, where string) string {
	if rich, literal := row["richText"].(bool); literal && !rich {
		return ""
	}
	runs, ok := notionRows(row["text"], "text")
	if !ok {
		return where + " holds formatted text that is not a list of text runs"
	}
	for _, run := range runs {
		if unknown := notionRowUnknown(run, notionTextRunKeys); len(unknown) > 0 {
			return fmt.Sprintf("%s sets %s on a text run, which KilasFlow's Notion node does not write", where, strings.Join(unknown, ", "))
		}
		if textType, literal := notionLiteral(run["textType"]); literal && textType != "" && textType != "text" {
			return fmt.Sprintf("%s writes a %s text run, and KilasFlow's Notion node writes plain text runs only", where, textType)
		}
		annotations, _ := run["annotationUi"].(map[string]any)
		if unknown := notionRowUnknown(annotations, notionAnnotationKeys); len(unknown) > 0 {
			return fmt.Sprintf("%s sets the annotation %s, which KilasFlow's Notion node does not write", where, strings.Join(unknown, ", "))
		}
	}
	return ""
}

func notionCheckOptions(node Node, selected string) string {
	options, _ := node.Parameters["options"].(map[string]any)
	if download, present := options["downloadFiles"]; present {
		if on, literal := download.(bool); !literal || on {
			return "downloads the files of the pages it lists, which KilasFlow's Notion node does not: it outputs their links"
		}
	}
	if iconType, literal := notionLiteral(options["iconType"]); literal && iconType != "" && iconType != "emoji" && iconType != "file" {
		return fmt.Sprintf("sets an icon of type %q, and KilasFlow's Notion node sets an emoji or an image link", iconType)
	}
	if sort, present := options["sort"]; present {
		known := notionSortRowKeys
		if strings.HasSuffix(selected, ".search") {
			known = notionSearchSortKey
		}
		rows, ok := notionRows(sort, "sortValue")
		if !ok {
			return "sorts by something that is not a list of sorts"
		}
		for _, row := range rows {
			if unknown := notionRowUnknown(row, known); len(unknown) > 0 {
				return fmt.Sprintf("sets %s on a sort, which KilasFlow's Notion node does not read for %s", strings.Join(unknown, ", "), selected)
			}
		}
	}
	if filter, present := options["filter"]; present {
		rows, ok := notionRows(filter, "filters")
		if !ok {
			return "filters its search by something that is not a filter"
		}
		for _, row := range rows {
			if unknown := notionRowUnknown(row, map[string]bool{"property": true, "value": true}); len(unknown) > 0 {
				return fmt.Sprintf("sets %s on its search filter, which KilasFlow's Notion node does not read", strings.Join(unknown, ", "))
			}
		}
	}
	return ""
}

func notionCheckProperties(node Node, _ string) string {
	rows, ok := notionRows(node.Parameters["propertiesUi"], "propertyValues")
	if !ok {
		return "writes properties that are not a list of property rows"
	}
	for index, row := range rows {
		where := fmt.Sprintf("property row %d", index+1)
		if unknown := notionRowUnknown(row, notionPropertyRowKeys); len(unknown) > 0 {
			return fmt.Sprintf("sets %s on %s, which KilasFlow's Notion node does not write", strings.Join(unknown, ", "), where)
		}
		if kept, reason := notionTypeField(row); kept {
			return reason
		}
		if key, literal := notionLiteral(row["key"]); literal {
			name, kind := nodes.NotionPropertyKey(key)
			if name == "" {
				return where + " names no property"
			}
			if kind != "" && !nodes.NotionWritableTypes[kind] {
				return fmt.Sprintf("writes the %s property %q, which KilasFlow's Notion node does not write", kind, name)
			}
		}
		if reason := notionCheckRichText(row, where); reason != "" {
			return reason
		}
		files, ok := notionRows(row["fileUrls"], "fileUrl")
		if !ok {
			return where + " holds files that are not a list of links"
		}
		for _, file := range files {
			if unknown := notionRowUnknown(file, notionFileRowKeys); len(unknown) > 0 {
				return fmt.Sprintf("sets %s on a file of %s, which KilasFlow's Notion node does not write", strings.Join(unknown, ", "), where)
			}
		}
	}
	return ""
}

func notionCheckBlocks(node Node, _ string) string {
	rows, ok := notionRows(node.Parameters["blockUi"], "blockValues")
	if !ok {
		return "adds blocks that are not a list of block rows"
	}
	for index, row := range rows {
		where := fmt.Sprintf("block %d", index+1)
		if unknown := notionRowUnknown(row, notionBlockRowKeys); len(unknown) > 0 {
			return fmt.Sprintf("sets %s on %s, which KilasFlow's Notion node does not write", strings.Join(unknown, ", "), where)
		}
		if kind, literal := notionLiteral(row["type"]); literal && kind != "" && !nodes.NotionBlockTypes[kind] {
			return fmt.Sprintf("adds a %s block, and KilasFlow's Notion node adds paragraphs, headings, list items, to-dos, toggles and quotes", kind)
		}
		if reason := notionCheckRichText(row, where); reason != "" {
			return reason
		}
	}
	return ""
}

func notionCheckFilters(node Node, selected string) string {
	if selected != "databasePage.getAll" {
		return ""
	}
	filterType, literal := notionLiteral(node.Parameters["filterType"])
	if !literal {
		if _, present := node.Parameters["filterType"]; present {
			return "picks its kind of filter with an expression, which KilasFlow's Notion node reads only as none, manual or json"
		}
		filterType = "none"
	}
	switch filterType {
	case "none":
	case "manual":
		if matchType, literal := notionLiteral(node.Parameters["matchType"]); literal && matchType != "" && matchType != "anyFilter" && matchType != "allFilters" {
			return fmt.Sprintf("matches its filters by %q, and KilasFlow's Notion node matches any or all", matchType)
		}
		rows, ok := notionRows(node.Parameters["filters"], "conditions")
		if !ok {
			return "filters by conditions that are not a list"
		}
		if len(rows) > 100 {
			return fmt.Sprintf("filters by %d conditions, and Notion compares at most 100", len(rows))
		}
		for index, row := range rows {
			where := fmt.Sprintf("condition %d", index+1)
			if unknown := notionRowUnknown(row, notionConditionRowKeys); len(unknown) > 0 {
				return fmt.Sprintf("sets %s on %s, which KilasFlow's Notion node does not compare", strings.Join(unknown, ", "), where)
			}
			if kept, reason := notionTypeField(row); kept {
				return reason
			}
			key, keyLiteral := notionLiteral(row["key"])
			if !keyLiteral {
				continue
			}
			name, kind := nodes.NotionPropertyKey(key)
			if name == "" || kind == "" {
				return fmt.Sprintf("filters %s by %q, which names no property and type", where, key)
			}
			if !nodes.NotionFilterTypes[kind] || nodes.NotionConditions[kind] == nil {
				return fmt.Sprintf("filters by the %s property %q, which KilasFlow's Notion node does not compare in a manual filter", kind, name)
			}
			condition, conditionLiteral := notionLiteral(row["condition"])
			if conditionLiteral && condition == "" {
				condition = "equals"
			}
			if conditionLiteral && !nodes.NotionConditionAllowed(kind, condition) {
				return fmt.Sprintf("compares the %s property %q by %q, which KilasFlow's Notion node does not", kind, name, condition)
			}
		}
	case "json":
		raw, present := node.Parameters["filterJson"]
		if text, isText := raw.(string); present && (!isText || !strings.HasPrefix(text, "=")) {
			if _, err := nodes.NotionFilterJSON(raw); err != nil {
				return "filters by JSON that Notion would refuse: " + err.Error()
			}
		}
	default:
		return fmt.Sprintf("filters by %q, and KilasFlow's Notion node filters by none, manual conditions or JSON", filterType)
	}
	return ""
}

// notionToKilas carries version 2's parameters across under their own names,
// writing down the defaults an export leaves out and dropping the hidden type
// field n8n derives from each row's key.
func notionToKilas(node Node) (map[string]any, []Unsupported) {
	resource, operation, expression := notionSelection(node)
	parameters := make(map[string]any, len(node.Parameters)+2)
	for _, key := range sortedKeys(node.Parameters) {
		if key == "authentication" || strings.HasPrefix(key, "notice") {
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}
	for _, group := range [][2]string{{"propertiesUi", "propertyValues"}, {"filters", "conditions"}} {
		rows, _ := notionRows(parameters[group[0]], group[1])
		for _, row := range rows {
			if kept, _ := notionTypeField(row); !kept {
				delete(row, "type")
			}
		}
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = resource
	}
	if !expression {
		parameters["operation"] = operation
	}
	// n8n simplifies dates and people its own way, which the expressions after
	// the node read.
	if pages := resource == nodes.NotionResourcePage || resource == nodes.NotionResourceDatabasePage; (pages || expression) && parameters["simple"] != false {
		parameters["propertyValues"] = "detailed"
	}
	// Simplify Output came with version 2.1, on by default, and version 2
	// lists blocks as Notion answers them whatever the parameter says. The
	// native node's default is off, so the setting is written down either way.
	if node.TypeVersion > 2 {
		if _, present := parameters["simplifyOutput"]; !present {
			parameters["simplifyOutput"] = true
		}
	} else {
		delete(parameters, "simplifyOutput")
	}
	issues := make([]Unsupported, 0)
	if !expression && resource == nodes.NotionResourceBlock && operation == nodes.NotionOperationGetAll && truthyParameter(parameters["fetchNestedBlocks"]) {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "fetchNestedBlocks",
			Reason: "nested blocks are followed at most 10 levels deep; a block deeper than that keeps has_children and its children are not read",
		})
	}
	return parameters, issues
}

func truthyParameter(value any) bool {
	on, _ := value.(bool)
	return on
}

// notionToN8N writes the parameters back as n8n's version 2 saves them:
// expressions with their `=`, and the defaults left out.
func notionToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, _ := parameters["resource"].(string)
	if resource == notionDefaultResource {
		delete(parameters, "resource")
	}
	if resource == "" {
		resource = notionDefaultResource
	}
	operation, isText := parameters["operation"].(string)
	if selected := resource + "." + operation; notionParameters[selected] != nil {
		// The option to archive has its own line in the report, below.
		read := maps.Clone(notionOptions[selected])
		if read == nil {
			read = map[string]bool{}
		}
		read["archive"] = true
		keepRead(parameters, notionParameters[selected], map[string]map[string]bool{"options": read})
	}
	if isText && operation == nodes.NotionDefaultOperation(resource) {
		delete(parameters, "operation")
	}
	// n8n's Simplify Output is on unless saved off; the native node's is off
	// unless set on, so a list of blocks that is not simplified says so.
	// An expression in resource or operation may pick a list of blocks.
	// Version 2 has no Simplify Output and lists blocks as Notion answers
	// them, which is the native node's off; a node set on, or to an
	// expression, is written at 2.1 (notionMinimumVersion).
	listsBlocks := (resource == nodes.NotionResourceBlock || strings.HasPrefix(resource, "=")) &&
		(operation == nodes.NotionOperationGetAll || strings.HasPrefix(operation, "="))
	switch {
	case parameters["simplifyOutput"] == true || !listsBlocks || node.TypeVersion.Float() == 2:
		delete(parameters, "simplifyOutput")
	case parameters["simplifyOutput"] == nil:
		parameters["simplifyOutput"] = false
	}
	delete(parameters, "propertyValues")
	var lossy []Lossy
	if options, _ := parameters["options"].(map[string]any); options["archive"] != nil {
		// Moving a page to the trash on update is this node's own option;
		// n8n's version 2 has none, so the export leaves it out and says so.
		delete(options, "archive")
		lossy = append(lossy, Lossy{Severity: SeverityDropped, Field: "options.archive", Reason: "n8n's Notion node has no option to move a page to the trash on update; use its Page Archive operation"})
	}
	return parameters, lossy
}

// notionMinimumVersion writes a node that simplifies the blocks it lists, or
// decides that per item, at 2.1, the first version with Simplify Output.
func notionMinimumVersion(node workflow.Node) float64 {
	switch value := node.Parameters["simplifyOutput"].(type) {
	case bool:
		if value {
			return 2.1
		}
	case string:
		return 2.1
	}
	return 0
}
