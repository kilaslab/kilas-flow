package nodes

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sheetsa1"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// writeContext is what append, update and appendOrUpdate need to know about the
// tab before they touch it: the options of the first item, and the sheet as it
// stands, read once.
type writeContext struct {
	tab          sheetsTab
	valueInput   string
	headerRow    int // 1-based
	firstDataRow int // 1-based
	extraData    string
	useAppend    bool
	existing     [][]any
	header       []string
}

func (run *sheetsRun) writeContext(parameters map[string]any, tab sheetsTab) (*writeContext, error) {
	options := sheetsMap(parameters["options"])
	location := sheetsMap(sheetsMap(options["locationDefine"])["values"])
	context := &writeContext{
		tab:          tab,
		valueInput:   textValue(options["cellFormat"], "USER_ENTERED"),
		headerRow:    max(intOr(location["headerRow"], 1), 1),
		firstDataRow: max(intOr(location["firstDataRow"], 2), 1),
		extraData:    textValue(options["handlingExtraData"], "insertInNewColumn"),
		useAppend:    boolValue(options["useAppend"]),
	}
	switch context.valueInput {
	case "USER_ENTERED", "RAW":
	default:
		return nil, run.errorf("cell format %q is not supported: use USER_ENTERED or RAW", context.valueInput)
	}
	switch context.extraData {
	case "insertInNewColumn", "ignoreIt", "error":
	default:
		return nil, run.errorf("handling extra fields %q is not supported: use insertInNewColumn, ignoreIt or error", context.extraData)
	}
	if run.isToolCall() {
		// A model's value that starts with "=" would be a formula under
		// USER_ENTERED (IMPORTRANGE, IMAGE with a URL carrying other cells).
		// Whatever cell format the author chose, a tool writes text.
		context.valueInput = "RAW"
	}
	existing, err := run.values(sheetsa1.Quote(tab.title), "FORMATTED_VALUE", "")
	if err != nil {
		return nil, err
	}
	context.existing = existing
	context.readHeader()
	return context, nil
}

// readHeader reads the column names out of the header row.
func (context *writeContext) readHeader() {
	context.header = nil
	if context.headerRow-1 >= len(context.existing) {
		return
	}
	for _, cell := range context.existing[context.headerRow-1] {
		context.header = append(context.header, sheetsCellText(cell))
	}
}

// itemData is one input item's contribution to a write: the values by column,
// and whether they came from automatic mapping.
type itemData struct {
	values map[string]any
	auto   bool
}

// mappingOf decodes the columns parameter. A node that never stored one is the
// editor's default, mapping each column by hand with nothing set.
func mappingOf(parameters map[string]any) property.Mapping {
	mapping, ok := property.ReadMapping(parameters["columns"])
	if !ok {
		return property.Mapping{Mode: property.MappingManual, Values: map[string]any{}}
	}
	return mapping
}

// itemValues reads what one item writes. Mapped values with no value are
// written as empty text, so a cleared field clears the cell instead of being
// skipped.
func (run *sheetsRun) itemValues(index int, item workflow.Item, mapping property.Mapping, forceAuto bool) (itemData, error) {
	if forceAuto || mapping.Mode == property.MappingAuto {
		values := make(map[string]any, len(item.JSON))
		for key, value := range item.JSON {
			values[key] = value
		}
		return itemData{values: values, auto: true}, nil
	}
	if len(mapping.Values) == 0 {
		return itemData{}, run.errorf("item %d maps no columns, so it has nothing to write: map at least one", run.itemNumber(index))
	}
	values := make(map[string]any, len(mapping.Values))
	for column, value := range mapping.Values {
		if value == nil {
			value = ""
		}
		values[column] = value
	}
	return itemData{values: values}, nil
}

// cellOf is a value as a cell: structured data is written as its JSON text, and
// a date as the text it has in an item, to the millisecond.
func cellOf(value any) any {
	switch typed := value.(type) {
	case map[string]any, []any:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return sheetsCellText(typed)
		}
		return string(encoded)
	default:
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at)
		}
		return value
	}
}

// rowFor lays one item's values out in header order. A column the item does
// not carry is empty text, or null when the append call is used so the cell is
// left alone.
func rowFor(header []string, values map[string]any, missing any) []any {
	cells := make([]any, len(header))
	for position, name := range header {
		value, present := values[name]
		if !present || value == nil || name == "row_number" {
			cells[position] = missing
			continue
		}
		cells[position] = cellOf(value)
	}
	return cells
}

// extraColumns lists the keys items carry that the header does not, in a fixed
// order. Items are unordered maps here, so the new columns come out sorted.
func extraColumns(header []string, data []itemData) []string {
	known := map[string]bool{"row_number": true}
	for _, name := range header {
		known[name] = true
	}
	extra := map[string]bool{}
	for _, entry := range data {
		if !entry.auto {
			continue
		}
		for key := range entry.values {
			if !known[key] {
				extra[key] = true
			}
		}
	}
	names := make([]string, 0, len(extra))
	for name := range extra {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// prepareColumns settles the header before rows are laid out: automatic
// mapping either grows it, ignores the extra fields, or refuses them, and a
// hand-mapped column the sheet does not have is refused.
func (run *sheetsRun) prepareColumns(context *writeContext, data []itemData) error {
	extra := extraColumns(context.header, data)
	anyAuto := false
	for _, entry := range data {
		anyAuto = anyAuto || entry.auto
	}
	if anyAuto {
		switch context.extraData {
		case "error":
			if len(extra) > 0 {
				return run.errorf("the input has fields that match no column of the sheet (%s). "+
					"Change Handling extra fields in input to ignore them or to add them as new columns", strings.Join(extra, ", "))
			}
		case "insertInNewColumn":
			if len(extra) > 0 || len(context.header) == 0 {
				if err := run.growHeader(context, extra); err != nil {
					return err
				}
			}
		}
	}
	if len(context.header) == 0 {
		return run.errorf("row %d of %q holds no column names, so there is nothing to map the values by", context.headerRow, context.tab.title)
	}
	for _, entry := range data {
		if entry.auto {
			continue
		}
		for column := range entry.values {
			if column != "row_number" && !slices.Contains(context.header, column) {
				return run.errorf("column %q is mapped but the sheet no longer has it: it was renamed or removed after this node was configured", column)
			}
		}
	}
	return nil
}

// growHeader writes the header row with the new columns added, making room in
// the grid first when it is too narrow.
func (run *sheetsRun) growHeader(context *writeContext, extra []string) error {
	names := append(slices.Clone(context.header), extra...)
	if len(names) == 0 {
		return run.errorf("there are no column names to write: the sheet has no header row and the input has no fields")
	}
	if err := run.ensureGrid(&context.tab, context.headerRow, len(names)); err != nil {
		return err
	}
	cells := make([]any, len(names))
	for index, name := range names {
		cells[index] = name
	}
	rangeA1 := sheetsa1.Quote(context.tab.title) + "!" + strconv.Itoa(context.headerRow) + ":" + strconv.Itoa(context.headerRow)
	if err := run.putValues(rangeA1, [][]any{cells}, "RAW"); err != nil {
		return err
	}
	for len(context.existing) < context.headerRow {
		context.existing = append(context.existing, nil)
	}
	context.existing[context.headerRow-1] = cells
	context.header = names
	return nil
}

// ensureGrid adds the rows and columns a write needs and the tab does not have.
func (run *sheetsRun) ensureGrid(tab *sheetsTab, rows, columns int) error {
	requests := make([]any, 0, 2)
	if rows > tab.rowCount {
		requests = append(requests, map[string]any{"appendDimension": map[string]any{
			"sheetId": tab.gid, "dimension": "ROWS", "length": rows - tab.rowCount,
		}})
	}
	if columns > tab.colCount {
		requests = append(requests, map[string]any{"appendDimension": map[string]any{
			"sheetId": tab.gid, "dimension": "COLUMNS", "length": columns - tab.colCount,
		}})
	}
	if len(requests) == 0 {
		return nil
	}
	if err := run.call(http.MethodPost, run.documentURL()+":batchUpdate", nil, map[string]any{"requests": requests}, nil); err != nil {
		return err
	}
	tab.rowCount = max(tab.rowCount, rows)
	tab.colCount = max(tab.colCount, columns)
	for index := range run.tabs {
		if run.tabs[index].gid == tab.gid {
			run.tabs[index] = *tab
		}
	}
	run.wrote()
	return nil
}

func (run *sheetsRun) putValues(rangeA1 string, values [][]any, valueInput string) error {
	body := map[string]any{"range": rangeA1, "majorDimension": "ROWS", "values": values}
	err := run.call(http.MethodPut, run.valuesURL(rangeA1), url.Values{"valueInputOption": []string{valueInput}}, body, nil)
	run.wrote()
	return err
}

// appendValues writes rows after the last used row of the tab. By default that
// row is counted here and the rows are written at exactly that place, because
// Google's own append call finds "the table" and puts rows after the first gap
// it meets; useAppend opts into that call for fewer requests.
func (run *sheetsRun) appendValues(context *writeContext, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	if context.useAppend {
		query := url.Values{"valueInputOption": []string{context.valueInput}, "insertDataOption": []string{"INSERT_ROWS"}}
		err := run.call(http.MethodPost, run.valuesURL(sheetsa1.Quote(context.tab.title))+":append", query, map[string]any{"values": rows}, nil)
		run.wrote()
		return err
	}
	last := len(context.existing)
	if last < context.headerRow && len(context.header) > 0 {
		last = context.headerRow
	}
	first := last + 1
	width := 0
	for _, cells := range rows {
		width = max(width, len(cells))
	}
	if err := run.ensureGrid(&context.tab, first+len(rows)-1, width); err != nil {
		return err
	}
	rangeA1 := sheetsa1.Quote(context.tab.title) + "!" + strconv.Itoa(first) + ":" + strconv.Itoa(first+len(rows)-1)
	err := run.putValues(rangeA1, rows, context.valueInput)
	context.existing = append(context.existing, rows...)
	return err
}

// passThrough returns the input items as the operation's output, which is what
// automatic mapping and clear emit.
func passThrough(items []workflow.Item) []workflow.Item {
	out := make([]workflow.Item, len(items))
	for index, item := range items {
		out[index] = workflow.Item{JSON: item.JSON, Binary: item.Binary, Paired: clonePaired(item.Paired)}
	}
	return out
}

// mappedOutput returns what hand-mapped columns emit: the values each item
// sent, which is also what the next node can use to see what was written.
func mappedOutput(items []workflow.Item, data []itemData) []workflow.Item {
	out := make([]workflow.Item, len(items))
	for index, item := range items {
		out[index] = workflow.Item{JSON: data[index].values, Paired: clonePaired(item.Paired)}
	}
	return out
}

// isToolCall reports a run made by an agent's tool form, whose item is the
// agent's input and whose model-supplied values arrive through $fromAI.
func (run *sheetsRun) isToolCall() bool { return run.request.FromAIArguments != nil }

// --- Append --------------------------------------------------------------------

func (run *sheetsRun) appendRows(items []workflow.Item, resolved []workflow.IRNode, tab sheetsTab) ([]workflow.Item, error) {
	context, err := run.writeContext(resolved[0].Parameters, tab)
	if err != nil {
		return nil, err
	}
	// An empty sheet has no columns to map by hand, so its first rows define them.
	// A tool's item is the agent's input, which defines nothing.
	forceAuto := len(context.existing) == 0 && !run.isToolCall()
	data := make([]itemData, len(items))
	for index, item := range items {
		data[index], err = run.itemValues(index, item, mappingOf(resolved[index].Parameters), forceAuto)
		if err != nil {
			return nil, err
		}
	}
	if err := run.prepareColumns(context, data); err != nil {
		return nil, err
	}
	missing := any("")
	if context.useAppend {
		missing = nil
	}
	rows := make([][]any, len(data))
	for index, entry := range data {
		rows[index] = rowFor(context.header, entry.values, missing)
	}
	if err := run.appendValues(context, rows); err != nil {
		return nil, err
	}
	if data[0].auto {
		return passThrough(items), nil
	}
	return mappedOutput(items, data), nil
}

// --- Update and appendOrUpdate -------------------------------------------------

func (run *sheetsRun) updateRows(items []workflow.Item, resolved []workflow.IRNode, tab sheetsTab, upsert bool) ([]workflow.Item, error) {
	parameters := resolved[0].Parameters
	context, err := run.writeContext(parameters, tab)
	if err != nil {
		return nil, err
	}
	mapping := mappingOf(parameters)
	if len(mapping.MatchingColumns) == 0 {
		return nil, run.errorf("a matching column is required to find the row: set one in Columns")
	}
	match := mapping.MatchingColumns[0]
	forceAuto := upsert && len(context.existing) == 0 && !run.isToolCall()
	if !forceAuto && len(context.header) == 0 {
		return nil, run.errorf("row %d of %q holds no column names, so there is nothing to map the values by", context.headerRow, tab.title)
	}
	data := make([]itemData, len(items))
	for index, item := range items {
		data[index], err = run.itemValues(index, item, mappingOf(resolved[index].Parameters), forceAuto)
		if err != nil {
			return nil, err
		}
	}
	if err := run.prepareColumns(context, data); err != nil {
		return nil, err
	}

	// The values of the matching column, as the sheet had them when the batch
	// began: every item is matched against this snapshot, and then against the
	// rows that the items before it add.
	var keyValues []string
	var rowOfNumber func(value any) (int, error)
	byRowNumber := match == "row_number"
	if !byRowNumber {
		keyIndex := slices.Index(context.header, match)
		if keyIndex < 0 {
			return nil, run.errorf("the sheet has no column %q, so rows cannot be matched on it", match)
		}
		for rowIndex := context.firstDataRow - 1; rowIndex < len(context.existing); rowIndex++ {
			var cell any
			if keyIndex < len(context.existing[rowIndex]) {
				cell = context.existing[rowIndex][keyIndex]
			}
			keyValues = append(keyValues, sheetsCellText(cell))
		}
		rowOfNumber = run.rowsByNumber(context, colLetters(keyIndex), keyValues)
	}

	type cellWrite struct {
		rangeA1 string
		value   any
	}
	var writes []cellWrite
	// The rows to append, and for each the value it was not found by: a later item with the
	// same one goes into that row instead of adding a second.
	var added []map[string]any
	var addedFor []any
	var unfound, unkeyed []string
	updated := false
	for index, entry := range data {
		matchValue, hasMatch := entry.values[match]
		if hasMatch && matchValue == nil {
			hasMatch = false
		}
		// An item whose match value is empty text found nothing to match: it
		// must not land on the first row whose match cell is empty too.
		if entry.auto && hasMatch && sheetsCellText(matchValue) == "" {
			hasMatch = false
		}
		if !entry.auto && (!hasMatch || sheetsCellText(matchValue) == "") {
			return nil, run.errorf("item %d: the value of the matching column %q is empty, so no row can be found", run.itemNumber(index), match)
		}
		rowNumber := 0
		switch {
		case !hasMatch:
		case byRowNumber:
			number, ok := wholeNumber(matchValue)
			if !ok || number < 1 {
				return nil, run.errorf("item %d: row_number %v is not a row of the sheet", run.itemNumber(index), matchValue)
			}
			if run.isToolCall() && number < context.firstDataRow {
				return nil, run.errorf("item %d: row %d is not a data row. The rows before row %d hold the sheet's column names, "+
					"and a tool call does not rewrite them", run.itemNumber(index), number, context.firstDataRow)
			}
			rowNumber = number
		default:
			if position := slices.Index(keyValues, sheetsCellText(matchValue)); position >= 0 {
				rowNumber = context.firstDataRow + position
			} else if rowNumber, err = rowOfNumber(matchValue); err != nil {
				return nil, err
			}
		}
		if rowNumber == 0 {
			number := strconv.Itoa(run.itemNumber(index))
			switch {
			case !upsert:
				unfound = append(unfound, number)
			case !hasMatch:
				unkeyed = append(unkeyed, number)
				added, addedFor = append(added, entry.values), append(addedFor, nil)
			default:
				if position := slices.IndexFunc(addedFor, func(value any) bool { return sheetsSameKey(value, matchValue, context.valueInput == "USER_ENTERED") }); position >= 0 {
					added[position] = filledOver(added[position], entry.values)
				} else {
					added, addedFor = append(added, entry.values), append(addedFor, matchValue)
				}
			}
			continue
		}
		for column, name := range context.header {
			if name == match || name == "row_number" {
				continue
			}
			value, present := entry.values[name]
			if !present || value == nil {
				continue
			}
			writes = append(writes, cellWrite{
				rangeA1: sheetsa1.Quote(tab.title) + "!" + colLetters(column) + strconv.Itoa(rowNumber),
				value:   cellOf(value),
			})
			updated = true
		}
	}

	if len(writes) > 0 {
		cells := make([]any, 0, len(writes))
		for _, write := range writes {
			cells = append(cells, map[string]any{"range": write.rangeA1, "values": [][]any{{write.value}}})
		}
		body := map[string]any{"valueInputOption": context.valueInput, "data": cells}
		err := run.call(http.MethodPost, run.documentURL()+"/values:batchUpdate", nil, body, nil)
		run.wrote()
		if err != nil {
			return nil, err
		}
	}
	appended := make([][]any, len(added))
	for index, values := range added {
		appended[index] = rowFor(context.header, values, "")
	}
	if err := run.appendValues(context, appended); err != nil {
		return nil, err
	}
	if len(unfound) > 0 {
		warnOnRun(run.ir, run.request, fmt.Sprintf("No row has the value of %q, so nothing was changed for these items: %s", match, fieldList(unfound)))
	}
	if len(unkeyed) > 0 {
		warnOnRun(run.ir, run.request, fmt.Sprintf("Added as new rows, because they have no value for the matching column %q. Items: %s", match, fieldList(unkeyed)))
	}

	if data[0].auto {
		return passThrough(items), nil
	}
	if !upsert && !updated {
		return nil, nil
	}
	return mappedOutput(items, data), nil
}

// sheetsSameKey reports whether two values are found by the same cell.
func sheetsSameKey(one, other any, asTyped bool) bool {
	if one == nil || other == nil {
		return false
	}
	if sheetsCellText(one) == sheetsCellText(other) {
		return true
	}
	first, _, isNumber := sheetsNumberKey(one, asTyped)
	second, _, alsoNumber := sheetsNumberKey(other, asTyped)
	return isNumber && alsoNumber && first == second
}

// filledOver is a row's values with those that a later item has written over them, as an
// update of the row would.
func filledOver(values, later map[string]any) map[string]any {
	values = maps.Clone(values)
	for name, value := range later {
		if value != nil {
			values[name] = value
		}
	}
	return values
}

// rowsByNumber finds the row whose cell holds a value as a number, where the
// text that the sheet shows matched none; 0 is none. The column is read again
// as numbers only when one of the texts shown can be that number.
func (run *sheetsRun) rowsByNumber(context *writeContext, column string, shown []string) func(value any) (int, error) {
	var digitsShown []string
	return func(value any) (int, error) {
		number, digits, ok := sheetsNumberKey(value, context.valueInput == "USER_ENTERED")
		if !ok || digits == "" {
			return 0, nil
		}
		if digitsShown == nil {
			digitsShown = make([]string, len(shown))
			for index, text := range shown {
				digitsShown[index] = sheetsDigits(text)
			}
		}
		if !slices.ContainsFunc(digitsShown, func(text string) bool { return strings.HasPrefix(text, digits) }) {
			return 0, nil
		}
		rangeA1 := sheetsa1.Quote(context.tab.title) + "!" + column + strconv.Itoa(context.firstDataRow) + ":" + column
		stored, err := run.values(rangeA1, "UNFORMATTED_VALUE", "")
		if err != nil {
			return 0, err
		}
		for position, cells := range stored {
			if len(cells) > 0 && cells[0] == number {
				return context.firstDataRow + position, nil
			}
		}
		return 0, nil
	}
}

// sheetsNumberKey is a value to match rows by as the number it stands for, and
// that number's digits. A sheet shows 12000 as 12,000 or Rp 12.000, and what is
// typed into it as 0812 or +62812 it keeps as 812 and 62812: asTyped reads text
// the way it does.
func sheetsNumberKey(value any, asTyped bool) (float64, string, bool) {
	text := sheetsCellText(value)
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || strings.Trim(text, "+-.0123456789") != "" {
		return 0, "", false
	}
	if _, isText := value.(string); isText && !asTyped && sheetsCellText(number) != text {
		return 0, "", false
	}
	return number, sheetsDigits(sheetsCellText(number)), true
}

// sheetsDigits is the digits of a text, without the zeros they begin with.
func sheetsDigits(text string) string {
	return strings.TrimLeft(strings.Map(func(character rune) rune {
		if character < '0' || character > '9' {
			return -1
		}
		return character
	}, text), "0")
}

// wholeNumber reads a row number out of the shapes an expression leaves it in.
func wholeNumber(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != math.Trunc(typed) || math.IsInf(typed, 0) || math.IsNaN(typed) {
			return 0, false
		}
		return int(typed), true
	case int:
		return typed, true
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		return number, err == nil
	}
	return 0, false
}

// --- Delete and clear ----------------------------------------------------------

// oneSheet refuses items that name another sheet than the first one does. The step works
// on one, so the rows such an item names would go from a sheet it did not mean.
func (run *sheetsRun) oneSheet(resolved []workflow.IRNode, first sheetRef) error {
	for index, node := range resolved[1:] {
		docID, err := sheetsDocumentID(node.Parameters["documentId"])
		if err != nil {
			return run.errorf("item %d: %v", run.itemNumber(index+1), err)
		}
		ref, err := sheetsSheetRef(node.Parameters["sheetName"])
		if err != nil {
			return run.errorf("item %d: %v", run.itemNumber(index+1), err)
		}
		if docID != run.docID || ref != first {
			return run.errorf("item %d names another sheet than item %d, and this step works on one: "+
				"put a Loop Over Items with a batch size of 1 before it", run.itemNumber(index+1), run.itemNumber(0))
		}
	}
	return nil
}

// spanText is a setting of which cells go, or fallback where the author left it empty.
// One that was set and comes to nothing is refused: read as empty, a row that was looked
// for and not found became row 2, and the first record was gone.
func (run *sheetsRun) spanText(index int, parameters map[string]any, key, label, fallback string) (string, error) {
	authored := run.ir.Parameters[key]
	if authored == nil || authored == "" {
		return fallback, nil
	}
	text := textValue(parameters[key], "")
	if strings.TrimSpace(text) == "" {
		return "", run.errorf("item %d: %q came to nothing, so no cells are touched", run.itemNumber(index), label)
	}
	if run.partIsMissing(index, authored) {
		return "", run.errorf("item %d: a part of %q came to nothing, so no cells are touched", run.itemNumber(index), label)
	}
	return text, nil
}

// partIsMissing reports a text in which one of several expressions came to nothing:
// without its rows, A{{ … }}:F{{ … }} is A:F, and that is every row there is.
func (run *sheetsRun) partIsMissing(index int, authored any) bool {
	marker, _ := templateStringsAsExpressions(authored).(map[string]any)
	template, _ := marker["value"].(string)
	bodies, err := expression.Bodies(template)
	if err != nil {
		return false
	}
	context := expressionContext(run.input["main"][index], run.input, run.request, index)
	return slices.ContainsFunc(bodies, func(body string) bool {
		value, err := expression.Evaluate("{{"+body+"}}", context)
		return err != nil || strings.TrimSpace(textValue(value, "")) == ""
	})
}

// spanSwitch is spanText for a setting that is on or off.
func (run *sheetsRun) spanSwitch(index int, parameters map[string]any, key, label string) (bool, error) {
	if on, ok := parameters[key].(bool); ok {
		return on, nil
	}
	text, err := run.spanText(index, parameters, key, label, "false")
	if err != nil {
		return false, err
	}
	on, err := strconv.ParseBool(strings.TrimSpace(text))
	if err != nil {
		return false, run.errorf("item %d: %q must be true or false, not %s", run.itemNumber(index), label, shownValue(parameters[key]))
	}
	return on, nil
}

// spanNumber is spanText for a whole number.
func (run *sheetsRun) spanNumber(index int, parameters map[string]any, key, label string, fallback int) (int, error) {
	text, err := run.spanText(index, parameters, key, label, "")
	if err != nil || text == "" {
		return fallback, err
	}
	number, whole := wholeNumber(parameters[key])
	if !whole {
		return 0, run.errorf("item %d: %q must be a whole number, not %s", run.itemNumber(index), label, shownValue(parameters[key]))
	}
	return number, nil
}

// rowItCameFrom is an expression that is the row number a read put into an
// item, and nothing else: no sum, which may count the rows deleted before it.
var rowItCameFrom = regexp.MustCompile(`^\s*\{\{\s*\$(?:json|\(\s*(?:'[^']*'|"[^"]*")\s*\)\.item\.json)(?:\.row_number|\[\s*(?:'row_number'|"row_number")\s*\])\s*\}\}\s*$`)

// sheetSpan is rows or columns to delete, from a zero-based start to before end.
type sheetSpan struct {
	dimension  string
	start, end int
}

// asTheyWere orders spans that are rows as they were before the step, so that
// none moves another: from the last to the first, each row once.
func asTheyWere(spans []sheetSpan) []sheetSpan {
	slices.SortFunc(spans, func(a, b sheetSpan) int { return a.start - b.start })
	joined := spans[:1]
	for _, span := range spans[1:] {
		if last := &joined[len(joined)-1]; span.start <= last.end {
			last.end = max(last.end, span.end)
			continue
		}
		joined = append(joined, span)
	}
	slices.Reverse(joined)
	return joined
}

func (run *sheetsRun) deleteSpans(items []workflow.Item, resolved []workflow.IRNode, tab sheetsTab) ([]workflow.Item, error) {
	spans := make([]sheetSpan, 0, len(items))
	onlyRows := true
	for index := range items {
		parameters := resolved[index].Parameters
		kind, err := run.spanText(index, parameters, "toDelete", "Delete", "rows")
		if err != nil {
			return nil, err
		}
		count, err := run.spanNumber(index, parameters, "numberToDelete", "Number to delete", 1)
		if err != nil {
			return nil, err
		}
		if count < 1 {
			return nil, run.errorf("item %d: the number to delete must be at least 1", run.itemNumber(index))
		}
		var dimension string
		var start int // zero-based
		switch kind {
		case "rows":
			dimension = "ROWS"
			row, err := run.spanNumber(index, parameters, "startIndex", "Start", 2)
			if err != nil {
				return nil, err
			}
			start = row - 1
			if start < 0 {
				return nil, run.errorf("item %d: the start row must be at least 1", run.itemNumber(index))
			}
			if start == 0 && run.isToolCall() {
				return nil, run.errorf("item %d: row 1 holds the sheet's column names, and a tool call does not delete them", run.itemNumber(index))
			}
		case "columns":
			dimension = "COLUMNS"
			column, err := run.spanText(index, parameters, "startIndex", "Start", "A")
			if err != nil {
				return nil, err
			}
			number := colNumber(column)
			if number < 1 {
				return nil, run.errorf("item %d: the start column %q is not a column letter", run.itemNumber(index), column)
			}
			start = number - 1
		default:
			return nil, run.errorf("item %d: delete %q is not supported, use rows or columns", run.itemNumber(index), kind)
		}
		onlyRows = onlyRows && dimension == "ROWS"
		spans = append(spans, sheetSpan{dimension: dimension, start: start, end: start + count})
	}
	// One request: the spans apply in order, which is what separate requests
	// would do, so a later item sees the rows an earlier one removed. A start
	// that is the row an item was read from means that row all the same.
	authored, _ := templateStringsAsExpressions(run.ir.Parameters["startIndex"]).(map[string]any)
	if template, _ := authored["value"].(string); onlyRows && len(spans) > 1 && rowItCameFrom.MatchString(template) {
		spans = asTheyWere(spans)
	}
	requests := make([]any, 0, len(spans))
	for _, span := range spans {
		requests = append(requests, map[string]any{"deleteDimension": map[string]any{"range": map[string]any{
			"sheetId": tab.gid, "dimension": span.dimension, "startIndex": span.start, "endIndex": span.end,
		}}})
	}
	err := run.call(http.MethodPost, run.documentURL()+":batchUpdate", nil, map[string]any{"requests": requests}, nil)
	run.wrote()
	if err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: map[string]any{"success": true}}}, nil
}

func (run *sheetsRun) clearSpans(items []workflow.Item, resolved []workflow.IRNode, tab sheetsTab) ([]workflow.Item, error) {
	ranges := make([]string, 0, len(items))
	for index := range items {
		parameters := resolved[index].Parameters
		kind, err := run.spanText(index, parameters, "clear", "Clear", "wholeSheet")
		if err != nil {
			return nil, err
		}
		title := sheetsa1.Quote(tab.title)
		var rangeA1 string
		switch kind {
		case "wholeSheet":
			rangeA1 = title
			keep, err := run.spanSwitch(index, parameters, "keepFirstRow", "Keep first row")
			if err != nil {
				return nil, err
			}
			if keep {
				if tab.rowCount < 2 {
					continue
				}
				rangeA1 = title + "!2:" + strconv.Itoa(tab.rowCount)
			}
		case "specificRows":
			start, err := run.spanNumber(index, parameters, "startIndex", "Start", 1)
			if err != nil {
				return nil, err
			}
			count, err := run.spanNumber(index, parameters, "rowsToDelete", "Number of rows to clear", 1)
			if err != nil {
				return nil, err
			}
			if start < 1 || count < 1 {
				return nil, run.errorf("item %d: the start row and the number of rows must be at least 1", run.itemNumber(index))
			}
			rangeA1 = title + "!" + strconv.Itoa(start) + ":" + strconv.Itoa(start+count-1)
		case "specificColumns":
			column, err := run.spanText(index, parameters, "startIndex", "Start", "A")
			if err != nil {
				return nil, err
			}
			start := colNumber(column)
			count, err := run.spanNumber(index, parameters, "columnsToDelete", "Number of columns to clear", 1)
			if err != nil {
				return nil, err
			}
			if start < 1 || count < 1 {
				return nil, run.errorf("item %d: the start column must be a column letter and the number of columns at least 1", run.itemNumber(index))
			}
			rangeA1 = title + "!" + colLetters(start-1) + ":" + colLetters(start+count-2)
		case "specificRange":
			region, err := run.spanText(index, parameters, "range", "Range", "A:F")
			if err != nil {
				return nil, err
			}
			region = sheetsa1.Region(strings.TrimSpace(region))
			if region == "" {
				return nil, run.errorf("item %d: the range to clear is empty", run.itemNumber(index))
			}
			rangeA1 = title + "!" + region
		default:
			return nil, run.errorf("item %d: clear %q is not supported", run.itemNumber(index), kind)
		}
		ranges = append(ranges, rangeA1)
	}
	// Cleared once every item is known to be in order.
	for _, rangeA1 := range ranges {
		err := run.call(http.MethodPost, run.valuesURL(rangeA1)+":clear", nil, map[string]any{}, nil)
		run.wrote()
		if err != nil {
			return nil, err
		}
	}
	return passThrough(items), nil
}
