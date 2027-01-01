package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The helpers the Google Calendar and Google Docs nodes share on top of the
// GoogleClient every Google node calls through: one call that turns Google's
// error document into a sentence an author can act on, and the readers for
// the date and time values n8n's parameters hold.

// workspaceItems runs a Calendar or Docs node once per input item, with the
// item's parameters resolved once.
//
// Unlike resolveGoogleIR, a nested string is an expression only when it
// carries n8n's `=` marker: an n8n export writes a nested expression as
// "={{ $json.name }}", and a nested string without it is literal text. The
// difference matters here because "{{name}}" is the placeholder a document
// template's Replace All looks for, and an event description may hold braces.
// The editor stores its own expressions as markers, which resolve as ever.
func workspaceItems(
	ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request,
	run func(ir workflow.IRNode, item workflow.Item) ([]workflow.Item, error),
) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	authored, _ := markedStringsAsExpressions(ir.Parameters).(map[string]any)
	output := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		resolved := ir
		parameters, err := expression.Resolve(authored, expressionContext(item, input, request, index))
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		resolved.Parameters = parameters
		produced, err := run(resolved, item)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		output = append(output, produced...)
	}
	return workflow.NodeOutput{output}, nil
}

// markedStringsAsExpressions returns a copy of an unresolved parameter tree in
// which every string starting with n8n's `=` marker is an expression marker.
func markedStringsAsExpressions(value any) any {
	if expression.IsExpression(value) {
		return value
	}
	switch typed := value.(type) {
	case string:
		if template, marked := strings.CutPrefix(typed, "="); marked && strings.Contains(template, "{{") {
			return map[string]any{"mode": "expression", "value": template}
		}
		return typed
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, nested := range typed {
			out[key] = markedStringsAsExpressions(nested)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, nested := range typed {
			out[index] = markedStringsAsExpressions(nested)
		}
		return out
	default:
		return value
	}
}

// googleService is one Google API a node calls, named for its errors.
type googleService struct {
	name           string // "Google Calendar"
	credentialType string
}

// call sends one request and decodes the answer into dest. A refusal is
// reported by the method that was called, Google's own message and, for the
// statuses an author can do something about, what to look at.
func (service googleService) call(
	ctx context.Context, google *GoogleClient, request engine.Request, ir workflow.IRNode,
	action, method, rawURL string, query url.Values, body any, dest any,
) error {
	contents, response, err := google.do(ctx, request, ir, service.credentialType, method, rawURL, query, body)
	if err != nil {
		if response != nil && response.StatusCode >= 400 {
			return service.refusal(ir, action, response.StatusCode, contents)
		}
		return err
	}
	if dest == nil || len(bytes.TrimSpace(contents)) == 0 {
		return nil
	}
	if err := json.Unmarshal(contents, dest); err != nil {
		return fmt.Errorf("node %q: %s answered %s with something that is not JSON: %w", ir.Name, service.name, action, err)
	}
	return nil
}

// GoogleAPIError is a refusal from a Google API, kept apart so a caller can
// tell a missing event from a broken credential.
type GoogleAPIError struct {
	Node    string
	Service string
	Action  string
	Status  int
	Message string
	Hint    string
}

func (failure *GoogleAPIError) Error() string {
	text := fmt.Sprintf("node %q: %s refused %s (%d)", failure.Node, failure.Service, failure.Action, failure.Status)
	if failure.Message != "" {
		text += ": " + failure.Message
	}
	if failure.Hint != "" {
		text += ". " + failure.Hint
	}
	return text
}

func (service googleService) refusal(ir workflow.IRNode, action string, status int, contents []byte) error {
	message, hint := googleRefusal(status, contents)
	return &GoogleAPIError{Node: ir.Name, Service: service.name, Action: action, Status: status, Message: message, Hint: hint}
}

// googleRefusal is what Google says of a call it refused, without the document
// around it, and for the statuses an author can do something about, what to
// look at.
func googleRefusal(status int, contents []byte) (message, hint string) {
	var document struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(contents, &document) == nil {
		message = strings.TrimRight(strings.TrimSpace(document.Error.Message), ".")
	}
	if message == "" {
		message = strings.TrimSpace(string(contents))
		if len(message) > 300 {
			message = message[:300] + "…"
		}
	}
	switch status {
	case 401:
		hint = "The credential's sign-in has expired or was revoked: open the credential and Connect again"
	case 403:
		hint = "The signed-in account may not do this, or the credential was connected without the scope it needs"
	case 404:
		hint = "Nothing with that ID exists, or the signed-in account cannot see it"
	case 409:
		hint = "Something with that ID already exists"
	case 410:
		hint = "It has been deleted"
	case 429:
		hint = "Google is rate-limiting this account; retry later or turn on Retry On Fail"
	}
	return message, hint
}

// checkGooglePathID refuses an ID that would not stay one path segment once
// escaped. url.PathEscape escapes a slash, so an ID cannot reach another
// path, but it leaves "." and ".." as they are, and Google resolves those
// segments: an event ID of ".." on Delete would address the calendar itself
// (DELETE /calendars/{id}/events/.. is DELETE /calendars/{id}). An ID that
// comes from an item is untrusted, so these are refused before any call.
func checkGooglePathID(what, id string) error {
	if id == "." || id == ".." {
		return fmt.Errorf("%q is not a %s", id, what)
	}
	return nil
}

// workflowLocation is the zone a date without an offset is read in: the one
// named, the workflow's own, or UTC.
func workflowLocation(named, workflowZone string) (*time.Location, string, error) {
	for _, candidate := range []string{named, workflowZone} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || strings.EqualFold(candidate, "DEFAULT") {
			continue
		}
		location, err := time.LoadLocation(candidate)
		if err != nil {
			return nil, "", fmt.Errorf("%q is not a time zone name such as Europe/Berlin", candidate)
		}
		return location, candidate, nil
	}
	return time.UTC, "UTC", nil
}

// googleDateLayouts are the date and time shapes a parameter may hold without
// an offset; they are read in the workflow's zone.
var googleDateLayouts = []string{
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
}

// parseGoogleTime reads a date and time parameter: RFC 3339 with an offset is
// taken as it is, one without an offset is a wall-clock time in location, and
// a number is milliseconds since the epoch, which is what an expression's
// timestamp gives.
func parseGoogleTime(raw any, location *time.Location) (time.Time, bool, error) {
	switch typed := raw.(type) {
	case nil:
		return time.Time{}, false, nil
	case time.Time:
		return typed, true, nil
	case float64:
		return time.UnixMilli(int64(typed)).In(location), true, nil
	case int64:
		return time.UnixMilli(typed).In(location), true, nil
	case int:
		return time.UnixMilli(int64(typed)).In(location), true, nil
	}
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return time.Time{}, false, nil
	}
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return parsed, true, nil
	}
	// A Luxon or JavaScript string with a space before the offset, or an
	// offset without a colon.
	for _, layout := range []string{"2006-01-02T15:04:05.999999999Z0700", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05Z0700"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed, true, nil
		}
	}
	for _, layout := range googleDateLayouts {
		if parsed, err := time.ParseInLocation(layout, text, location); err == nil {
			return parsed, true, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("%q is not a date and time; use ISO 8601, such as 2026-12-15T09:30:00", text)
}

// googleLimit is how many results a Get many returns at most: Limit, or fallback
// when it is empty. An expression that gives no number, or less than 1, is
// refused: read as the default, a limit of 0 gave fifty results.
func googleLimit(ir workflow.IRNode, fallback int) (int, error) {
	raw := ir.Parameters["limit"]
	if strings.TrimSpace(textValue(raw, "")) == "" {
		return fallback, nil
	}
	limit, isNumber := numberIn(raw)
	if !isNumber || limit < 1 {
		return 0, fmt.Errorf("node %q: Limit must be a number of at least 1, and it is %s; for every result turn on Return all",
			ir.Name, truncateUTF8(textValue(raw, ""), 40))
	}
	return int(min(limit, 1e9)), nil
}

// withoutALimitOfNothing leaves out a Limit below 1 that is typed into the node.
// It has always given the default, and a saved workflow keeps what it gives; one
// that an expression works out is for googleLimit to refuse.
func withoutALimitOfNothing(ir workflow.IRNode) workflow.IRNode {
	if limit, isNumber := numberIn(ir.Parameters["limit"]); isNumber && limit < 1 {
		ir.Parameters = maps.Clone(ir.Parameters)
		delete(ir.Parameters, "limit")
	}
	return ir
}

// boolParameter reads a boolean an export may store as text ("yes", "true").
func boolParameter(raw any, fallback bool) bool {
	switch typed := raw.(type) {
	case nil:
		return fallback
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true", "yes", "1":
			return true
		case "false", "no", "0":
			return false
		}
	case float64:
		return typed != 0
	}
	return fallback
}
