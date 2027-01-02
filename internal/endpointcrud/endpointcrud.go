// Package endpointcrud writes the workflow that serves a data table as a REST
// resource: list, read, create, update and delete, each an API Endpoint node
// wired to the Data table node and answered by a Respond node.
//
// It writes a draft and nothing else. The workflow is created, activated and
// published through the same routes as any other, so every check a workflow
// meets (embed confinement, quotas, the publish history) applies to it, and a
// generated API is an ordinary workflow its author can open and change.
//
// Each operation is built only from nodes that exist for their own sake, so
// the shape below is also documentation of how to write such an API by hand:
//
//	GET    /<resource>        Data table get, id > after, ordered by id, at most limit rows
//	GET    /<resource>/:id    Data table if-exists, 200 with the row or 404
//	POST   /<resource>        Set (body) -> insert, 201 with the row, 409 on a unique clash
//	PATCH  /<resource>/:id    if-exists -> Set (body) -> update, 200, 404 or 409
//	DELETE /<resource>/:id    if-exists -> delete, 204 or 404
//
// Requests are validated before the workflow runs: the body schema is derived
// from the table's columns and refuses unknown fields, so a caller cannot write
// a system column, and the path and query parameters are integers in range.
package endpointcrud

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Operations a generated API can serve, in the order they are laid out.
const (
	OperationList   = "list"
	OperationGet    = "get"
	OperationCreate = "create"
	OperationUpdate = "update"
	OperationDelete = "delete"
)

// AllOperations is every operation, the default.
var AllOperations = []string{OperationList, OperationGet, OperationCreate, OperationUpdate, OperationDelete}

// Authentication modes a generated API may start with. Any other mode needs a
// credential chosen in the editor, so it is set there rather than here.
const (
	AuthAPIKey = "apiKey"
	AuthNone   = "none"
)

// DefaultPageSize and MaxPageSize bound one list request.
const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// ErrInvalid marks options the generator refuses.
var ErrInvalid = errors.New("invalid endpoint options")

// Options choose what the generated API looks like.
type Options struct {
	// Resource is the path segment the API is served under, such as
	// "products". Empty derives it from the table's name.
	Resource string
	// Version is the endpoint version, "v1" when empty.
	Version string
	// Authentication is AuthAPIKey (the default) or AuthNone.
	Authentication string
	// Operations is a subset of AllOperations; empty is all of them.
	Operations []string
}

var resourcePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// Resource derives a path segment from a table's name: lower case, runs of
// anything but letters and digits made one hyphen. A name with no usable
// character gives "rows".
func Resource(tableName string) string {
	var builder strings.Builder
	hyphen := false
	for _, r := range tableName {
		// Only A-Z are lowered: a full Unicode lowering can turn one letter
		// into two (İ), which the dialog's own copy of this rule would not.
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if hyphen && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			hyphen = false
			builder.WriteRune(r)
		default:
			hyphen = true
		}
		if builder.Len() >= 40 {
			break
		}
	}
	resource := strings.Trim(builder.String(), "-")
	for resource != "" && (resource[0] < 'a' || resource[0] > 'z') {
		resource = resource[1:]
	}
	if len(resource) > 40 {
		resource = strings.Trim(resource[:40], "-")
	}
	if resource == "" {
		return "rows"
	}
	return resource
}

// Build writes the draft for table.
func Build(table datastore.Datastore, options Options) (workflow.Document, error) {
	plan, err := normalise(table, options)
	if err != nil {
		return workflow.Document{}, err
	}
	builder := &builder{plan: plan}
	for index, operation := range plan.operations {
		if index > 0 {
			builder.nextBranch()
		}
		builder.on(0)
		switch operation {
		case OperationList:
			builder.list()
		case OperationGet:
			builder.get()
		case OperationCreate:
			builder.create()
		case OperationUpdate:
			builder.update()
		case OperationDelete:
			builder.remove()
		}
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          fmt.Sprintf("%s API", table.Name),
		Nodes:         builder.nodes,
		Connections:   builder.connections,
		Settings:      map[string]any{},
	}, nil
}

type plan struct {
	table          datastore.Datastore
	resource       string
	version        string
	authentication string
	operations     []string
}

func normalise(table datastore.Datastore, options Options) (plan, error) {
	if strings.TrimSpace(table.ID) == "" {
		return plan{}, fmt.Errorf("%w: the data table has no id", ErrInvalid)
	}
	resource := strings.TrimSpace(options.Resource)
	if resource == "" {
		resource = Resource(table.Name)
	}
	if !resourcePattern.MatchString(resource) {
		return plan{}, fmt.Errorf("%w: the resource must be 1 to 40 lower-case letters, digits or hyphens, starting with a letter", ErrInvalid)
	}
	version := strings.TrimSpace(options.Version)
	if version == "" {
		version = apiroute.DefaultVersion
	}
	if _, err := apiroute.Parse(version, "/"+resource+"/:id"); err != nil {
		return plan{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	authentication := options.Authentication
	switch authentication {
	case "":
		authentication = AuthAPIKey
	case AuthAPIKey, AuthNone:
	default:
		return plan{}, fmt.Errorf("%w: authentication must be %q or %q; choose another mode in the editor", ErrInvalid, AuthAPIKey, AuthNone)
	}
	wanted := map[string]bool{}
	for _, operation := range options.Operations {
		operation = strings.TrimSpace(operation)
		if !isOperation(operation) {
			return plan{}, fmt.Errorf("%w: %q is not one of list, get, create, update or delete", ErrInvalid, operation)
		}
		wanted[operation] = true
	}
	operations := make([]string, 0, len(AllOperations))
	for _, operation := range AllOperations {
		if len(wanted) == 0 || wanted[operation] {
			operations = append(operations, operation)
		}
	}
	return plan{table: table, resource: resource, version: version, authentication: authentication, operations: operations}, nil
}

func isOperation(name string) bool {
	for _, operation := range AllOperations {
		if name == operation {
			return true
		}
	}
	return false
}

type builder struct {
	plan plan
	// top is where the branch being written starts, and lane the line of it the
	// next node goes on: the second way out of a step goes under the first, not
	// on top of it.
	top, lane, lanes int
	nodes            []workflow.Node
	connections      []workflow.Connection
}

// Node types the draft uses.
const (
	endpointType  = "kilasflow.apiEndpoint"
	datastoreType = "kilasflow.datastore"
	setType       = "kilasflow.set"
	respondType   = "kilasflow.respondToWebhook"
	ifType        = "kilasflow.if"
)

// Steps stand a wire apart, and far enough from the line under them for a
// name of two lines and a note.
const (
	columnWidth = 280
	laneHeight  = 160
	branchGap   = 60
)

// on puts the nodes that follow on a line of their own.
func (b *builder) on(lane int) {
	b.lane = lane
	b.lanes = max(b.lanes, lane+1)
}

// nextBranch starts the next operation under everything the last one drew.
func (b *builder) nextBranch() {
	b.top += b.lanes*laneHeight + branchGap
	b.lanes = 0
	b.on(0)
}

func (b *builder) add(id, name, kind string, column int, parameters, settings map[string]any) string {
	b.nodes = append(b.nodes, workflow.Node{
		ID:          id,
		Name:        name,
		Type:        kind,
		TypeVersion: workflow.V(1),
		Position:    workflow.Position{X: float64(column * columnWidth), Y: float64(b.top + b.lane*laneHeight)},
		Parameters:  parameters,
		Settings:    settings,
	})
	return id
}

func (b *builder) connect(source, port, target string) {
	b.connections = append(b.connections, workflow.Connection{
		ID:     fmt.Sprintf("c%d", len(b.connections)+1),
		Kind:   workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: source, Port: port},
		Target: workflow.Endpoint{NodeID: target, Port: "main"},
	})
}

// endpoint adds the API Endpoint node. Its name is what later nodes reach it
// by, so it is the one name in a branch that an expression spells out.
func (b *builder) endpoint(id, name, method, path, summary string, options map[string]any) string {
	return b.add(id, name, endpointType, 0, map[string]any{
		"method":         method,
		"version":        b.plan.version,
		"path":           path,
		"summary":        summary,
		"responseMode":   "responseNode",
		"authentication": b.plan.authentication,
		"options":        options,
	}, nil)
}

func (b *builder) rows(id, name string, column int, operation string, parameters, settings map[string]any) string {
	values := map[string]any{
		"resource":    "row",
		"operation":   operation,
		"dataTableId": map[string]any{"__rl": true, "mode": "id", "value": b.plan.table.ID},
	}
	for key, value := range parameters {
		values[key] = value
	}
	return b.add(id, name, datastoreType, column, values, settings)
}

func (b *builder) respond(id, name string, column, status int, parameters map[string]any) string {
	values := map[string]any{"responseCode": status}
	for key, value := range parameters {
		values[key] = value
	}
	return b.add(id, name, respondType, column, values, nil)
}

func expression(value string) map[string]any {
	return map[string]any{"mode": "expression", "value": value}
}

func byID(value string) map[string]any {
	return map[string]any{
		"filters": map[string]any{"conditions": []any{
			map[string]any{"keyName": "id", "condition": "eq", "keyValue": expression(value)},
		}},
		"match": "all",
	}
}

func merge(maps ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, values := range maps {
		for key, value := range values {
			out[key] = value
		}
	}
	return out
}

// problem answers with an RFC 9457 problem document. detail is an expression
// body; it never carries table or column names, which are the workspace's
// own and need not be told to every caller.
func problem(status int, title, detail string) map[string]any {
	return map[string]any{
		"respondWith": "json",
		"responseBodyJSON": expression(fmt.Sprintf(
			`{{ JSON.stringify({ type: "about:blank", title: %q, status: %d, detail: %s }) }}`, title, status, detail)),
		"responseHeaders": map[string]any{"Content-Type": "application/problem+json"},
	}
}

func jsonAnswer(body string) map[string]any {
	return map[string]any{
		"respondWith":      "json",
		"responseBodyJSON": expression(body),
		"responseHeaders":  map[string]any{"Content-Type": "application/json"},
	}
}

var firstItem = map[string]any{"respondWith": "firstIncomingItem"}

// notFound reads the id from the endpoint itself, so it can answer from any
// branch, including one whose item is not the request.
func notFound(endpoint string) map[string]any {
	return problem(404, "Not Found", fmt.Sprintf(`"No row has id " + $(%q).first().json.params.id + "."`, endpoint))
}

// conflict answers a write the table refused: a value a unique column
// already holds, or one its column cannot store. The engine's own message
// names the node and column, so the caller gets a fixed sentence instead.
func conflict() map[string]any {
	return problem(409, "Conflict",
		`"The row was not written: another row already holds one of these values in a unique column, or a value does not fit its column."`)
}

func (b *builder) collection() string { return "/" + b.plan.resource }
func (b *builder) member() string     { return "/" + b.plan.resource + "/:id" }

func (b *builder) idSchema() string {
	return mustJSON(map[string]any{
		"type":       "object",
		"required":   []string{"id"},
		"properties": map[string]any{"id": map[string]any{"type": "integer", "minimum": 1, "description": "The row's id"}},
	})
}

// bodySchema describes a row as a caller writes it: every user column a row
// write may set, nothing else. A PATCH must name at least one. A required
// column follows the engine's rule (checkRequired): it is never null, and a
// create must name it unless it has a default. A file column is left out: its
// cell is written by uploading to it, and the engine refuses a row write that
// names it, so the endpoint answers such a field 400 rather than running a
// write that cannot succeed.
func (b *builder) bodySchema(partial bool) string {
	properties := map[string]any{}
	required := []string{}
	for _, column := range b.plan.table.Columns {
		if column.Type == datastore.ColumnFile {
			continue
		}
		schema := columnSchema(column)
		if column.Required {
			schema = notNull(schema)
			if !partial && column.Default == nil {
				required = append(required, column.Name)
			}
		}
		properties[column.Name] = schema
	}
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	if partial {
		schema["minProperties"] = 1
	}
	return mustJSON(schema)
}

// notNull narrows a column's schema so null is refused: null leaves a cell
// empty, which a required column may never be. A column with no type of its
// own (JSON, or a type this generator does not know) takes every JSON type
// but null.
func notNull(schema map[string]any) map[string]any {
	types, typed := schema["type"].([]string)
	if !typed {
		schema["type"] = []string{"string", "number", "boolean", "object", "array"}
		return schema
	}
	kept := make([]string, 0, len(types))
	for _, kind := range types {
		if kind != "null" {
			kept = append(kept, kind)
		}
	}
	schema["type"] = kept
	if allowed, ok := schema["enum"].([]any); ok {
		values := make([]any, 0, len(allowed))
		for _, value := range allowed {
			if value != nil {
				values = append(values, value)
			}
		}
		schema["enum"] = values
	}
	return schema
}

// columnSchema is what the data table takes for one column, so a value it
// would refuse is a 400 naming the field before the workflow runs, never a
// 409 from the write. Every column stays nullable: null empties the cell.
func columnSchema(column datastore.ColumnDef) map[string]any {
	switch column.Type {
	case datastore.ColumnString:
		return map[string]any{"type": []string{"string", "null"}}
	case datastore.ColumnNumber:
		return map[string]any{"type": []string{"number", "null"}}
	case datastore.ColumnInteger:
		// apischema's integer is the table's: a whole JSON number (2.0 is 2)
		// within +/-(2^53-1), the range a JSON reader keeps exactly.
		return map[string]any{"type": []string{"integer", "null"}}
	case datastore.ColumnDecimal:
		// The table keeps a decimal as exact text and reads it back as a
		// string; it also takes a JSON number, at its shortest spelling.
		return map[string]any{"type": []string{"string", "number", "null"}, "pattern": decimalPattern,
			"description": `An exact decimal, read back as a string such as "12.5"; send a string to keep every digit`}
	case datastore.ColumnBoolean:
		return map[string]any{"type": []string{"boolean", "null"}}
	case datastore.ColumnDate:
		return map[string]any{"type": []string{"string", "null"}, "pattern": datePattern,
			"description": "A date, as 2026-12-31 or an ISO 8601 date-time"}
	case datastore.ColumnDateOnly:
		return map[string]any{"type": []string{"string", "null"}, "format": "date",
			"description": "A calendar day, as 2026-12-31, with no time"}
	case datastore.ColumnOptions:
		allowed := make([]any, 0, len(column.Options)+1)
		for _, option := range column.Options {
			allowed = append(allowed, option)
		}
		return map[string]any{"type": []string{"string", "null"}, "enum": append(allowed, nil)}
	case datastore.ColumnJSON:
		// Any JSON value is stored as it is sent; null empties the cell.
		return map[string]any{"description": "Any JSON value"}
	case datastore.ColumnReference:
		return map[string]any{"type": []string{"integer", "null"}, "minimum": 1,
			"description": "The id of a row in the referenced data table"}
	default:
		// A type this generator does not know yet: the table decides, and a
		// value it refuses is answered 409.
		return map[string]any{}
	}
}

// datePattern is the shape of every layout the data table parses a date
// from, so a value that cannot be a date is a 400 before the workflow runs.
const datePattern = `^[0-9]{4}-[0-9]{2}-[0-9]{2}([T ][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})?)?$`

// decimalPattern is the text the data table reads a decimal from: a sign,
// digits with an optional point, an optional exponent, and at least one
// digit. The table also bounds the digits; a value past that is a 409.
const decimalPattern = `^\s*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]{1,4})?\s*$`

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// takeBody replaces the request with its body, so the Data table node's
// automatic mapping sees the columns the caller sent and nothing else: a
// column the caller left out is left alone rather than set empty.
func (b *builder) takeBody(id, name string, column int, from string) string {
	source := "$json.body"
	if from != "" {
		source = fmt.Sprintf(`$(%q).first().json.body`, from)
	}
	return b.add(id, name, setType, column, map[string]any{
		"mode":       "raw",
		"jsonOutput": expression("{{ JSON.stringify(" + source + ") }}"),
		"include":    "none",
	}, nil)
}

func (b *builder) list() {
	name := "List " + b.plan.resource
	query := mustJSON(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxPageSize,
				"description": fmt.Sprintf("Rows to return, %d when left out", DefaultPageSize)},
			"after": map[string]any{"type": "integer", "minimum": 0,
				"description": "Return rows after this id; pass the previous page's next"},
		},
	})
	trigger := b.endpoint("list", name, "GET", b.collection(), "List "+b.plan.resource, map[string]any{"querySchema": query})
	// One row more than the page is read, so next is set only when another
	// page has rows: a last page that is exactly full ends the list.
	limit := fmt.Sprintf("($json.query.limit ?? %d)", DefaultPageSize)
	read := b.rows("list_rows", "Read a page of "+b.plan.resource, 1, "get", map[string]any{
		"filters": map[string]any{"conditions": []any{
			map[string]any{"keyName": "id", "condition": "gt", "keyValue": expression("{{ $json.query.after ?? 0 }}")},
		}},
		"match":            "all",
		"orderBy":          map[string]any{"values": []any{map[string]any{"keyName": "id", "direction": "asc"}}},
		"returnAll":        false,
		"limitPerInputRow": expression("{{ " + limit + " + 1 }}"),
	}, map[string]any{"alwaysOutputData": true})
	// Always Output Data turns an empty page into one empty item, so the
	// Respond node runs and answers []; the filter drops that item.
	rows := "$input.all().filter(i => i.json.id !== undefined)"
	pageLimit := fmt.Sprintf("($(%q).first().json.query.limit ?? %d)", name, DefaultPageSize)
	answer := b.respond("list_respond", "Respond with the page", 2, 200, jsonAnswer(
		"{{ JSON.stringify({ items: "+rows+".slice(0, "+pageLimit+").map(i => i.json), next: "+rows+".length > "+pageLimit+
			" ? "+rows+"["+pageLimit+" - 1].json.id : null }) }}"))
	b.connect(trigger, "main", read)
	b.connect(read, "main", answer)
}

func (b *builder) get() {
	trigger := b.endpoint("get", "Get one of "+b.plan.resource, "GET", b.member(), "Get one row by id",
		map[string]any{"paramsSchema": b.idSchema()})
	exists := b.rows("get_row", "Find the row", 1, "ifExists", byID("{{ $json.params.id }}"), nil)
	found := b.respond("get_respond", "Respond with the row", 2, 200, firstItem)
	b.on(1)
	missing := b.respond("get_missing", "Respond not found", 2, 404, notFound("Get one of "+b.plan.resource))
	b.connect(trigger, "main", exists)
	b.connect(exists, "true", found)
	b.connect(exists, "false", missing)
}

func (b *builder) create() {
	trigger := b.endpoint("create", "Create in "+b.plan.resource, "POST", b.collection(), "Create a row",
		map[string]any{"bodySchema": b.bodySchema(false)})
	body := b.takeBody("create_body", "Take the new row", 1, "")
	insert := b.rows("create_row", "Insert the row", 2, "insert",
		map[string]any{"columns": map[string]any{"mappingMode": "autoMapInputData"}},
		map[string]any{"onError": workflow.OnErrorContinueBranch})
	created := b.respond("create_respond", "Respond created", 3, 201, firstItem)
	b.on(1)
	refused := b.respond("create_conflict", "Respond not created", 3, 409, conflict())
	b.connect(trigger, "main", body)
	b.connect(body, "main", insert)
	b.connect(insert, "main", created)
	b.connect(insert, "error", refused)
}

func (b *builder) update() {
	name := "Update in " + b.plan.resource
	trigger := b.endpoint("update", name, "PATCH", b.member(), "Change some of a row's columns",
		map[string]any{"paramsSchema": b.idSchema(), "bodySchema": b.bodySchema(true)})
	exists := b.rows("update_exists", "Find the row to change", 1, "ifExists", byID("{{ $json.params.id }}"), nil)
	body := b.takeBody("update_body", "Take the changes", 2, name)
	change := b.rows("update_row", "Update the row", 3, "update", merge(
		byID(fmt.Sprintf("{{ $(%q).first().json.params.id }}", name)),
		map[string]any{"columns": map[string]any{"mappingMode": "autoMapInputData"}},
	), map[string]any{"onError": workflow.OnErrorContinueRegular, "alwaysOutputData": true})
	// One path out of the update, read in order: the changed row has an id; a
	// refused write is an item with only an error; and when the row was
	// deleted between finding and changing it, the update changes nothing and
	// Always Output Data gives one empty item, which is a 404. An error port
	// would not do: Always Output Data also fills the main output when every
	// item went to the error port, and the 404 would answer first.
	changedRow := b.add("update_changed", "Was the row changed", ifType, 4, map[string]any{
		"conditions": []any{map[string]any{"field": "id", "operator": "exists"}},
	}, nil)
	changed := b.respond("update_respond", "Respond with the changed row", 5, 200, firstItem)
	b.on(1)
	refusedWrite := b.add("update_refused", "Was the change refused", ifType, 5, map[string]any{
		"conditions": []any{map[string]any{"field": "error", "operator": "exists"}},
	}, nil)
	refused := b.respond("update_conflict", "Respond not changed", 6, 409, conflict())
	missing := b.respond("update_missing", "Respond nothing to change", 2, 404, notFound(name))
	b.on(2)
	gone := b.respond("update_gone", "Respond row gone", 6, 404, notFound(name))
	b.connect(trigger, "main", exists)
	b.connect(exists, "true", body)
	b.connect(exists, "false", missing)
	b.connect(body, "main", change)
	b.connect(change, "main", changedRow)
	b.connect(changedRow, "true", changed)
	b.connect(changedRow, "false", refusedWrite)
	b.connect(refusedWrite, "true", refused)
	b.connect(refusedWrite, "false", gone)
}

func (b *builder) remove() {
	trigger := b.endpoint("delete", "Delete from "+b.plan.resource, "DELETE", b.member(), "Delete a row",
		map[string]any{"paramsSchema": b.idSchema()})
	exists := b.rows("delete_exists", "Find the row to delete", 1, "ifExists", byID("{{ $json.params.id }}"), nil)
	// Delete hands on what it removed; Always Output Data keeps the branch
	// going to the 204 even when a concurrent delete got there first.
	drop := b.rows("delete_row", "Delete the row", 2, "delete", byID("{{ $json.id }}"),
		map[string]any{"alwaysOutputData": true})
	done := b.respond("delete_respond", "Respond deleted", 3, 204, map[string]any{"respondWith": "noData"})
	b.on(1)
	missing := b.respond("delete_missing", "Respond nothing to delete", 2, 404, notFound("Delete from "+b.plan.resource))
	b.connect(trigger, "main", exists)
	b.connect(exists, "true", drop)
	b.connect(exists, "false", missing)
	b.connect(drop, "main", done)
}
