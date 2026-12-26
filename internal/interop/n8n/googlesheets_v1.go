package n8n

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/sheetsa1"
)

// Versions 1 and 2 of n8n's Google Sheets node name the spreadsheet by its ID
// and the tab and cells with one A1 range, find the column names on a row
// counted from 0 inside that range, and match a column for lookups and
// updates. The native node reads the version 4 shape: a locator for the
// spreadsheet and one for the tab, a data location, filters and a column
// mapper. googleSheetsV1ToKilas rewrites one shape into the other, and names
// what a version 1 step did that the native node does another way.
//
// Version 2 differs from version 1 only in its default sign-in: OAuth2 where
// version 1 used a service account.

// sheetsV1Keys are the parameters of versions 1 and 2. Anything else on such a
// node is reported, so nothing it set is lost without a word.
var sheetsV1Keys = map[string]bool{
	"authentication": true, "resource": true, "operation": true, "sheetId": true, "range": true,
	"rawData": true, "dataProperty": true, "dataStartRow": true, "keyRow": true,
	"lookupColumn": true, "lookupValue": true, "key": true, "options": true,
	// Delete's rows and columns, and Create's title and properties: those
	// operations are refused below, and the step is rebuilt by hand.
	"toDelete": true, "title": true,
}

// sheetsV1Options are the options this translation carries; others are named.
var sheetsV1Options = map[string]bool{
	"continue": true, "returnAllMatches": true, "usePathForKeyRow": true,
	"valueInputMode": true, "valueRenderMode": true,
}

// sheetsA1Region reads the cell part of an A1 range: a start and an end, each
// a column of up to three letters and a row, either of which may be missing.
var sheetsA1Region = regexp.MustCompile(`^\$?([A-Za-z]{0,3})\$?([0-9]*)(?::\$?([A-Za-z]{0,3})\$?([0-9]*))?$`)

// sheetsV1Range is version 1's range, taken apart.
type sheetsV1Range struct {
	tab      string // the tab's title; empty when the range names none
	region   string // the cells; empty for the whole tab
	startCol string
	startRow int // 1 when the range starts on no row
	endCol   string
	endRow   string
	bare     bool // the whole range was one word, a tab's title or a named range
}

// columnsLimited reports a range that names columns, so that a step reading
// the whole header row would see columns version 1 did not.
func (r sheetsV1Range) columnsLimited() bool { return r.startCol != "" || r.endCol != "" }

// columns names the columns a range covers, for the reasons below.
func (r sheetsV1Range) columns() string {
	first, last := strings.ToUpper(r.startCol), strings.ToUpper(r.endCol)
	switch {
	case first == "" || last == "" || first == last:
		return "column " + first + last
	default:
		return "columns " + first + " to " + last
	}
}

// limits names what a range cuts the tab down to beyond its first row: its
// columns and its last row. Empty when it cuts neither.
func (r sheetsV1Range) limits() string {
	var parts []string
	if r.columnsLimited() {
		parts = append(parts, r.columns())
	}
	if r.endRow != "" {
		parts = append(parts, "the rows up to row "+r.endRow)
	}
	return strings.Join(parts, " and ")
}

// atoiOr reads a whole number, or gives the fallback.
func atoiOr(text string, fallback int) int {
	number, err := strconv.Atoi(text)
	if err != nil {
		return fallback
	}
	return number
}

// shifted is the region with its first row moved down by rows, which puts a
// header that version 1 found below the range's top on the region's first row.
func (r sheetsV1Range) shifted(rows int) string {
	region := r.startCol + strconv.Itoa(r.startRow+rows)
	if r.endCol != "" || r.endRow != "" {
		region += ":" + r.endCol + r.endRow
	}
	return region
}

// parseSheetsV1Range splits a range such as 'Sales 2024'!A2:F into its tab and
// its cells. A text with no "!" that is not cell notation is read as a tab's
// title, which Google reads as the whole tab (it may also be a named range,
// which the caller says). ok is false when cells follow a tab but are not A1
// notation.
func parseSheetsV1Range(text string) (sheetsV1Range, bool) {
	text = strings.TrimSpace(text)
	region := sheetsa1.Region(text)
	parsed := sheetsV1Range{startRow: 1}
	if len(region) < len(text) {
		parsed.tab = unquoteSheetsTab(text[:len(text)-len(region)-1])
	}
	region = strings.TrimSpace(region)
	if region == "" {
		return parsed, parsed.tab != ""
	}
	match := sheetsA1Region.FindStringSubmatch(region)
	// One cell needs both its column and its row: "Log" alone is a tab, not
	// column LOG, which only a range such as LOG:LOG names.
	single := !strings.Contains(region, ":")
	if match == nil || match[0] == ":" || (single && (match[1] == "" || match[2] == "")) ||
		(match[1] == "" && match[2] == "" && match[3] == "" && match[4] == "") {
		if parsed.tab == "" {
			// No "!" and no cells: Google reads the text as a tab's title, or
			// as a named range when no tab has that title.
			parsed.tab = unquoteSheetsTab(region)
			parsed.bare = true
			return parsed, true
		}
		return parsed, false
	}
	parsed.region = region
	parsed.startCol, parsed.endCol, parsed.endRow = match[1], match[3], match[4]
	if match[2] != "" {
		parsed.startRow, _ = strconv.Atoi(match[2])
		parsed.startRow = max(parsed.startRow, 1)
	}
	return parsed, true
}

// unquoteSheetsTab is a tab's title as A1 notation writes it, with the single
// quotes around it taken off and a doubled quote inside turned back into one.
func unquoteSheetsTab(text string) string {
	text = strings.TrimSpace(text)
	if len(text) >= 2 && strings.HasPrefix(text, "'") && strings.HasSuffix(text, "'") {
		return strings.ReplaceAll(text[1:len(text)-1], "''", "'")
	}
	return text
}

// sheetsV1Index reads keyRow or dataStartRow, a row counted from 0 within the
// range. ok is false for a value that is not a whole number, such as an
// expression.
func sheetsV1Index(parameters map[string]any, key string, fallback int) (int, bool) {
	raw, present := parameters[key]
	if !present || raw == nil {
		return fallback, true
	}
	switch typed := raw.(type) {
	case float64:
		if typed != float64(int(typed)) || typed < 0 {
			return 0, false
		}
		return int(typed), true
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil || number < 0 {
			return 0, false
		}
		return number, true
	}
	return 0, false
}

func sheetsV1Blocking(field, reason string) Unsupported {
	return googleSheetsIssue(field, reason+" It was imported with what it carried: set the step up again before activating.", SeverityBlocking)
}

func sheetsV1Lossy(field, reason string) Unsupported {
	return googleSheetsIssue(field, reason, SeverityLossy)
}

// googleSheetsV1ToKilas maps a version 1 or 2 Google Sheets step onto the
// native node. The credential checks are the caller's, on the sign-in this
// returns in parameters["authentication"].
func googleSheetsV1ToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	source := node.Parameters
	version := node.TypeVersion
	parameters := map[string]any{}

	authentication := stringParameter(source, "authentication")
	if _, present := source["authentication"]; !present || authentication == "" {
		// Each version left its own default out of the file.
		authentication = "oAuth2"
		if version < 2 {
			authentication = "serviceAccount"
		}
	}
	parameters["authentication"] = authentication

	unknown := make([]string, 0)
	for key := range source {
		if !sheetsV1Keys[key] {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		issues = append(issues, googleSheetsIssue(key, fmt.Sprintf(
			"this node set %s, which Google Sheets version %s does not have; it was left out", key, formatN8NVersion(version)), SeverityDropped))
	}

	if resource := stringParameter(source, "resource"); resource != "" && resource != "sheet" {
		parameters["resource"] = resource
		issues = append(issues, sheetsV1Blocking("resource", fmt.Sprintf(
			"this node worked on the %q resource the version %s way, which this importer does not translate: the native "+
				"node creates and deletes spreadsheets with version 4's parameters, so choose the operation and set it up "+
				"there.", resource, formatN8NVersion(version))))
		return parameters, issues
	}

	operation := stringParameter(source, "operation")
	if _, present := source["operation"]; !present || operation == "" {
		operation = "read"
	}
	if raw, present := source["operation"]; present && raw != nil {
		if _, isText := raw.(string); !isText {
			operation = fmt.Sprint(raw)
		}
	}
	switch operation {
	case "read", "lookup", "append", "update", "upsert", "clear":
	case "delete":
		parameters["operation"] = "delete"
		issues = append(issues, sheetsV1Blocking("operation", "this node deleted rows or columns the version 1 way, "+
			"by the tab's id and a start index for each span, which this server reads differently: the native Delete "+
			"takes the tab, the first row or column and how many."))
		return parameters, issues
	case "create", "remove":
		parameters["operation"] = operation
		issues = append(issues, sheetsV1Blocking("operation", fmt.Sprintf(
			"this node ran the operation %q, which adds or deletes a whole tab the version %s way, and this importer does "+
				"not translate it: the native node's create and remove take version 4's parameters, so set the step up there.",
			operation, formatN8NVersion(version))))
		return parameters, issues
	default:
		parameters["operation"] = fromN8NValue(source["operation"])
		issues = append(issues, sheetsV1Blocking("operation", fmt.Sprintf(
			"this node ran the operation %q, which this server does not implement for a version %s step.", operation, formatN8NVersion(version))))
		return parameters, issues
	}

	if raw, present := source["sheetId"]; present && raw != nil && raw != "" {
		parameters["documentId"] = map[string]any{"__rl": true, "mode": "id", "value": fromN8NValue(raw)}
	} else {
		issues = append(issues, sheetsV1Blocking("sheetId", "this node names no spreadsheet, so there is nothing to read or write."))
	}

	options, _ := source["options"].(map[string]any)
	leftOver := map[string]bool{}
	for key := range options {
		if !sheetsV1Options[key] {
			leftOver[key] = true
		}
	}
	issues = append(issues, droppedOptions(leftOver, "Google Sheets")...)

	rangeText := "A:F"
	if raw, present := source["range"]; present && raw != nil {
		text, isText := raw.(string)
		if !isText {
			issues = append(issues, sheetsV1Blocking("range", "this node's range is not text, so the tab and cells it names cannot be read."))
			return parameters, issues
		}
		if after, isExpression := strings.CutPrefix(text, "="); isExpression {
			if strings.Contains(after, "{{") {
				parameters["range"] = fromN8NValue(raw)
				issues = append(issues, sheetsV1Blocking("range", "this node computed its range with an expression, "+
					"and the native node names the tab and the cells apart, so the one expression cannot be split between them."))
				return parameters, issues
			}
			text = after
		}
		if strings.TrimSpace(text) != "" {
			rangeText = text
		}
	}
	where, ok := parseSheetsV1Range(rangeText)
	if !ok {
		issues = append(issues, sheetsV1Blocking("range", fmt.Sprintf(
			"this node's range %q does not name its cells in A1 notation (such as A1:F or B:D), "+
				"so where it reads or writes cannot be carried over.", rangeText)))
		return parameters, issues
	}
	if where.tab != "" {
		parameters["sheetName"] = map[string]any{"__rl": true, "mode": "name", "value": where.tab}
		if where.bare {
			issues = append(issues, sheetsV1Lossy("sheetName", fmt.Sprintf(
				"this node's range %q is one name with no cells, which Google reads as a tab's title, or as a named range "+
					"when no tab has that title. It was read as the tab %q: if it is a named range, choose its tab and "+
					"cells before activating.", rangeText, where.tab)))
		}
	} else {
		// Google reads a range with no tab on the spreadsheet's first tab. The
		// native node names a tab, and gid 0 is the one a spreadsheet starts with.
		parameters["sheetName"] = map[string]any{"__rl": true, "mode": "id", "value": "0"}
		issues = append(issues, sheetsV1Lossy("sheetName", fmt.Sprintf(
			"this node's range %q names no tab, so n8n used the spreadsheet's first tab. Here it uses the tab whose id is 0, "+
				"which is the first tab a spreadsheet starts with: choose the tab if the first one was since deleted or moved.", rangeText)))
	}

	keyRow, keyOK := sheetsV1Index(source, "keyRow", 0)
	dataStart, dataOK := sheetsV1Index(source, "dataStartRow", 1)
	if !keyOK || !dataOK {
		issues = append(issues, sheetsV1Blocking("keyRow", "this node set the row of column names or the first data row "+
			"to something other than a whole number, so where its table starts cannot be carried over."))
		return parameters, issues
	}

	newOptions := map[string]any{}
	switch operation {
	case "read", "lookup":
		parameters["operation"] = "read"
		parameters["combineFilters"] = "AND"
		if raw, _ := source["rawData"].(bool); raw {
			issues = append(issues, sheetsV1Blocking("rawData", "this node returned the cells as raw lists of rows, "+
				"which the native node does not do: it returns one item for each row, keyed by the column names."))
			return parameters, issues
		}
		location := map[string]any{}
		switch {
		case dataStart <= keyRow:
			issues = append(issues, sheetsV1Blocking("dataStartRow", fmt.Sprintf(
				"this node read its data from row %d of the range and its column names from row %d (counting from 0), "+
					"and the native node reads data only below the column names.", dataStart, keyRow)))
			return parameters, issues
		case where.endRow != "" && where.startRow+dataStart > atoiOr(where.endRow, 0):
			issues = append(issues, sheetsV1Blocking("keyRow", fmt.Sprintf(
				"this node's range %q ends before the row its data starts on (row %d of the range, counting from 0), "+
					"so version 1 read nothing there.", rangeText, dataStart)))
			return parameters, issues
		case dataStart == keyRow+1 && (where.region != "" || keyRow == 0):
			location["rangeDefinition"] = "specifyRangeA1"
			location["range"] = where.region
			if keyRow > 0 {
				location["range"] = where.shifted(keyRow)
			}
		default:
			location["rangeDefinition"] = "specifyRange"
			location["headerRow"] = float64(where.startRow + keyRow)
			location["firstDataRow"] = float64(where.startRow + dataStart)
			if limits := where.limits(); limits != "" {
				issues = append(issues, sheetsV1Lossy("range", fmt.Sprintf(
					"this node read only %s, with rows between its column names and its data; the native node reads the "+
						"whole tab for that layout, so the rows here may carry more fields or more rows.", limits)))
			}
		}
		newOptions["dataLocationOnSheet"] = map[string]any{"values": location}
		render := any("UNFORMATTED_VALUE")
		if raw, present := options["valueRenderMode"]; present && raw != nil && raw != "" {
			render = fromN8NValue(raw)
		}
		// Version 1 asked only how to render values, so Google gave dates as
		// serial numbers, its own default.
		newOptions["outputFormatting"] = map[string]any{"values": map[string]any{"general": render, "date": "SERIAL_NUMBER"}}
		issues = append(issues, sheetsV1Lossy("operation", "n8n's version 1 left out the fields of empty cells and skipped "+
			"empty rows; the native node returns every row of the range, with an empty value for an empty cell and the "+
			"row's number as row_number."))
		if continueOnEmpty, _ := options["continue"].(bool); continueOnEmpty && !node.AlwaysOutputData {
			issues = append(issues, sheetsV1Lossy("options.continue", "this node passed on one empty item when it found "+
				"no rows; turn on Always output data in the step's settings for the same."))
		}
		if operation == "lookup" {
			column := stringParameter(source, "lookupColumn")
			if column == "" || strings.HasPrefix(column, "=") {
				issues = append(issues, sheetsV1Blocking("lookupColumn", "this lookup names no fixed column to look in, "+
					"and the native node's filter needs the column's name."))
				return parameters, issues
			}
			parameters["filtersUI"] = map[string]any{"values": []any{
				map[string]any{"lookupColumn": column, "lookupValue": fromN8NValue(source["lookupValue"])},
			}}
			all, _ := options["returnAllMatches"].(bool)
			newOptions["returnFirstMatch"] = !all
			if !all {
				issues = append(issues, sheetsV1Lossy("options.returnAllMatches", "when several items came in, n8n's "+
					"version 1 passed on an empty item for each one whose value matched no row; the native node passes "+
					"on nothing for it."))
			}
		} else if !node.ExecuteOnce {
			issues = append(issues, sheetsV1Lossy("operation", "n8n's version 1 read the range once whatever number of "+
				"items came in; the native node reads it for each item, so turn on Execute once in the step's settings "+
				"if more than one item reaches it."))
		}
	case "append", "update", "upsert":
		switch operation {
		case "append":
			parameters["operation"] = "append"
		case "update":
			parameters["operation"] = "update"
		default:
			parameters["operation"] = "appendOrUpdate"
		}
		// Version 1 offers raw data on Update and Upsert only; an append never
		// read it, whatever the file holds.
		if raw, _ := source["rawData"].(bool); raw && operation != "append" {
			issues = append(issues, sheetsV1Blocking("rawData", "this node wrote raw lists of cells taken from one field, "+
				"which the native node does not do: it writes each item's fields under the columns of the same name."))
			return parameters, issues
		}
		if byPath, _ := options["usePathForKeyRow"].(bool); byPath {
			issues = append(issues, sheetsV1Blocking("options.usePathForKeyRow", "this node read nested fields by the dotted "+
				"paths in its column names, and the native node matches columns to top-level field names only."))
			return parameters, issues
		}
		if operation != "append" && dataStart <= keyRow {
			issues = append(issues, sheetsV1Blocking("dataStartRow", fmt.Sprintf(
				"this node took its data from row %d of the range and its column names from row %d (counting from 0), "+
					"and the native node finds rows only below the column names.", dataStart, keyRow)))
			return parameters, issues
		}
		matching := []any{}
		if operation != "append" {
			key := "id"
			if raw, present := source["key"]; present && raw != nil && raw != "" {
				text, isText := raw.(string)
				if !isText || strings.HasPrefix(text, "=") {
					issues = append(issues, sheetsV1Blocking("key", "this node computed the column it matched rows on, "+
						"and the native node needs that column's name."))
					return parameters, issues
				}
				key = text
			}
			matching = append(matching, key)
		}
		parameters["columns"] = map[string]any{
			"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": matching, "schema": []any{},
		}
		cellFormat := any("RAW")
		if raw, present := options["valueInputMode"]; present && raw != nil && raw != "" {
			cellFormat = fromN8NValue(raw)
		}
		newOptions["cellFormat"] = cellFormat
		// Version 1 wrote only the fields that had a column.
		newOptions["handlingExtraData"] = "ignoreIt"
		if operation != "update" && (where.startCol == "" || strings.EqualFold(where.startCol, "A")) {
			// Version 1 added rows with Google's own append call. The native
			// node lays a row out from column A, so for a table that starts
			// further right it writes each row at its place instead, where
			// Google's call would put the cells one column off.
			newOptions["useAppend"] = true
		}
		header := where.startRow + keyRow
		firstData := header + 1
		if operation != "append" {
			firstData = where.startRow + dataStart
		}
		if header != 1 || firstData != 2 {
			newOptions["locationDefine"] = map[string]any{"values": map[string]any{
				"headerRow": float64(header), "firstDataRow": float64(firstData),
			}}
		}
		if where.columnsLimited() {
			issues = append(issues, sheetsV1Lossy("range", fmt.Sprintf(
				"this node matched the item's fields to the column names in %s only; the native node uses the whole "+
					"header row of the tab, so a field named like a column outside that range is written too.", where.columns())))
		}
		if operation != "append" {
			render := "UNFORMATTED_VALUE"
			if raw, present := options["valueRenderMode"]; present && raw != nil && raw != "" {
				render = textOf(raw)
			}
			if render != "FORMATTED_VALUE" {
				issues = append(issues, sheetsV1Lossy("options.valueRenderMode", fmt.Sprintf(
					"this node compared the key column's cells as %s; the native node compares them as the sheet shows "+
						"them, so a key with a number format (such as 1,000, a price or a date) may no longer match "+
						"the item's value.", render)))
			}
		}
	case "clear":
		parameters["operation"] = "clear"
		if where.region == "" {
			parameters["clear"] = "wholeSheet"
		} else {
			parameters["clear"] = "specificRange"
			parameters["range"] = where.region
		}
	}
	if len(newOptions) > 0 {
		parameters["options"] = newOptions
	}
	return parameters, issues
}
