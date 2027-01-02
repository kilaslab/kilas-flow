package nodes

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The operations that act on a whole spreadsheet or a whole tab rather than on
// rows: create and deleteSpreadsheet on the spreadsheet resource, create (add a
// tab) and remove (delete a tab) on the sheet resource. Each item is one
// request with that item's own parameters, as in n8n, so a batch of ten items
// creates ten spreadsheets. What each answers is n8n's: the new spreadsheet as
// Google describes it, the new tab's properties, {spreadsheetId} for a deleted
// tab and {success: true} for a deleted spreadsheet.

// sheetsAutoRecalc are the recalculation intervals Google accepts.
var sheetsAutoRecalc = map[string]bool{"ON_CHANGE": true, "MINUTE": true, "HOUR": true}

func (run *sheetsRun) structureOperation(resource, operation string, items []workflow.Item, resolved []workflow.IRNode) ([]workflow.Item, error) {
	out := make([]workflow.Item, 0, len(items))
	var there []string
	for index, item := range items {
		parameters := resolved[index].Parameters
		var produced map[string]any
		var err error
		switch {
		case resource == SheetsResourceSpreadsheet && operation == SheetsOperationCreate:
			produced, err = run.createSpreadsheet(parameters)
		case resource == SheetsResourceSpreadsheet:
			produced, err = run.deleteSpreadsheet(parameters)
		case operation == SheetsOperationCreate:
			produced, err = run.createTab(parameters)
		default:
			produced, err = run.removeTab(parameters)
		}
		if err != nil {
			return nil, engine.AtItem(run.ir.Name, run.request, index, len(items), err)
		}
		if produced == nil {
			there = append(there, textValue(parameters["title"], ""))
			continue
		}
		out = append(out, workflow.Item{JSON: produced, Paired: clonePaired(item.Paired)})
	}
	if len(there) > 0 {
		warnOnRun(run.ir, run.request, "No tab was added where the spreadsheet has one with that title already: "+fieldList(there))
	}
	return out, nil
}

// isThere reports whether Google refused a new tab because the spreadsheet has one with
// that title: it says so in words alone, so the tabs are looked at.
func (run *sheetsRun) isThere(refused error, title string) bool {
	var refusal *GoogleAPIError
	if title == "" || !errors.As(refused, &refusal) || refusal.Status != http.StatusBadRequest {
		return false
	}
	run.tabs = nil
	_, err := run.findTab(sheetRef{name: title})
	return err == nil
}

// useDocument aims the run at one item's spreadsheet, forgetting the tabs of
// the one before.
func (run *sheetsRun) useDocument(parameters map[string]any) error {
	docID, err := sheetsDocumentID(parameters["documentId"])
	if err != nil {
		return run.errorf("%v", err)
	}
	if docID != run.docID {
		run.docID, run.tabs = docID, nil
		run.wrote()
	}
	return nil
}

// createSpreadsheet makes a new spreadsheet with the title, the locale, the
// recalculation interval and the starting tabs the item names.
func (run *sheetsRun) createSpreadsheet(parameters map[string]any) (map[string]any, error) {
	properties := map[string]any{"title": textValue(parameters["title"], "")}
	options := sheetsMap(parameters["options"])
	if locale := strings.TrimSpace(textValue(options["locale"], "")); locale != "" {
		properties["locale"] = locale
	}
	if recalc := strings.TrimSpace(textValue(options["autoRecalc"], "")); recalc != "" {
		if !sheetsAutoRecalc[recalc] {
			return nil, run.errorf("autoRecalc %q is not a recalculation interval: use ON_CHANGE, MINUTE or HOUR", recalc)
		}
		properties["autoRecalc"] = recalc
	}
	body := map[string]any{"properties": properties}
	if tabs := sheetsStartingTabs(parameters["sheetsUi"]); len(tabs) > 0 {
		body["sheets"] = tabs
	}
	var created map[string]any
	if err := run.call(http.MethodPost, sheetsAPIRoot+"/spreadsheets", nil, body, &created); err != nil {
		return nil, err
	}
	if created == nil {
		created = map[string]any{}
	}
	return created, nil
}

// sheetsStartingTabs reads the tabs a new spreadsheet starts with, n8n's
// sheetsUi.sheetValues: each a title and whether it is hidden.
func sheetsStartingTabs(raw any) []any {
	list, _ := sheetsMap(raw)["sheetValues"].([]any)
	tabs := make([]any, 0, len(list))
	for _, entry := range list {
		fields := sheetsMap(entry)
		properties := map[string]any{}
		if title, ok := fields["title"].(string); ok && title != "" {
			properties["title"] = title
		}
		if hidden, ok := fields["hidden"].(bool); ok {
			properties["hidden"] = hidden
		}
		tabs = append(tabs, map[string]any{"properties": properties})
	}
	return tabs
}

// deleteSpreadsheet deletes the spreadsheet through Drive, the only API that
// deletes a file. Google lets only its owner do it, and the default OAuth
// scope's drive.file reaches only the spreadsheets this app made or opened.
func (run *sheetsRun) deleteSpreadsheet(parameters map[string]any) (map[string]any, error) {
	if err := run.useDocument(parameters); err != nil {
		return nil, err
	}
	auth := run.auth
	if auth.credentialType == "" {
		auth.credentialType = GoogleSheetsCredentialType
	}
	if auth.credentialType == credentials.GoogleServiceAccountType {
		auth.scope = credentials.GoogleDriveFileScope
	}
	query := url.Values{"supportsAllDrives": []string{"true"}}
	_, _, err := run.executor.google.doAs(run.ctx, run.request, run.ir, auth, http.MethodDelete,
		driveAPIRoot+"/files/"+url.PathEscape(run.docID), query, nil)
	if err != nil {
		var refusal *GoogleAPIError
		if errors.As(err, &refusal) && refusal.Status == http.StatusForbidden && refusal.Reason != googleerr.APIOff {
			refusal.Hint = "Only its owner can delete a spreadsheet, and it goes through Google Drive: a Google Sheets OAuth2 credential " +
				"needs the drive.file scope, and one connected before that was added has to be connected again"
			if refusal.Account != nil {
				refusal.Hint = "Only its owner can delete a spreadsheet"
			}
		}
		return nil, err
	}
	return map[string]any{"success": true}, nil
}

// createTab adds a tab with the title and the options the item names, and
// answers the new tab's properties. It answers nothing where the spreadsheet has a
// tab with that title, as n8n does: a workflow that adds the tab of the month on every
// run goes on. A step that goes on after an error gets the error, which it may be
// waiting for.
func (run *sheetsRun) createTab(parameters map[string]any) (map[string]any, error) {
	if err := run.useDocument(parameters); err != nil {
		return nil, err
	}
	properties := map[string]any{}
	if title := textValue(parameters["title"], ""); title != "" {
		properties["title"] = title
	}
	options := sheetsMap(parameters["options"])
	for _, key := range []string{"hidden", "rightToLeft"} {
		if value, ok := options[key].(bool); ok {
			properties[key] = value
		}
	}
	for _, key := range []string{"sheetId", "index"} {
		raw, present := options[key]
		if !present || raw == nil || raw == "" {
			continue
		}
		number, ok := sheetsWholeNumber(raw)
		if !ok {
			return nil, run.errorf("%s must be a whole number of 0 or more, not %v", key, raw)
		}
		properties[key] = number
	}
	if raw := strings.TrimSpace(textValue(options["tabColor"], "")); raw != "" {
		color, err := sheetsTabColor(raw)
		if err != nil {
			return nil, run.errorf("%v", err)
		}
		properties["tabColor"] = color
	}
	body := map[string]any{"requests": []any{map[string]any{"addSheet": map[string]any{"properties": properties}}}}
	var answer struct {
		Replies []struct {
			AddSheet struct {
				Properties map[string]any `json:"properties"`
			} `json:"addSheet"`
		} `json:"replies"`
	}
	if err := run.call(http.MethodPost, run.documentURL()+":batchUpdate", nil, body, &answer); err != nil {
		if !run.request.TolerateItemFailures && run.isThere(err, textValue(parameters["title"], "")) {
			return nil, nil
		}
		return nil, err
	}
	run.tabs = nil
	if len(answer.Replies) == 0 || answer.Replies[0].AddSheet.Properties == nil {
		return nil, run.errorf("Google answered the new tab without its properties")
	}
	return answer.Replies[0].AddSheet.Properties, nil
}

// removeTab deletes the tab the item names, found by its gid or its title.
func (run *sheetsRun) removeTab(parameters map[string]any) (map[string]any, error) {
	if err := run.useDocument(parameters); err != nil {
		return nil, err
	}
	ref, err := sheetsSheetRef(parameters["sheetName"])
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	tab, err := run.findTab(ref)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"requests": []any{map[string]any{"deleteSheet": map[string]any{"sheetId": tab.gid}}}}
	var answer map[string]any
	if err := run.call(http.MethodPost, run.documentURL()+":batchUpdate", nil, body, &answer); err != nil {
		return nil, err
	}
	run.tabs = nil
	run.wrote()
	if answer == nil {
		answer = map[string]any{}
	}
	// n8n passes Google's answer on without the empty reply a deleted tab gets.
	delete(answer, "replies")
	return answer, nil
}

// sheetsWholeNumber reads a gid or an index: a whole number of 0 or more,
// written as a number or as its digits.
func sheetsWholeNumber(raw any) (int64, bool) {
	switch typed := raw.(type) {
	case float64:
		if typed < 0 || typed != math.Trunc(typed) || typed > math.MaxInt32 {
			return 0, false
		}
		return int64(typed), true
	case int:
		return int64(typed), typed >= 0
	case int64:
		return typed, typed >= 0
	case string:
		number, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil || number < 0 || number > math.MaxInt32 {
			return 0, false
		}
		return number, true
	}
	return 0, false
}

// sheetsTabColor reads a hex color, with or without its #, as the fractions of
// red, green and blue Google takes.
func sheetsTabColor(text string) (map[string]any, error) {
	hex := strings.TrimPrefix(strings.TrimSpace(text), "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	value, err := strconv.ParseUint(hex, 16, 32)
	if len(hex) != 6 || err != nil {
		return nil, fmt.Errorf("tabColor %q is not a hex color such as #0aa55c", text)
	}
	channel := func(shift uint) float64 { return float64((value>>shift)&0xff) / 255 }
	return map[string]any{"red": channel(16), "green": channel(8), "blue": channel(0)}, nil
}
