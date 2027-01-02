package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// excelPageSize is how many rows, columns, sheets or workbooks a listing
	// asks for at a time.
	excelPageSize = 100
	// excelMaxPages bounds one listing of a table's rows or columns, which
	// Graph pages with $skip and no next link, so a table that keeps
	// answering cannot hold a run forever.
	excelMaxPages = 1000
	// excelDriveBase is the signed-in account's own drive, under which every
	// workbook the node opens is addressed.
	excelDriveBase = "/me/drive"
)

// excelRangePattern is a cell or a block of cells in A1 notation: A1, B2:D9,
// or whole rows such as 2:9. Nothing else may sit between the quotes of the
// range(address='…') segment the address is written into.
var excelRangePattern = regexp.MustCompile(`^(?:[A-Za-z]{1,3}[0-9]{1,7}(?::[A-Za-z]{1,3}[0-9]{1,7})?|[0-9]{1,7}:[0-9]{1,7})$`)

// excelColumnsOnly is a range of whole columns, A:D, which Graph would answer
// with a million rows of mostly nothing. n8n refuses it as well.
var excelColumnsOnly = regexp.MustCompile(`^[A-Za-z]{1,3}:[A-Za-z]{1,3}$`)

// excelCell splits a cell address into its column letters and its row.
var excelCell = regexp.MustCompile(`^([A-Za-z]{1,3})([0-9]{1,7})$`)

// MicrosoftExcelExecutor runs the Microsoft Excel node. It sends its requests
// through the same Graph client as the Outlook node: the instance's egress
// policy, the credential's host scope, and its token placed only after both.
type MicrosoftExcelExecutor struct {
	graph *MicrosoftOutlookExecutor
}

// NewMicrosoftExcelExecutor builds the Excel node over the egress policy.
func NewMicrosoftExcelExecutor(policy safehttp.Policy) *MicrosoftExcelExecutor {
	return newMicrosoftExcelExecutor(policy, outlookGraphRoot)
}

func newMicrosoftExcelExecutor(policy safehttp.Policy, root string) *MicrosoftExcelExecutor {
	return &MicrosoftExcelExecutor{graph: newMicrosoftOutlookExecutor(policy, root)}
}

// Execute runs an append once for the whole batch, as n8n does, so the rows
// land in one request and in the order of the items; every other operation
// runs once for each item. Under continue-on-fail the runner hands the node
// one item at a time, and an append then writes that item's row on its own.
func (executor *MicrosoftExcelExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	resolved := make([]workflow.IRNode, len(items))
	for index, item := range items {
		node, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		resolved[index] = node
	}
	resource, operation := excelOperation(resolved[0])
	if operation == ExcelOperationAppend && MicrosoftExcelSupports(resource, operation) {
		box, err := executor.drive(ctx, resolved[0], request)
		if err != nil {
			return nil, err
		}
		targets, err := excelTargets(resolved, resource)
		if err != nil {
			return nil, err
		}
		if len(targets) == 1 {
			produced, err := executor.appendRows(ctx, resolved, items, targets[0], request, box, resource)
			if err != nil {
				return nil, err
			}
			return workflow.NodeOutput{produced}, nil
		}
		answers := make([][]workflow.Item, len(items))
		for _, target := range targets {
			own, parameters := make([]workflow.Item, len(target)), make([]workflow.IRNode, len(target))
			for position, index := range target {
				own[position], parameters[position] = items[index], resolved[index]
			}
			produced, err := executor.appendRows(ctx, parameters, own, target, request, box, resource)
			if err != nil {
				return nil, err
			}
			if len(produced) != len(target) {
				answers[target[0]] = produced
				continue
			}
			for position, index := range target {
				answers[index] = produced[position : position+1]
			}
		}
		return workflow.NodeOutput{slices.Concat(answers...)}, nil
	}
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		produced, err := executor.runItem(ctx, resolved[index], request)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		for position := range produced {
			produced[position].Paired = item.Paired
		}
		output = append(output, produced...)
	}
	return workflow.NodeOutput{output}, nil
}

// excelTargets sorts the items of an append by the sheet or the table they
// name, in the order those come up. An item that names none goes where the
// first one does, and Raw mode writes what the first item says.
func excelTargets(resolved []workflow.IRNode, resource string) ([][]int, error) {
	path, keys := excelSheetPath, []string{"workbook", "worksheet"}
	if resource == ExcelResourceTable {
		path, keys = excelTablePath, []string{"workbook", "worksheet", "table"}
	}
	first, err := path(resolved[0])
	if err != nil {
		return nil, err
	}
	targets, at := [][]int{{}}, map[string]int{first: 0}
	raw := strings.TrimSpace(textValue(resolved[0].Parameters["dataMode"], "")) == ExcelDataModeRaw
	for index, node := range resolved {
		target := first
		if !raw && !slices.ContainsFunc(keys, func(key string) bool { return strings.TrimSpace(locatorValue(node.Parameters[key])) == "" }) {
			if target, err = path(node); err != nil {
				return nil, err
			}
		}
		position, known := at[target]
		if !known {
			position = len(targets)
			at[target] = position
			targets = append(targets, nil)
		}
		targets[position] = append(targets[position], index)
	}
	return targets, nil
}

func excelOperation(ir workflow.IRNode) (string, string) {
	resource := strings.TrimSpace(textValue(ir.Parameters["resource"], ExcelResourceWorkbook))
	operation := strings.TrimSpace(textValue(ir.Parameters["operation"], excelDefaultOperation[resource]))
	return resource, operation
}

// runItem performs one item's read or sheet creation.
func (executor *MicrosoftExcelExecutor) runItem(ctx context.Context, ir workflow.IRNode, request engine.Request) ([]workflow.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resource, operation := excelOperation(ir)
	if !MicrosoftExcelSupports(resource, operation) || operation == ExcelOperationAppend {
		return nil, unsupportedChatOperation(ir, "Microsoft Excel", resource, operation)
	}
	box, err := executor.drive(ctx, ir, request)
	if err != nil {
		return nil, err
	}
	switch resource + "." + operation {
	case "workbook.getAll":
		return executor.listed(ctx, ir, request, box, "/root/search(q='.xlsx')", "list the workbooks")
	case "workbook.addWorksheet":
		return executor.addWorksheet(ctx, ir, request, box)
	case "worksheet.getAll":
		workbook, err := excelID(ir, "workbook", "workbook")
		if err != nil {
			return nil, err
		}
		return executor.listed(ctx, ir, request, box, "/items/"+workbook+"/workbook/worksheets", "list the sheets")
	case "worksheet.readRows":
		return executor.readRows(ctx, ir, request, box)
	case "table.getRows":
		return executor.getRows(ctx, ir, request, box)
	case "table.lookup":
		return executor.lookup(ctx, ir, request, box)
	case "table.getColumns":
		return executor.getColumns(ctx, ir, request, box)
	}
	return nil, unsupportedChatOperation(ir, "Microsoft Excel", resource, operation)
}

// drive resolves the node's credential and addresses the signed-in
// account's own drive.
func (executor *MicrosoftExcelExecutor) drive(ctx context.Context, ir workflow.IRNode, request engine.Request) (outlookMailbox, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, MicrosoftExcelCredentialType)
	if err != nil {
		return outlookMailbox{}, err
	}
	if !found {
		return outlookMailbox{}, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, MicrosoftExcelCredentialType)
	}
	if err := credential.CheckType(MicrosoftExcelCredentialType); err != nil {
		return outlookMailbox{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if strings.TrimSpace(credential.Fields["access_token"]) == "" {
		return outlookMailbox{}, fmt.Errorf("node %q: the Microsoft Excel credential is not connected: open it and press Connect", ir.Name)
	}
	return outlookMailbox{base: excelDriveBase, credential: credential}, nil
}

// excelID reads a workbook, sheet or table locator and returns it as one
// escaped path segment. A list pick stores an ID with its ! written as %21,
// which is read back; a value that is nothing but dots, which a server could
// read as a step up the path, is refused.
func excelID(ir workflow.IRNode, key, noun string) (string, error) {
	value := locatorValue(ir.Parameters[key])
	if strings.Contains(value, "%") {
		if decoded, err := url.PathUnescape(value); err == nil {
			value = decoded
		}
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("node %q: name the %s to use", ir.Name, noun)
	}
	if strings.Trim(value, ".") == "" || len(value) > 512 {
		return "", fmt.Errorf("node %q: %q is not a %s ID", ir.Name, truncateUTF8(value, 40), noun)
	}
	// Personal OneDrive IDs hold a !, which Graph wants as it is; a ! is
	// allowed in a path, so the escaped form keeps it.
	return strings.ReplaceAll(url.PathEscape(value), "%21", "!"), nil
}

// excelSheetPath is the path of a sheet inside a workbook.
func excelSheetPath(ir workflow.IRNode) (string, error) {
	workbook, err := excelID(ir, "workbook", "workbook")
	if err != nil {
		return "", err
	}
	sheet, err := excelID(ir, "worksheet", "sheet")
	if err != nil {
		return "", err
	}
	return "/items/" + workbook + "/workbook/worksheets/" + sheet, nil
}

// excelTablePath is the path of a table inside a sheet.
func excelTablePath(ir workflow.IRNode) (string, error) {
	sheet, err := excelSheetPath(ir)
	if err != nil {
		return "", err
	}
	table, err := excelID(ir, "table", "table")
	if err != nil {
		return "", err
	}
	return sheet + "/tables/" + table, nil
}

// excelWhole reads a whole number of at least zero, fallback when unset.
func excelWhole(ir workflow.IRNode, parameters map[string]any, key string, fallback int) (int, error) {
	raw, present := parameters[key]
	if !present || raw == nil || textValue(raw, "") == "" {
		return fallback, nil
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(textValue(raw, "")), 64)
	if err != nil || number < 0 || number != float64(int(number)) {
		return 0, fmt.Errorf("node %q: %s must be a whole number of at least 0, got %s", ir.Name, key, truncateUTF8(textValue(raw, ""), 40))
	}
	return int(number), nil
}

// excelRaw reads the RAW Data switch and the field it writes to.
func excelRaw(parameters map[string]any) (bool, string) {
	raw := outlookTruthy(parameters["rawData"])
	property := strings.TrimSpace(textValue(parameters["dataProperty"], "data"))
	return raw, property
}

// excelRange is a Graph range: its A1 address and its cells.
type excelRange struct {
	Address string  `json:"address"`
	Values  [][]any `json:"values"`
}

// empty reports the used range of an empty sheet, which Graph gives as the one
// cell A1 with nothing in it. A sheet whose only cell is a heading has the same
// address.
func (used excelRange) empty() bool {
	return !strings.Contains(excelAddressCells(used.Address), ":") &&
		(len(used.Values) == 0 || len(used.Values[0]) == 0 || excelCellText(used.Values[0][0]) == "")
}

// rangeAnswer reads a range Graph answered with, keeping the whole answer for
// RAW output.
func excelRangeAnswer(ir workflow.IRNode, answer map[string]any, action string) (excelRange, error) {
	encoded, err := json.Marshal(answer)
	if err != nil {
		return excelRange{}, fmt.Errorf("node %q: Microsoft Graph's answer to %s could not be read", ir.Name, action)
	}
	var parsed excelRange
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		return excelRange{}, fmt.Errorf("node %q: Microsoft Graph did not answer %s with a range", ir.Name, action)
	}
	return parsed, nil
}

// excelHeader names the columns of a header row. A cell that is a number or
// a date serial is named by its text, as the sheet shows it.
func excelHeader(row []any) []string {
	columns := make([]string, len(row))
	for index, cell := range row {
		columns[index] = excelCellText(cell)
	}
	return columns
}

func excelCellText(cell any) string {
	if cell == nil {
		return ""
	}
	return textValue(cell, "")
}

// excelRowItems turns rows into items keyed by the columns; a row shorter
// than the header leaves the rest of its columns empty.
func excelRowItems(columns []string, rows [][]any) []workflow.Item {
	items := make([]workflow.Item, 0, len(rows))
	for _, row := range rows {
		object := make(map[string]any, len(columns))
		for index, column := range columns {
			if index < len(row) {
				object[column] = row[index]
			} else {
				object[column] = nil
			}
		}
		items = append(items, workflow.Item{JSON: object})
	}
	return items
}

// --- Reading --------------------------------------------------------------------

func (executor *MicrosoftExcelExecutor) listed(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox, path, action string) ([]workflow.Item, error) {
	query := url.Values{}
	if fields := strings.TrimSpace(textValue(mapValue(ir.Parameters["filters"])["fields"], "")); fields != "" {
		query.Set("$select", fields)
	}
	entries, err := executor.graph.list(ctx, ir, request, box, path, query, action)
	if err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(entries))
	for _, entry := range entries {
		items = append(items, workflow.Item{JSON: entry})
	}
	return items, nil
}

func (executor *MicrosoftExcelExecutor) addWorksheet(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox) ([]workflow.Item, error) {
	workbook, err := excelID(ir, "workbook", "workbook")
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if name := strings.TrimSpace(textValue(mapValue(ir.Parameters["additionalFields"])["name"], "")); name != "" {
		body["name"] = name
	}
	answer, err := executor.graph.object(ctx, ir, request, box, http.MethodPost, "/items/"+workbook+"/workbook/worksheets/add", nil, body, "add the sheet")
	if err != nil {
		return nil, err
	}
	return outlookOne(answer), nil
}

// readRows reads a sheet's used range, or the range named, and makes an
// item of each row under the header row.
func (executor *MicrosoftExcelExecutor) readRows(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox) ([]workflow.Item, error) {
	sheet, err := excelSheetPath(ir)
	if err != nil {
		return nil, err
	}
	options := mapValue(ir.Parameters["options"])
	raw, property := excelRaw(options)
	useRange := outlookTruthy(ir.Parameters["useRange"])
	keyRow, dataStartRow := 0, 1
	path := sheet + "/usedRange"
	if useRange {
		address := strings.TrimSpace(textValue(ir.Parameters["range"], ""))
		if address != "" {
			if excelColumnsOnly.MatchString(address) {
				return nil, fmt.Errorf("node %q: name the range more precisely, such as A1:B5; a range of whole columns like %s is not read", ir.Name, address)
			}
			if !excelRangePattern.MatchString(address) {
				return nil, fmt.Errorf("node %q: %q is not a range in A1 notation, such as A1:D20", ir.Name, truncateUTF8(address, 40))
			}
			path = sheet + "/range(address='" + strings.ToUpper(address) + "')"
		}
		if keyRow, err = excelWhole(ir, ir.Parameters, "keyRow", 0); err != nil {
			return nil, err
		}
		if dataStartRow, err = excelWhole(ir, ir.Parameters, "dataStartRow", 1); err != nil {
			return nil, err
		}
	}
	query := url.Values{}
	if fields := strings.TrimSpace(textValue(options["fields"], "")); raw && fields != "" {
		query.Set("$select", fields)
	}
	answer, err := executor.graph.object(ctx, ir, request, box, http.MethodGet, path, query, nil, "read the sheet")
	if err != nil {
		return nil, err
	}
	if raw {
		return outlookOne(map[string]any{property: answer}), nil
	}
	cells, err := excelRangeAnswer(ir, answer, "read the sheet")
	if err != nil {
		return nil, err
	}
	if cells.Values == nil {
		// Graph leaves the cells out of a range without an end, such as the whole rows 2:9.
		return nil, fmt.Errorf("node %q: Microsoft Graph answered with no cells, which it does for whole rows: name the first and the last cell, such as A2:D9", ir.Name)
	}
	if keyRow >= len(cells.Values) {
		return nil, fmt.Errorf("node %q: the header row %d is past the %d rows read", ir.Name, keyRow, len(cells.Values))
	}
	columns := excelHeader(cells.Values[keyRow])
	rows := make([][]any, 0, len(cells.Values))
	for index := dataStartRow; index < len(cells.Values); index++ {
		if index == keyRow {
			continue
		}
		rows = append(rows, cells.Values[index])
	}
	return excelRowItems(columns, rows), nil
}

// tableRow is one row of a table as Graph lists it: its cells in a list of
// one list.
type tableRow struct {
	Index  any     `json:"index"`
	Values [][]any `json:"values"`
}

// skipped reads a table's rows or columns, which Graph pages with $top and
// $skip, up to the limit (0 for all) or the page bound.
func (executor *MicrosoftExcelExecutor) skipped(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox, path string, query url.Values, limit int, action string) ([]map[string]any, error) {
	collected := []map[string]any{}
	for page := 0; ; page++ {
		if page >= excelMaxPages {
			return nil, fmt.Errorf("node %q: %s reached %d pages of %d", ir.Name, action, excelMaxPages, excelPageSize)
		}
		size := excelPageSize
		if limit > 0 && limit-len(collected) < size {
			size = limit - len(collected)
		}
		paged := url.Values{}
		for key, values := range query {
			paged[key] = values
		}
		paged.Set("$top", strconv.Itoa(size))
		if len(collected) > 0 {
			paged.Set("$skip", strconv.Itoa(len(collected)))
		}
		contents, err := executor.graph.expect(ctx, ir, request, box, http.MethodGet, executor.graph.address(box, path, paged), nil, action)
		if err != nil {
			return nil, err
		}
		var answer struct {
			Value []map[string]any `json:"value"`
		}
		if err := json.Unmarshal(contents, &answer); err != nil {
			return nil, fmt.Errorf("node %q: Microsoft Graph did not answer %s with a list in JSON", ir.Name, action)
		}
		for _, entry := range answer.Value {
			if entry != nil {
				collected = append(collected, entry)
			}
		}
		if len(answer.Value) < size || (limit > 0 && len(collected) >= limit) {
			return collected, nil
		}
	}
}

// tableColumns names a table's columns, in order.
func (executor *MicrosoftExcelExecutor) tableColumns(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox, table string) ([]string, error) {
	entries, err := executor.skipped(ctx, ir, request, box, table+"/columns", url.Values{"$select": {"name"}}, 0, "read the table's columns")
	if err != nil {
		return nil, err
	}
	columns := make([]string, 0, len(entries))
	for _, entry := range entries {
		columns = append(columns, textValue(entry["name"], ""))
	}
	return columns, nil
}

// tableRows reads a table's rows as cells.
func excelTableRows(ir workflow.IRNode, entries []map[string]any) ([][]any, error) {
	rows := make([][]any, 0, len(entries))
	for _, entry := range entries {
		encoded, _ := json.Marshal(entry)
		var row tableRow
		if err := json.Unmarshal(encoded, &row); err != nil {
			return nil, fmt.Errorf("node %q: Microsoft Graph answered with a table row that has no cells", ir.Name)
		}
		if len(row.Values) == 0 {
			rows = append(rows, nil)
			continue
		}
		rows = append(rows, row.Values[0])
	}
	return rows, nil
}

func (executor *MicrosoftExcelExecutor) getRows(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox) ([]workflow.Item, error) {
	table, err := excelTablePath(ir)
	if err != nil {
		return nil, err
	}
	limit, err := outlookLimit(ir)
	if err != nil {
		return nil, err
	}
	raw, property := excelRaw(ir.Parameters)
	filters := mapValue(ir.Parameters["filters"])
	query := url.Values{}
	if fields := strings.TrimSpace(textValue(filters["fields"], "")); raw && fields != "" {
		query.Set("$select", fields)
	}
	entries, err := executor.skipped(ctx, ir, request, box, table+"/rows", query, limit, "read the table's rows")
	if err != nil {
		return nil, err
	}
	if raw {
		listed := make([]any, 0, len(entries))
		for _, entry := range entries {
			listed = append(listed, entry)
		}
		return outlookOne(map[string]any{property: listed}), nil
	}
	columns, err := executor.tableColumns(ctx, ir, request, box, table)
	if err != nil {
		return nil, err
	}
	rows, err := excelTableRows(ir, entries)
	if err != nil {
		return nil, err
	}
	items := excelRowItems(columns, rows)
	kept := excelColumnFilter(filters["column"])
	if len(kept) > 0 {
		for index := range items {
			for key := range items[index].JSON {
				if !kept[key] {
					delete(items[index].JSON, key)
				}
			}
		}
	}
	return items, nil
}

func excelColumnFilter(raw any) map[string]bool {
	kept := map[string]bool{}
	switch typed := raw.(type) {
	case []any:
		for _, entry := range typed {
			if name := textValue(entry, ""); name != "" {
				kept[name] = true
			}
		}
	case string:
		for _, name := range strings.Split(typed, ",") {
			if name = strings.TrimSpace(name); name != "" {
				kept[name] = true
			}
		}
	case float64, int, int64:
		// A column named by a number, such as a year.
		kept[textValue(typed, "")] = true
	}
	return kept
}

// getColumns lists a table's columns by name, or as Graph gives them.
func (executor *MicrosoftExcelExecutor) getColumns(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox) ([]workflow.Item, error) {
	table, err := excelTablePath(ir)
	if err != nil {
		return nil, err
	}
	limit, err := outlookLimit(ir)
	if err != nil {
		return nil, err
	}
	raw, property := excelRaw(ir.Parameters)
	query := url.Values{}
	if fields := strings.TrimSpace(textValue(mapValue(ir.Parameters["filters"])["fields"], "")); raw && fields != "" {
		query.Set("$select", fields)
	}
	entries, err := executor.skipped(ctx, ir, request, box, table+"/columns", query, limit, "read the table's columns")
	if err != nil {
		return nil, err
	}
	if raw {
		listed := make([]any, 0, len(entries))
		for _, entry := range entries {
			listed = append(listed, entry)
		}
		return outlookOne(map[string]any{property: listed}), nil
	}
	items := make([]workflow.Item, 0, len(entries))
	for _, entry := range entries {
		items = append(items, workflow.Item{JSON: map[string]any{"name": entry["name"]}})
	}
	return items, nil
}

// lookup reads every row of the table and keeps those whose cell in the
// lookup column reads as the lookup value.
func (executor *MicrosoftExcelExecutor) lookup(ctx context.Context, ir workflow.IRNode, request engine.Request, box outlookMailbox) ([]workflow.Item, error) {
	table, err := excelTablePath(ir)
	if err != nil {
		return nil, err
	}
	column := textValue(ir.Parameters["lookupColumn"], "")
	value := textValue(ir.Parameters["lookupValue"], "")
	if strings.TrimSpace(column) == "" {
		return nil, fmt.Errorf("node %q: name the column to look in", ir.Name)
	}
	entries, err := executor.skipped(ctx, ir, request, box, table+"/rows", url.Values{}, 0, "read the table's rows")
	if err != nil {
		return nil, err
	}
	columns, err := executor.tableColumns(ctx, ir, request, box, table)
	if err != nil {
		return nil, err
	}
	found := false
	for _, name := range columns {
		if name == column {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("node %q: the table has no column named %q", ir.Name, truncateUTF8(column, 60))
	}
	rows, err := excelTableRows(ir, entries)
	if err != nil {
		return nil, err
	}
	all := outlookTruthy(mapValue(ir.Parameters["options"])["returnAllMatches"])
	matches := make([]workflow.Item, 0)
	for _, item := range excelRowItems(columns, rows) {
		cell := item.JSON[column]
		if cell == nil || excelCellText(cell) != value {
			continue
		}
		matches = append(matches, item)
		if !all {
			break
		}
	}
	return matches, nil
}

// --- Appending ------------------------------------------------------------------

// appendRows writes the batch's rows below a sheet's used range, or at the
// end of a table, in one request. places are the items' places in the step's input.
func (executor *MicrosoftExcelExecutor) appendRows(ctx context.Context, resolved []workflow.IRNode, items []workflow.Item, places []int, request engine.Request, box outlookMailbox, resource string) ([]workflow.Item, error) {
	first := resolved[0]
	mode := strings.TrimSpace(textValue(first.Parameters["dataMode"], ExcelDataModeDefine))
	switch mode {
	case ExcelDataModeDefine, ExcelDataModeAutoMap, ExcelDataModeRaw:
	default:
		return nil, fmt.Errorf("node %q: data mode %q is not one of define, autoMap or raw", first.Name, truncateUTF8(mode, 40))
	}
	options := mapValue(first.Parameters["options"])
	raw, property := excelRaw(options)

	var target string
	var columns []string
	var used excelRange
	var err error
	if resource == ExcelResourceTable {
		if target, err = excelTablePath(first); err != nil {
			return nil, err
		}
		if columns, err = executor.tableColumns(ctx, first, request, box, target); err != nil {
			return nil, err
		}
	} else {
		if target, err = excelSheetPath(first); err != nil {
			return nil, err
		}
		holds, release, err := excelWriters.acquire(ctx, request.Execution.TenantID, target)
		if err != nil {
			return nil, fmt.Errorf("node %q: other runs are writing this sheet: %w", first.Name, err)
		}
		defer release()
		ctx = holds
		answer, err := executor.graph.object(ctx, first, request, box, http.MethodGet, target+"/usedRange", nil, nil, "read the sheet's used range")
		if err != nil {
			return nil, err
		}
		if used, err = excelRangeAnswer(first, answer, "read the sheet's used range"); err != nil {
			return nil, err
		}
		if used.empty() && mode != ExcelDataModeRaw {
			return nil, fmt.Errorf("node %q: the sheet is empty, so it has no header row to map the items to: write its first rows in Raw mode", first.Name)
		}
		if len(used.Values) > 0 {
			columns = excelHeader(used.Values[0])
		}
	}

	var values [][]any
	unsaved := map[string]bool{}
	lay := func(index int, fields map[string]any) error {
		missed := 0
		for name := range fields {
			if !slices.Contains(columns, name) {
				unsaved[name] = true
				missed++
			}
		}
		if missed == len(fields) && missed > 0 {
			// The row would be empty, and the run say that it was added.
			return fmt.Errorf("node %q: item %d: none of the fields can be saved, because there is no column with this name: %s. "+
				"The columns are: %s", first.Name, request.ItemOffset+places[index]+1, fieldList(slices.Sorted(maps.Keys(fields))), fieldList(columns))
		}
		values = append(values, excelRowFor(columns, fields))
		return nil
	}
	switch mode {
	case ExcelDataModeRaw:
		if values, err = excelRawRows(first, resource == ExcelResourceWorksheet); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(resolved, func(node workflow.IRNode) bool {
			return !reflect.DeepEqual(node.Parameters["data"], first.Parameters["data"])
		}) {
			warnOnRun(first, request, fmt.Sprintf("Raw mode writes the rows of the first item only, and the %d items after it have rows of their own. "+
				"Use Map each column below for a row of each item", len(items)-1))
		}
	case ExcelDataModeAutoMap:
		for index, item := range items {
			if err := lay(index, item.JSON); err != nil {
				return nil, err
			}
		}
	case ExcelDataModeDefine:
		for index := range items {
			entries, listed := supabaseCollectionRows(resolved[index].Parameters["fieldsUi"], "values")
			if !listed {
				return nil, fmt.Errorf("node %q: Values to send is not a list of columns and values", first.Name)
			}
			defined := make(map[string]any, len(entries))
			for _, entry := range entries {
				defined[textValue(entry["column"], "")] = entry["fieldValue"]
			}
			if err := lay(index, defined); err != nil {
				return nil, err
			}
		}
	}
	if len(unsaved) > 0 {
		warnOnRun(first, request, "Not saved, because there is no column with this name: "+fieldList(slices.Sorted(maps.Keys(unsaved))))
	}
	if len(values) == 0 {
		return nil, fmt.Errorf("node %q: there are no rows to append", first.Name)
	}

	var answer map[string]any
	if resource == ExcelResourceTable {
		body := map[string]any{"values": values}
		if index, err := excelWhole(first, options, "index", 0); err != nil {
			return nil, err
		} else if index > 0 {
			body["index"] = index
		}
		answer, err = executor.graph.object(ctx, first, request, box, http.MethodPost, target+"/rows/add", nil, body, "add the rows to the table")
	} else {
		address, rangeErr := excelAppendRange(used, len(values[0]), len(values))
		if rangeErr != nil {
			return nil, fmt.Errorf("node %q: %w", first.Name, rangeErr)
		}
		answer, err = executor.graph.object(ctx, first, request, box, http.MethodPatch, target+"/range(address='"+address+"')", nil, map[string]any{"values": values}, "append the rows")
	}
	if err != nil {
		return nil, err
	}
	if raw {
		produced := outlookOne(map[string]any{property: answer})
		produced[0].Paired = items[0].Paired
		return produced, nil
	}
	written, err := excelRangeAnswer(first, answer, "append the rows")
	if err != nil {
		return nil, err
	}
	produced := excelRowItems(columns, written.Values)
	for index := range produced {
		if mode != ExcelDataModeRaw && index < len(items) {
			produced[index].Paired = items[index].Paired
		} else {
			produced[index].Paired = items[0].Paired
		}
	}
	return produced, nil
}

// excelRowFor lays an item's fields out in the order of the columns. A field
// the item lacks is sent as null, which leaves its cell empty; a list or an
// object is written as its JSON text, since a cell holds one value.
func excelRowFor(columns []string, fields map[string]any) []any {
	row := make([]any, len(columns))
	for index, column := range columns {
		value, present := fields[column]
		if !present {
			continue
		}
		row[index] = cellOf(value)
	}
	return row
}

// excelRawRows reads Raw mode's rows: a list of lists, every one as long as
// the first. A sheet takes only text, as n8n's node does; a table takes any
// cell value Graph does.
func excelRawRows(ir workflow.IRNode, textOnly bool) ([][]any, error) {
	decoded, err := jsonParameter(ir.Parameters["data"])
	if err != nil {
		return nil, fmt.Errorf("node %q: Data is not valid JSON: %v", ir.Name, err)
	}
	list, isList := decoded.([]any)
	if !isList {
		return nil, fmt.Errorf("node %q: Data must be a list of lists, such as [[\"a\", \"b\"]]", ir.Name)
	}
	rows := make([][]any, 0, len(list))
	for index, entry := range list {
		row, isRow := entry.([]any)
		if !isRow {
			return nil, fmt.Errorf("node %q: Data must be a list of lists; row %d is not a list", ir.Name, index+1)
		}
		if len(row) == 0 {
			return nil, fmt.Errorf("node %q: Data row %d has no cells", ir.Name, index+1)
		}
		if len(rows) > 0 && len(row) != len(rows[0]) {
			return nil, fmt.Errorf("node %q: Data row %d has %d cells and the first row %d; every row needs as many", ir.Name, index+1, len(row), len(rows[0]))
		}
		for _, cell := range row {
			switch cell.(type) {
			case string:
			case nil, bool, float64:
				if textOnly {
					return nil, fmt.Errorf("node %q: Data must be a list of lists of text; row %d holds a value that is not text", ir.Name, index+1)
				}
			default:
				return nil, fmt.Errorf("node %q: Data row %d holds a list or an object, which a cell cannot", ir.Name, index+1)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// excelAddressCells is an address without its sheet name: Sheet1!A1:C5 is
// A1:C5. A quoted sheet name may hold a !, so the last one splits.
func excelAddressCells(address string) string {
	if cut := strings.LastIndex(address, "!"); cut >= 0 {
		return address[cut+1:]
	}
	return address
}

// excelAppendRange is where rows go below a used range: from its first column
// on the row after its last, as wide and as tall as the rows. A sheet that is
// empty takes them from its first cell.
func excelAppendRange(used excelRange, columns, rows int) (string, error) {
	cells := excelAddressCells(used.Address)
	from, to, _ := strings.Cut(cells, ":")
	if to == "" {
		to = from
	}
	start := excelCell.FindStringSubmatch(from)
	end := excelCell.FindStringSubmatch(to)
	if start == nil || end == nil {
		return "", fmt.Errorf("the sheet's used range %q is not a block of cells", truncateUTF8(used.Address, 60))
	}
	lastRow, _ := strconv.Atoi(end[2])
	row := lastRow + 1
	if used.empty() {
		row = lastRow
	}
	first := strings.ToUpper(start[1])
	last, err := excelColumnAfter(first, columns-1)
	if err != nil {
		return "", err
	}
	if row+rows-1 > 1048576 {
		return "", errors.New("the rows would run past the last row of the sheet")
	}
	return fmt.Sprintf("%s%d:%s%d", first, row, last, row+rows-1), nil
}

// excelColumnAfter is the column letters offset columns to the right.
func excelColumnAfter(letters string, offset int) (string, error) {
	number := 0
	for _, letter := range letters {
		number = number*26 + int(letter-'A'+1)
	}
	number += offset
	if number > 16384 {
		return "", errors.New("the rows would run past the last column of the sheet, XFD")
	}
	result := ""
	for number > 0 {
		number--
		result = string(rune('A'+number%26)) + result
		number /= 26
	}
	return result, nil
}
