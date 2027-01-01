package nodes

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file holds the Notion node's translations: IDs and links to IDs, the
// property rows of n8n's editor to Notion's property values and back to
// plain values, text to rich text, block rows to blocks, and filters and
// sorts to the query Notion reads.

// notionTextLimit is the most characters one rich text object carries;
// longer text is sent as several.
const notionTextLimit = 2000

var (
	notionDashedID   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	notionUndashedID = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
	// notionIDInText finds an ID inside a link's path or fragment, dashed or
	// not, and not as part of a longer run of hex digits.
	notionIDInText   = regexp.MustCompile(`(?:^|[^0-9a-fA-F])([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}|[0-9a-fA-F]{32})(?:$|[^0-9a-fA-F])`)
	notionDatePrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	notionZoneSuffix = regexp.MustCompile(`(?:Z|[+-]\d{2}:?\d{2})$`)
)

// NormaliseNotionID reads a Notion ID from an ID, dashed or not, or from a
// link to a page, database or block on notion.so, notion.site or notion.com.
// A link names a page or database by the last ID in its path; with block set,
// an ID after the # names a block in the page and wins. A view's ?v= is
// never read. The answer is the dashed, lower-case form, safe in a path.
func NormaliseNotionID(value string, block bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("it is empty")
	}
	if notionDashedID.MatchString(value) {
		return strings.ToLower(value), nil
	}
	if notionUndashedID.MatchString(value) {
		return notionDash(value), nil
	}
	link := value
	if !strings.Contains(link, "://") {
		lower := strings.ToLower(link)
		if !strings.HasPrefix(lower, "www.notion.") && !strings.HasPrefix(lower, "notion.") && !strings.Contains(strings.SplitN(lower, "/", 2)[0], ".notion.") {
			return "", fmt.Errorf("%q is not a Notion ID or link", truncateUTF8(value, 80))
		}
		link = "https://" + link
	}
	parsed, err := url.Parse(link)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", fmt.Errorf("%q is not a Notion ID or link", truncateUTF8(value, 80))
	}
	host := strings.ToLower(parsed.Hostname())
	if !notionHost(host) {
		return "", fmt.Errorf("%q is a link to %s, not to Notion", truncateUTF8(value, 80), host)
	}
	if block && parsed.Fragment != "" {
		if id := notionLastID(parsed.Fragment); id != "" {
			return id, nil
		}
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index := len(segments) - 1; index >= 0; index-- {
		if id := notionLastID(segments[index]); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("the link %q names no page, database or block ID", truncateUTF8(value, 80))
}

func notionHost(host string) bool {
	for _, domain := range []string{"notion.so", "notion.site", "notion.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func notionLastID(text string) string {
	matches := notionIDInText.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return ""
	}
	id := strings.ReplaceAll(matches[len(matches)-1][1], "-", "")
	return notionDash(id)
}

func notionDash(id string) string {
	id = strings.ToLower(id)
	return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:32]
}

// notionIDParameter reads a resource locator or plain parameter as an ID.
func notionIDParameter(ir workflow.IRNode, key, noun string, block bool) (string, error) {
	id, err := NormaliseNotionID(locatorValue(ir.Parameters[key]), block)
	if err != nil {
		return "", fmt.Errorf("node %q: the %s (%s): %v", ir.Name, noun, key, err)
	}
	return id, nil
}

// --- Reading property values ------------------------------------------------

// NotionSnakeCase names a property the way a simplified page's keys do:
// lower-case words joined by underscores, with a word break at every change
// from lower to upper case, between letters and digits and at anything that
// is neither. "Due Date" is due_date, "taskID2" is task_id_2.
func NotionSnakeCase(name string) string {
	runes := []rune(name)
	words := []string{}
	var current []rune
	flush := func() {
		if len(current) > 0 {
			words = append(words, strings.ToLower(string(current)))
			current = nil
		}
	}
	kind := func(r rune) int {
		switch {
		case unicode.IsUpper(r):
			return 1
		case unicode.IsLetter(r):
			return 2
		case unicode.IsDigit(r):
			return 3
		}
		return 0
	}
	for index, r := range runes {
		this := kind(r)
		if this == 0 {
			flush()
			continue
		}
		if len(current) > 0 {
			previous := kind(current[len(current)-1])
			switch {
			case this == 3 && previous != 3, this != 3 && previous == 3:
				flush()
			case this == 1 && previous == 2:
				flush()
			case this == 1 && previous == 1 && index+1 < len(runes) && kind(runes[index+1]) == 2:
				flush()
			}
		}
		current = append(current, r)
	}
	flush()
	return strings.Join(words, "_")
}

// notionPlainText joins a rich text list's plain text.
func notionPlainText(raw any) string {
	list, _ := raw.([]any)
	var text strings.Builder
	for _, entry := range list {
		run := mapValue(entry)
		if plain, isText := run["plain_text"].(string); isText {
			text.WriteString(plain)
			continue
		}
		if content, isText := mapValue(run["text"])["content"].(string); isText {
			text.WriteString(content)
		}
	}
	return text.String()
}

// NotionSimpleValue is a property value read as a plain value: text for
// title, rich text, URL, email and phone; a number; an option's name for
// select and status, a list of names for multi-select; the start of a date,
// or {start, end} for a range; a list of IDs for people and relations; a list
// of links for files; a formula's result; a rollup's number, date or list;
// the ID of a created or last-edited by user; the timestamp of a created or
// last-edited time. A type it does not know comes as Notion gave it.
func NotionSimpleValue(property map[string]any) any {
	kind, _ := property["type"].(string)
	value := property[kind]
	switch kind {
	case "title", "rich_text":
		return notionPlainText(value)
	case "select", "status":
		if option := mapValue(value); option != nil {
			return option["name"]
		}
		return nil
	case "multi_select":
		names := []any{}
		for _, option := range listValue(value) {
			names = append(names, mapValue(option)["name"])
		}
		return names
	case "date":
		return notionSimpleDate(value)
	case "people", "relation":
		ids := []any{}
		for _, entry := range listValue(value) {
			ids = append(ids, mapValue(entry)["id"])
		}
		return ids
	case "files":
		links := []any{}
		for _, entry := range listValue(value) {
			file := mapValue(entry)
			fileKind, _ := file["type"].(string)
			if link := mapValue(file[fileKind])["url"]; link != nil {
				links = append(links, link)
			}
		}
		return links
	case "created_by", "last_edited_by":
		if user := mapValue(value); user != nil {
			return user["id"]
		}
		return nil
	case "formula":
		formula := mapValue(value)
		resultKind, _ := formula["type"].(string)
		if resultKind == "date" {
			return notionSimpleDate(formula["date"])
		}
		return formula[resultKind]
	case "rollup":
		rollup := mapValue(value)
		resultKind, _ := rollup["type"].(string)
		switch resultKind {
		case "date":
			return notionSimpleDate(rollup["date"])
		case "array":
			values := []any{}
			for _, entry := range listValue(rollup["array"]) {
				values = append(values, NotionSimpleValue(mapValue(entry)))
			}
			return values
		}
		return rollup[resultKind]
	case "unique_id":
		unique := mapValue(value)
		if prefix, _ := unique["prefix"].(string); prefix != "" && unique["number"] != nil {
			return prefix + "-" + textValue(unique["number"], "")
		}
		return unique["number"]
	}
	return value
}

// notionValuesDetailed is the choice of Property values that an import from
// n8n makes.
const notionValuesDetailed = "detailed"

// notionDetailedValue is a property value in the form n8n simplifies it to,
// which differs for three kinds: a date is {start, end, time_zone} also when
// it has no end, a person is their email, and who made or changed a page is
// their name.
func notionDetailedValue(property map[string]any) any {
	kind, _ := property["type"].(string)
	switch kind {
	case "date":
		return property["date"]
	case "formula":
		if formula := mapValue(property["formula"]); formula["type"] == "date" {
			return formula["date"]
		}
	case "rollup":
		if rollup := mapValue(property["rollup"]); rollup["type"] == "array" {
			values := []any{}
			for _, entry := range listValue(rollup["array"]) {
				values = append(values, notionDetailedValue(mapValue(entry)))
			}
			return values
		}
	case "people":
		emails := []any{}
		for _, entry := range listValue(property["people"]) {
			emails = append(emails, mapValue(mapValue(entry)["person"])["email"])
		}
		return emails
	case "created_by", "last_edited_by":
		return mapValue(property[kind])["name"]
	}
	return NotionSimpleValue(property)
}

func notionSimpleDate(raw any) any {
	date := mapValue(raw)
	if date == nil {
		return nil
	}
	if date["end"] == nil {
		return date["start"]
	}
	return map[string]any{"start": date["start"], "end": date["end"]}
}

func listValue(raw any) []any {
	list, _ := raw.([]any)
	return list
}

// NotionSimplifyPage flattens a page: its ID, its title as name, its link,
// and each property as property_<snake_case name>.
func NotionSimplifyPage(page map[string]any) map[string]any {
	return notionSimplifyPage(page, NotionSimpleValue)
}

func notionSimplifyPage(page map[string]any, valueOf func(map[string]any) any) map[string]any {
	simple := map[string]any{"id": page["id"], "name": "", "url": page["url"]}
	properties := mapValue(page["properties"])
	for _, name := range sortedMapKeys(properties) {
		property := mapValue(properties[name])
		if property["type"] == "title" {
			simple["name"] = notionPlainText(property["title"])
		}
		simple["property_"+NotionSnakeCase(name)] = valueOf(property)
	}
	return simple
}

// notionSimplifyDatabase is a database or data source as its ID, name and
// link. A data source is named by the database it belongs to, which is the ID
// the node's Database parameter takes.
func notionSimplifyDatabase(object map[string]any) map[string]any {
	id := object["id"]
	if object["object"] == "data_source" {
		if database := mapValue(object["parent"])["database_id"]; database != nil {
			id = database
		}
	}
	link := object["url"]
	if link == nil {
		if text, isText := id.(string); isText {
			link = "https://www.notion.so/" + strings.ReplaceAll(text, "-", "")
		}
	}
	return map[string]any{"id": id, "name": notionPlainText(object["title"]), "url": link}
}

// --- Writing property values ------------------------------------------------

// NotionPropertyKey splits a property row's key, Name|type, at its last bar.
// A key without one names the property alone.
func NotionPropertyKey(key string) (name, kind string) {
	cut := strings.LastIndex(key, "|")
	if cut < 0 {
		return strings.TrimSpace(key), ""
	}
	return strings.TrimSpace(key[:cut]), strings.TrimSpace(key[cut+1:])
}

// notionTextRuns cuts text into rich text objects of at most the limit, which
// Notion counts as JavaScript does: an emoji is two.
func notionTextRuns(text string) []any {
	runs := []any{}
	for text != "" {
		cut, length := len(text), 0
		for at, r := range text {
			if length += utf16.RuneLen(r); length > notionTextLimit {
				cut = at
				break
			}
		}
		runs = append(runs, map[string]any{"type": "text", "text": map[string]any{"content": text[:cut]}})
		text = text[cut:]
	}
	return runs
}

// notionRichText reads a row's text: its plain text, or with Rich Text on its
// list of formatted runs.
func notionRichText(row map[string]any) ([]any, error) {
	if !outlookTruthy(row["richText"]) {
		return notionTextRuns(textValue(row["textContent"], "")), nil
	}
	entries, listed := supabaseCollectionRows(row["text"], "text")
	if !listed {
		return nil, fmt.Errorf("its text runs are not a list")
	}
	runs := []any{}
	for _, entry := range entries {
		kind := strings.TrimSpace(textValue(entry["textType"], "text"))
		if kind != "text" {
			return nil, fmt.Errorf("a text run of type %q is not written by this node; only plain text runs are", kind)
		}
		pieces := notionTextRuns(textValue(entry["text"], ""))
		annotations := map[string]any{}
		for key, value := range mapValue(entry["annotationUi"]) {
			switch key {
			case "bold", "italic", "strikethrough", "underline", "code":
				annotations[key] = outlookTruthy(value)
			case "color":
				if color := strings.TrimSpace(textValue(value, "")); color != "" {
					annotations[key] = color
				}
			default:
				return nil, fmt.Errorf("the annotation %q is not one Notion has", key)
			}
		}
		for _, piece := range pieces {
			run := mapValue(piece)
			if outlookTruthy(entry["isLink"]) {
				if link := strings.TrimSpace(textValue(entry["textLink"], "")); link != "" {
					mapValue(run["text"])["link"] = map[string]any{"url": link}
				}
			}
			if len(annotations) > 0 {
				run["annotations"] = annotations
			}
			runs = append(runs, run)
		}
	}
	return runs, nil
}

// notionList reads a list parameter: a list, or text separated by commas.
func notionList(raw any) []string {
	values := []string{}
	switch typed := raw.(type) {
	case []any:
		for _, entry := range typed {
			if text := strings.TrimSpace(textValue(entry, "")); text != "" {
				values = append(values, text)
			}
		}
	case nil:
	default:
		for _, part := range strings.Split(textValue(typed, ""), ",") {
			if text := strings.TrimSpace(part); text != "" {
				values = append(values, text)
			}
		}
	}
	return values
}

// NotionPropertyValue builds the value Notion writes into a property of the
// given type from a property row of n8n's editor.
func NotionPropertyValue(kind string, row map[string]any) (any, error) {
	return notionPropertyValue(kind, row, time.UTC)
}

// notionPropertyValue reads a date without an offset in location, the
// workflow's zone.
func notionPropertyValue(kind string, row map[string]any, location *time.Location) (any, error) {
	switch kind {
	case "title":
		return map[string]any{"title": notionTextRuns(textValue(row["title"], ""))}, nil
	case "rich_text":
		runs, err := notionRichText(row)
		if err != nil {
			return nil, err
		}
		return map[string]any{"rich_text": runs}, nil
	case "number":
		raw := row["numberValue"]
		if raw == nil || strings.TrimSpace(textValue(raw, "")) == "" {
			return map[string]any{"number": nil}, nil
		}
		number, err := strconv.ParseFloat(strings.TrimSpace(textValue(raw, "")), 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", truncateUTF8(textValue(raw, ""), 40))
		}
		return map[string]any{"number": number}, nil
	case "select", "status":
		field := "selectValue"
		if kind == "status" {
			field = "statusValue"
		}
		name := strings.TrimSpace(textValue(row[field], ""))
		if name == "" {
			return map[string]any{kind: nil}, nil
		}
		return map[string]any{kind: map[string]any{"name": name}}, nil
	case "multi_select":
		options := []any{}
		for _, name := range notionList(row["multiSelectValue"]) {
			options = append(options, map[string]any{"name": name})
		}
		return map[string]any{"multi_select": options}, nil
	case "date":
		return notionDateValue(row, location)
	case "checkbox":
		return map[string]any{"checkbox": outlookTruthy(row["checkboxValue"])}, nil
	case "url", "email", "phone_number":
		field := map[string]string{"url": "urlValue", "email": "emailValue", "phone_number": "phoneValue"}[kind]
		text := strings.TrimSpace(textValue(row[field], ""))
		if text == "" {
			return map[string]any{kind: nil}, nil
		}
		return map[string]any{kind: text}, nil
	case "people":
		people := []any{}
		for _, id := range notionList(row["peopleValue"]) {
			if normal, err := NormaliseNotionID(id, false); err == nil {
				id = normal
			}
			people = append(people, map[string]any{"object": "user", "id": id})
		}
		return map[string]any{"people": people}, nil
	case "relation":
		related := []any{}
		for _, id := range notionList(row["relationValue"]) {
			normal, err := NormaliseNotionID(id, false)
			if err != nil {
				return nil, fmt.Errorf("a related page: %v", err)
			}
			related = append(related, map[string]any{"id": normal})
		}
		return map[string]any{"relation": related}, nil
	case "files":
		entries, listed := supabaseCollectionRows(row["fileUrls"], "fileUrl")
		if !listed {
			return nil, fmt.Errorf("its files are not a list")
		}
		files := []any{}
		for _, entry := range entries {
			link := strings.TrimSpace(textValue(entry["url"], ""))
			if link == "" {
				continue
			}
			name := strings.TrimSpace(textValue(entry["name"], link))
			files = append(files, map[string]any{"name": truncateUTF8(name, 100), "type": "external", "external": map[string]any{"url": link}})
		}
		return map[string]any{"files": files}, nil
	case "":
		return nil, fmt.Errorf("its key names no type; write it as Name|type")
	}
	return nil, fmt.Errorf("a %s property is not written by this node: Notion computes it, or the node does not send it", kind)
}

// notionMoment is a date and time as Notion is to read it. Notion takes one
// without an offset for UTC, so it gets the offset of location, where its
// writer meant it. A day alone stays one.
func notionMoment(raw any, location *time.Location) string {
	text := strings.TrimSpace(textValue(raw, ""))
	if len(text) <= 10 || notionZoneSuffix.MatchString(text) {
		return text
	}
	moment, found, err := parseGoogleTime(raw, location)
	if err != nil || !found {
		return text
	}
	return moment.Format(time.RFC3339Nano)
}

func notionDateValue(row map[string]any, location *time.Location) (any, error) {
	includeTime := true
	if raw, present := row["includeTime"]; present && raw != nil {
		includeTime = outlookTruthy(raw)
	}
	zone := strings.TrimSpace(textValue(row["timezone"], "default"))
	named := zone != "default" && zone != ""
	if named {
		chosen, err := time.LoadLocation(zone)
		if err != nil {
			return nil, fmt.Errorf("%q is not a time zone name such as Asia/Jakarta", truncateUTF8(zone, 40))
		}
		location = chosen
	}
	shape := func(raw any) any {
		text := strings.TrimSpace(textValue(raw, ""))
		switch {
		case text == "":
			return nil
		case len(text) <= 10:
			return text
		case includeTime && !named:
			return notionMoment(raw, location)
		}
		// The day, or the time on the clocks of a named zone, which Notion
		// takes without an offset.
		moment, found, err := parseGoogleTime(raw, location)
		switch {
		case err != nil || !found:
			if !includeTime && notionDatePrefix.MatchString(text) {
				return text[:10]
			}
			return text
		case !includeTime:
			return moment.In(location).Format(time.DateOnly)
		}
		return moment.In(location).Format("2006-01-02T15:04:05.999999999")
	}
	date := map[string]any{}
	if outlookTruthy(row["range"]) {
		date["start"], date["end"] = shape(row["dateStart"]), shape(row["dateEnd"])
	} else {
		date["start"] = shape(row["date"])
	}
	if date["start"] == nil {
		if date["end"] != nil {
			return nil, fmt.Errorf("a date range needs its start")
		}
		return map[string]any{"date": nil}, nil
	}
	if named && includeTime {
		date["time_zone"] = zone
	}
	return map[string]any{"date": date}, nil
}

// notionProperties builds the properties of a create or update from the
// property rows. kindOf answers the type of a property whose key names none.
func notionProperties(raw any, location *time.Location, kindOf func(name string) (string, error)) (map[string]any, error) {
	rows, listed := supabaseCollectionRows(raw, "propertyValues")
	if !listed {
		return nil, fmt.Errorf("Properties is not a list of property rows")
	}
	properties := map[string]any{}
	for index, row := range rows {
		name, kind := NotionPropertyKey(textValue(row["key"], ""))
		if name == "" {
			return nil, fmt.Errorf("property row %d names no property", index+1)
		}
		if kind == "" && kindOf != nil {
			found, err := kindOf(name)
			if err != nil {
				return nil, err
			}
			kind = found
		}
		value, err := notionPropertyValue(kind, row, location)
		if err != nil {
			return nil, fmt.Errorf("property %q: %v", name, err)
		}
		properties[name] = value
	}
	return properties, nil
}

// --- Blocks -----------------------------------------------------------------

// notionBlocks builds the text blocks of the block rows.
func notionBlocks(raw any) ([]any, error) {
	rows, listed := supabaseCollectionRows(raw, "blockValues")
	if !listed {
		return nil, fmt.Errorf("Blocks is not a list of block rows")
	}
	blocks := make([]any, 0, len(rows))
	for index, row := range rows {
		kind := strings.TrimSpace(textValue(row["type"], "paragraph"))
		if !NotionBlockTypes[kind] {
			return nil, fmt.Errorf("block %d is a %s, which this node does not write; it writes paragraphs, headings, list items, to-dos, toggles and quotes", index+1, kind)
		}
		runs, err := notionRichText(row)
		if err != nil {
			return nil, fmt.Errorf("block %d: %v", index+1, err)
		}
		body := map[string]any{"rich_text": runs}
		if kind == "to_do" {
			body["checked"] = outlookTruthy(row["checked"])
		}
		blocks = append(blocks, map[string]any{"object": "block", "type": kind, kind: body})
	}
	return blocks, nil
}

// --- Filters and sorts ------------------------------------------------------

var (
	notionTextConditions   = []string{"equals", "does_not_equal", "contains", "does_not_contain", "starts_with", "ends_with", "is_empty", "is_not_empty"}
	notionNumberConditions = []string{"equals", "does_not_equal", "greater_than", "less_than", "greater_than_or_equal_to", "less_than_or_equal_to", "is_empty", "is_not_empty"}
	notionOptionConditions = []string{"equals", "does_not_equal", "is_empty", "is_not_empty"}
	notionListConditions   = []string{"contains", "does_not_contain", "is_empty", "is_not_empty"}
	notionDateConditions   = []string{"equals", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty",
		"past_week", "past_month", "past_year", "next_week", "next_month", "next_year", "this_week"}

	// NotionConditions are the conditions a manual filter compares each
	// property type by.
	NotionConditions = map[string][]string{
		"title": notionTextConditions, "rich_text": notionTextConditions, "url": notionTextConditions,
		"email": notionTextConditions, "phone_number": notionTextConditions,
		"number":   notionNumberConditions,
		"checkbox": {"equals", "does_not_equal"},
		"select":   notionOptionConditions, "status": notionOptionConditions,
		"multi_select": notionListConditions, "people": notionListConditions, "created_by": notionListConditions,
		"last_edited_by": notionListConditions, "relation": notionListConditions,
		"date": notionDateConditions, "created_time": notionDateConditions, "last_edited_time": notionDateConditions,
		"files": {"is_empty", "is_not_empty"},
	}

	notionConditionsAll = []string{
		"after", "before", "contains", "does_not_contain", "does_not_equal", "ends_with", "equals", "greater_than",
		"greater_than_or_equal_to", "is_empty", "is_not_empty", "less_than", "less_than_or_equal_to", "next_month",
		"next_week", "next_year", "on_or_after", "on_or_before", "past_month", "past_week", "past_year", "starts_with", "this_week",
	}

	// notionConditionField is the row field each type's value is read from.
	notionConditionField = map[string]string{
		"title": "titleValue", "rich_text": "richTextValue", "url": "urlValue", "email": "emailValue",
		"phone_number": "phoneNumberValue", "number": "numberValue", "checkbox": "checkboxValue",
		"select": "selectValue", "status": "statusValue", "multi_select": "multiSelectValue",
		"people": "peopleValue", "created_by": "createdByValue", "last_edited_by": "lastEditedByValue",
		"relation": "relationValue", "date": "date", "created_time": "date", "last_edited_time": "date",
	}
)

// NotionConditionAllowed reports whether a manual filter compares a property
// type by a condition.
func NotionConditionAllowed(kind, condition string) bool {
	for _, allowed := range NotionConditions[kind] {
		if allowed == condition {
			return true
		}
	}
	return false
}

// notionCondition builds one condition of a manual filter.
func notionCondition(row map[string]any, location *time.Location) (map[string]any, error) {
	name, kind := NotionPropertyKey(textValue(row["key"], ""))
	if name == "" || kind == "" {
		return nil, fmt.Errorf("a condition's property must be written as Name|type, got %q", truncateUTF8(textValue(row["key"], ""), 60))
	}
	if NotionConditions[kind] == nil {
		return nil, fmt.Errorf("property %q is a %s, which a manual filter does not compare; write the filter as JSON", name, kind)
	}
	condition := strings.TrimSpace(textValue(row["condition"], "equals"))
	if !NotionConditionAllowed(kind, condition) {
		return nil, fmt.Errorf("property %q is a %s, which is not compared by %q; it takes %s", name, kind, condition, strings.Join(NotionConditions[kind], ", "))
	}
	var value any
	switch {
	case condition == "is_empty" || condition == "is_not_empty":
		value = true
	case strings.HasPrefix(condition, "past_") || strings.HasPrefix(condition, "next_") || condition == "this_week":
		value = map[string]any{}
	default:
		raw := row[notionConditionField[kind]]
		switch kind {
		case "checkbox":
			value = outlookTruthy(raw)
		case "number":
			number, err := strconv.ParseFloat(strings.TrimSpace(textValue(raw, "")), 64)
			if err != nil {
				return nil, fmt.Errorf("property %q: %q is not a number", name, truncateUTF8(textValue(raw, ""), 40))
			}
			value = number
		case "people", "created_by", "last_edited_by", "relation":
			id := strings.TrimSpace(textValue(raw, ""))
			if normal, err := NormaliseNotionID(id, false); err == nil {
				id = normal
			}
			value = id
		case "date", "created_time", "last_edited_time":
			value = notionMoment(raw, location)
		default:
			value = textValue(raw, "")
		}
	}
	switch kind {
	case "created_time", "last_edited_time":
		// The page's own timestamps, which a property of these types shows.
		return map[string]any{"timestamp": kind, kind: map[string]any{condition: value}}, nil
	case "created_by", "last_edited_by":
		return map[string]any{"property": name, "people": map[string]any{condition: value}}, nil
	}
	return map[string]any{"property": name, kind: map[string]any{condition: value}}, nil
}

// notionManualFilter joins the conditions with and or or.
func notionManualFilter(raw any, matchType string, location *time.Location) (map[string]any, error) {
	rows, listed := supabaseCollectionRows(raw, "conditions")
	if !listed {
		return nil, fmt.Errorf("Filters is not a list of conditions")
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if len(rows) > 100 {
		return nil, fmt.Errorf("there are %d conditions; Notion takes at most 100", len(rows))
	}
	conditions := make([]any, 0, len(rows))
	for _, row := range rows {
		condition, err := notionCondition(row, location)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, condition)
	}
	switch matchType {
	case "", "anyFilter":
		return map[string]any{"or": conditions}, nil
	case "allFilters":
		return map[string]any{"and": conditions}, nil
	}
	return nil, fmt.Errorf("must match %q is not anyFilter or allFilters", truncateUTF8(matchType, 40))
}

// NotionFilterJSON reads a filter written as JSON and checks its shape before
// it is sent: an object that is either a compound (and or or, a list of 1 to
// 100 filters, nested at most two deep) or one property or timestamp
// condition. Empty means no filter.
func NotionFilterJSON(raw any) (map[string]any, error) {
	decoded, err := jsonParameter(raw)
	if err != nil {
		return nil, fmt.Errorf("the JSON filter is not valid JSON: %v", err)
	}
	if decoded == nil {
		return nil, nil
	}
	filter, isObject := decoded.(map[string]any)
	if !isObject {
		return nil, fmt.Errorf("the JSON filter must be an object, such as {\"property\": \"Done\", \"checkbox\": {\"equals\": true}}")
	}
	if len(filter) == 0 {
		return nil, nil
	}
	if err := notionCheckFilter(filter, "the filter", 0); err != nil {
		return nil, err
	}
	return filter, nil
}

func notionCheckFilter(filter map[string]any, where string, depth int) error {
	for _, compound := range []string{"and", "or"} {
		raw, present := filter[compound]
		if !present {
			continue
		}
		if len(filter) != 1 {
			return fmt.Errorf("%s has %q beside other keys; a compound filter holds only its list", where, compound)
		}
		if depth >= 2 {
			return fmt.Errorf("%s nests compound filters more than two deep, which Notion refuses", where)
		}
		list, isList := raw.([]any)
		if !isList || len(list) == 0 || len(list) > 100 {
			return fmt.Errorf("%s: %q must be a list of 1 to 100 filters", where, compound)
		}
		for index, entry := range list {
			nested, isObject := entry.(map[string]any)
			if !isObject {
				return fmt.Errorf("%s: %s[%d] is not an object", where, compound, index)
			}
			if err := notionCheckFilter(nested, fmt.Sprintf("%s.%s[%d]", where, compound, index), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	subject := ""
	if property, present := filter["property"]; present {
		name, isText := property.(string)
		if !isText || strings.TrimSpace(name) == "" {
			return fmt.Errorf("%s: \"property\" must name a property", where)
		}
		subject = "property"
	}
	if timestamp, present := filter["timestamp"]; present {
		if subject != "" {
			return fmt.Errorf("%s names both a property and a timestamp", where)
		}
		if timestamp != "created_time" && timestamp != "last_edited_time" {
			return fmt.Errorf("%s: \"timestamp\" must be created_time or last_edited_time", where)
		}
		subject = "timestamp"
	}
	if subject == "" {
		return fmt.Errorf("%s has neither \"and\", \"or\", \"property\" nor \"timestamp\"", where)
	}
	conditions := 0
	for key, value := range filter {
		if key == subject {
			continue
		}
		if _, isObject := value.(map[string]any); !isObject {
			return fmt.Errorf("%s: %q must be an object of one condition, such as {\"equals\": \"Done\"}", where, key)
		}
		conditions++
	}
	if conditions != 1 {
		return fmt.Errorf("%s must hold exactly one type condition beside %q, and holds %d", where, subject, conditions)
	}
	return nil
}

// notionSortRows reads a sort collection, whose one group n8n saves as a
// list, or for Search as one object.
func notionSortRows(options map[string]any) []map[string]any {
	group := mapValue(options["sort"])["sortValue"]
	switch typed := group.(type) {
	case map[string]any:
		return []map[string]any{typed}
	case []any:
		rows := []map[string]any{}
		for _, entry := range typed {
			if row := mapValue(entry); row != nil {
				rows = append(rows, row)
			}
		}
		return rows
	}
	return nil
}

func notionDirection(raw any) (string, error) {
	direction := strings.TrimSpace(textValue(raw, "descending"))
	if direction != "ascending" && direction != "descending" {
		return "", fmt.Errorf("sort direction %q is not ascending or descending", truncateUTF8(direction, 40))
	}
	return direction, nil
}

// notionQuerySorts builds a query's sorts.
func notionQuerySorts(options map[string]any) ([]any, error) {
	sorts := []any{}
	for _, row := range notionSortRows(options) {
		direction, err := notionDirection(row["direction"])
		if err != nil {
			return nil, err
		}
		key := strings.TrimSpace(textValue(row["key"], ""))
		if outlookTruthy(row["timestamp"]) {
			if key != "created_time" && key != "last_edited_time" {
				return nil, fmt.Errorf("a timestamp sort is by created_time or last_edited_time, not %q", truncateUTF8(key, 40))
			}
			sorts = append(sorts, map[string]any{"timestamp": key, "direction": direction})
			continue
		}
		name, _ := NotionPropertyKey(key)
		if name == "" {
			return nil, fmt.Errorf("a sort names no property")
		}
		sorts = append(sorts, map[string]any{"property": name, "direction": direction})
	}
	return sorts, nil
}

// NotionSimplifyBlock is a block as Simplify Output lists it, in the shape
// n8n's Notion node (2.1 and later) gives: root_id is the block whose
// children were asked for, created_time, last_edited_time and created_by go,
// and the block's text becomes content. A child page or database gives its
// title and loses its type object, and so does a block whose text is in the
// type object's text array, as Notion answered before rich_text. A block
// whose text is in rich_text, which is how Notion answers now, keeps its
// type object, so an expression written against n8n's output still reads
// it, and gains content beside it. A block with neither is left as it is.
func NotionSimplifyBlock(block map[string]any, root string) map[string]any {
	simple := make(map[string]any, len(block)+2)
	for key, value := range block {
		switch key {
		case "created_time", "last_edited_time", "created_by":
		default:
			simple[key] = value
		}
	}
	simple["root_id"] = root
	kind, _ := block["type"].(string)
	body, _ := block[kind].(map[string]any)
	if kind == "" || body == nil {
		return simple
	}
	if kind == "child_page" || kind == "child_database" {
		if title, isText := body["title"].(string); isText {
			simple["content"] = title
			delete(simple, kind)
		}
		return simple
	}
	if text, isList := body["text"].([]any); isList {
		simple["content"] = notionPlainText(text)
		delete(simple, kind)
		return simple
	}
	if text, isList := body["rich_text"].([]any); isList {
		simple["content"] = notionPlainText(text)
	}
	return simple
}
