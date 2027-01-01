package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// datastoreRowVerbs are the verbs over a data table's rows, beside `datastore
// rows` itself, which lists them.
//
// They are the tenant's data rather than its schema, so they are ordinary
// verbs a scoped agent token with datastore:write may use, and only the one
// that removes rows asks for --yes. That one is ConsentOnly: the server lets
// the same token delete, so the CLI does too once the user has said so.
func datastoreRowVerbs() []Verb {
	return []Verb{
		{
			Path:      "datastore rows get",
			Example:   `kilasflow datastore rows get "$DATASTORE_ID" "$ROW_ID"`,
			Operation: "get-datastore-row",
			Summary:   "read one row by its id",
			Args:      []Arg{arg("datastore id"), arg("row id")},
			Run:       runDatastoreRowGet,
			Human:     printResponse,
		},
		{
			Path:      "datastore rows count",
			NotBlank:  []string{"where", "filter"},
			Example:   `kilasflow datastore rows count "$DATASTORE_ID" --where status=active`,
			Operation: "count-datastore-rows",
			Summary:   "count the rows that match, or every row without a condition (`--where`, `--filter`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerRowFilterFlags,
			Choices:   rowMatchChoices,
			Run:       runDatastoreRowsCount,
			Human:     printResponse,
		},
		{
			Path:      "datastore rows insert",
			NotBlank:  []string{"idempotency-key"},
			Example:   `kilasflow datastore rows insert "$DATASTORE_ID" --values '{"sku":"A-1","qty":3,"status":"active"}'`,
			Operation: "insert-datastore-row",
			Summary:   "write one row (`--values`, `--idempotency-key`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerRowInsertFlags,
			Run:       runDatastoreRowInsert,
			Human:     printResponse,
		},
		{
			Path:      "datastore rows update",
			NotBlank:  []string{"where", "filter", "if-updated-at"},
			Example:   `kilasflow datastore rows update "$DATASTORE_ID" --where sku=A-1 --values '{"qty":5}'`,
			Operation: "update-datastore-rows",
			Summary:   "set columns on every row that matches (`--where` or `--filter`, and `--values`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerRowUpdateFlags,
			Choices:   rowMatchChoices,
			Run:       runDatastoreRowsUpdate,
			Human:     printResponse,
		},
		{
			Path:      "datastore rows upsert",
			NotBlank:  []string{"where", "filter", "idempotency-key"},
			Example:   `kilasflow datastore rows upsert "$DATASTORE_ID" --where sku=B-2 --values '{"qty":1}'`,
			Operation: "upsert-datastore-row",
			Summary:   "update the rows that match, or insert one when none does (`--where` or `--filter`, and `--values`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerRowUpsertFlags,
			Choices:   rowMatchChoices,
			Run:       runDatastoreRowUpsert,
			Human:     printResponse,
		},
		{
			Path:      "datastore rows increment",
			NotBlank:  []string{"where", "filter"},
			Example:   `kilasflow datastore rows increment "$DATASTORE_ID" qty --where sku=A-1 --amount 2`,
			Operation: "increment-datastore-rows",
			Summary:   "add to a number column on every row that matches, without losing a concurrent write (`--where` or `--filter`, `--amount`)",
			Args:      []Arg{arg("datastore id"), arg("column name")},
			Flags:     registerRowIncrementFlags,
			Choices:   rowMatchChoices,
			Run:       runDatastoreRowsIncrement,
			Human:     printResponse,
		},
		{
			Path:        "datastore rows delete",
			NotBlank:    []string{"where", "filter", "if-updated-at"},
			Example:     `kilasflow datastore rows delete "$DATASTORE_ID" --where sku=A-1 --yes`,
			Operation:   "delete-datastore-rows",
			Summary:     "delete every row that matches (`--where` or `--filter`, guarded)",
			Args:        []Arg{arg("datastore id")},
			Flags:       registerRowDeleteFlags,
			Choices:     rowMatchChoices,
			Guarded:     true,
			ConsentOnly: true,
			Refusal:     "deletes the matching rows of a data table",
			Run:         runDatastoreRowsDelete,
			Human:       printResponse,
		},
		{
			Path:      "datastore rows import",
			NotBlank:  []string{"upsert-on", "timezone"},
			Example:   `kilasflow datastore rows import "$DATASTORE_ID" --file orders.csv`,
			Operation: "import-datastore-rows",
			Summary: "write a file of rows, all of them or none (`--file <path>|-`: CSV, a JSON array of rows, or one JSON row per line); " +
				"`--upsert-on` updates the rows it already holds",
			Args:          []Arg{arg("datastore id")},
			Flags:         registerRowImportFlags,
			Choices:       map[string]Choice{"format": choice("csv", "json", "ndjson")},
			DocumentArray: true,
			Run:           runDatastoreRowsImport,
			Human:         printResponse,
		},
		{
			Path:      "datastore rows import-status",
			Example:   `kilasflow datastore rows import-status "$DATASTORE_ID" "$IMPORT_ID"`,
			Operation: "get-datastore-import",
			Summary:   "read a background import's state, its counts and the rows it refused",
			Args:      []Arg{arg("datastore id"), arg("import job id")},
			Run:       runDatastoreImportStatus,
			Human:     printResponse,
		},
	}
}

// rowMatchChoices are the two ways several --where conditions join.
var rowMatchChoices = map[string]Choice{"match": choice("all", "any")}

// rowFilterFlags say which rows a verb acts on.
type rowFilterFlags struct {
	where  stringListFlag
	match  string
	filter string
}

func (f *rowFilterFlags) register(fs *flag.FlagSet) {
	fs.Var(&f.where, "where", "only rows whose column equals a value, as column=value (repeatable); the value is read as JSON when it is JSON, so quote a number a text column holds: code=\"123\"")
	fs.StringVar(&f.match, "match", "all", "whether a row must meet all of several where conditions or any of them")
	fs.StringVar(&f.filter, "filter", "", `a whole filter as JSON, for any other operator: {"type":"and","filters":[{"columnName":"qty","condition":"gt","value":3}]}`)
}

// rowCondition and rowFilter are the API's filter.
type rowCondition struct {
	ColumnName string `json:"columnName"`
	Condition  string `json:"condition"`
	Value      any    `json:"value"`
}

type rowFilter struct {
	Type    string         `json:"type"`
	Filters []rowCondition `json:"filters"`
}

// filterShape is as much of a whole filter as says whether it narrows anything.
type filterShape struct {
	Filters []json.RawMessage `json:"filters"`
	Groups  []filterShape     `json:"groups"`
}

// holdsCondition reports whether a filter names a condition at any depth. One
// that names none would be read as "every row".
func (s filterShape) holdsCondition() bool {
	return len(s.Filters) > 0 || slices.ContainsFunc(s.Groups, filterShape.holdsCondition)
}

// render is the filter to send, or nil when the caller gave none.
func (f *rowFilterFlags) render() (json.RawMessage, error) {
	whole := strings.TrimSpace(f.filter)
	if whole != "" && len(f.where) > 0 {
		return nil, usageError("--where and --filter both say which rows: pass one or the other")
	}
	if whole != "" {
		var shape filterShape
		if err := json.Unmarshal([]byte(whole), &shape); err != nil {
			return nil, usageError(`--filter is not a filter object, {"type":"and","filters":[…]}: %v`, err)
		}
		if !shape.holdsCondition() {
			return nil, usageError("--filter holds no condition: name at least one in filters or groups")
		}

		return json.RawMessage(whole), nil
	}
	if len(f.where) == 0 {
		return nil, nil
	}

	filter := rowFilter{Type: "and"}
	switch f.match {
	case "all", "":
	case "any":
		filter.Type = "or"
	default:
		return nil, usageError("--match wants all or any; got %q", f.match)
	}
	for _, raw := range f.where {
		column, text, found := strings.Cut(raw, "=")
		column = strings.TrimSpace(column)
		if !found || column == "" {
			return nil, usageError("--where wants column=value, got %q; any other operator goes in --filter", raw)
		}
		filter.Filters = append(filter.Filters, rowCondition{ColumnName: column, Condition: "eq", Value: whereValue(text)})
	}

	encoded, err := json.Marshal(filter)
	if err != nil {
		return nil, usageError("could not render the filter: %v", err)
	}

	return encoded, nil
}

// whereValue reads a --where value the way the API reads a filter's query
// value: JSON when it is JSON, and otherwise the text as it is. The JSON is
// kept as written, so a large integer keeps its digits.
func whereValue(text string) any {
	if json.Valid([]byte(text)) {
		return json.RawMessage(strings.TrimSpace(text))
	}

	return text
}

// required is the filter of a verb that changes the rows it matches. One is
// refused here when it is missing: the server refuses it too, and "every row"
// is never what leaving it out means.
func (f *rowFilterFlags) required() (json.RawMessage, error) {
	filter, err := f.render()
	if err != nil {
		return nil, err
	}
	if filter == nil {
		return nil, usageError("no condition: say which rows with --where column=value or --filter; " +
			"`kilasflow datastore clear` empties a table")
	}

	return filter, nil
}

// query adds the filter to a read's query, when there is one.
func (f *rowFilterFlags) query(query url.Values) (url.Values, error) {
	filter, err := f.render()
	if err != nil {
		return nil, err
	}
	if filter != nil {
		query.Set("filter", string(filter))
	}

	return query, nil
}

func registerRowFilterFlags(fs *flag.FlagSet) any {
	flags := &rowFilterFlags{}
	flags.register(fs)

	return flags
}

// rowListFlags are the listing's page, filter, order and columns.
type rowListFlags struct {
	pageFlags
	rowFilterFlags
	sort   stringListFlag
	fields stringListFlag
}

func registerRowListFlags(fs *flag.FlagSet) any {
	flags := &rowListFlags{}
	fs.IntVar(&flags.limit, "limit", 0, "maximum items to return (server default when 0)")
	fs.StringVar(&flags.cursor, "cursor", "", "opaque cursor from a previous page, valid only with the same filter and sort")
	flags.register(fs)
	fs.Var(&flags.sort, "sort", "order by a column, as column, column:asc or column:desc (repeatable, at most 5)")
	fs.Var(&flags.fields, "select", "return only this column beside id, createdAt and updatedAt (repeatable)")

	return flags
}

func (f *rowListFlags) request() (url.Values, error) {
	query, err := f.rowFilterFlags.query(f.pageFlags.query())
	if err != nil {
		return nil, err
	}
	for _, key := range f.sort {
		query.Add("sort", key)
	}
	for _, column := range f.fields {
		query.Add("select", column)
	}

	return query, nil
}

const rowValuesUsage = `the row's columns as a JSON object, {"column":value}; @<file> reads it from a file, - from stdin`

type rowInsertFlags struct {
	values string
	key    string
}

func registerRowInsertFlags(fs *flag.FlagSet) any {
	flags := &rowInsertFlags{}
	fs.StringVar(&flags.values, "values", "", rowValuesUsage)
	registerIdempotencyFlag(fs, &flags.key)

	return flags
}

type rowUpdateFlags struct {
	rowFilterFlags
	values      string
	ifUpdatedAt string
}

func registerRowUpdateFlags(fs *flag.FlagSet) any {
	flags := &rowUpdateFlags{}
	flags.register(fs)
	fs.StringVar(&flags.values, "values", "", rowValuesUsage)
	registerIfUpdatedAtFlag(fs, &flags.ifUpdatedAt)

	return flags
}

type rowUpsertFlags struct {
	rowFilterFlags
	values string
	key    string
}

func registerRowUpsertFlags(fs *flag.FlagSet) any {
	flags := &rowUpsertFlags{}
	flags.register(fs)
	fs.StringVar(&flags.values, "values", "", rowValuesUsage)
	registerIdempotencyFlag(fs, &flags.key)

	return flags
}

type rowIncrementFlags struct {
	rowFilterFlags
	amount float64
}

func registerRowIncrementFlags(fs *flag.FlagSet) any {
	flags := &rowIncrementFlags{}
	flags.register(fs)
	fs.Float64Var(&flags.amount, "amount", 1, "how much to add; a negative number subtracts")

	return flags
}

type rowDeleteFlags struct {
	rowFilterFlags
	ifUpdatedAt string
}

func registerRowDeleteFlags(fs *flag.FlagSet) any {
	flags := &rowDeleteFlags{}
	flags.register(fs)
	registerIfUpdatedAtFlag(fs, &flags.ifUpdatedAt)

	return flags
}

func registerIfUpdatedAtFlag(fs *flag.FlagSet, stamp *string) {
	fs.StringVar(stamp, "if-updated-at", "", "write only if the one matching row still has this updatedAt, exactly as a read returned it")
}

type rowImportFlags struct {
	file     string
	format   string
	upsertOn string
	timezone string
	async    bool
}

func registerRowImportFlags(fs *flag.FlagSet) any {
	flags := &rowImportFlags{}
	fs.StringVar(&flags.file, "file", "", "rows to import: a path, or - for stdin")
	fs.StringVar(&flags.format, "format", "", "what the file holds; the default is what its extension says, and json for stdin")
	fs.StringVar(&flags.upsertOn, "upsert-on", "", "a unique column of the table: a row updates the one holding the same value there, or is inserted")
	fs.StringVar(&flags.timezone, "timezone", "", "the time zone of a date without an offset, such as Asia/Jakarta; the default is UTC")
	fs.BoolVar(&flags.async, "async", false, "answer with an import job at once and write the rows in the background; required over 5 MiB")

	return flags
}

// rowsPath is a table's rows, or something under them.
func rowsPath(id string, rest ...string) string {
	return apiPathOf(append([]string{"datastores", id, "rows"}, rest...)...)
}

func runDatastoreRowGet(ctx *Context, args []string) error {
	id, rowID, err := requireTwoIDs(args, "datastore id", "row id")
	if err != nil {
		return err
	}

	return ctx.send(apiRequest{method: http.MethodGet, path: rowsPath(id, rowID)}, rowID)
}

// runDatastoreRowsCount counts rows. --quiet prints the number.
func runDatastoreRowsCount(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowFilterFlags](ctx)
	if err != nil {
		return err
	}
	query, err := flags.query(url.Values{})
	if err != nil {
		return err
	}
	if err := ctx.send(apiRequest{method: http.MethodGet, path: rowsPath(id, "count"), query: query}, id); err != nil {
		return err
	}
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		var counted struct {
			Count *int64 `json:"count"`
		}
		if json.Unmarshal(raw, &counted) == nil && counted.Count != nil {
			ctx.Primary = strconv.FormatInt(*counted.Count, 10)
		}
	}

	return nil
}

func runDatastoreRowInsert(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowInsertFlags](ctx)
	if err != nil {
		return err
	}
	values, err := ctx.jsonObjectFlag("values", flags.values)
	if err != nil {
		return err
	}

	return ctx.writeRows(apiRequest{method: http.MethodPost, path: rowsPath(id), header: idempotencyHeader(flags.key)},
		map[string]any{"values": values})
}

func runDatastoreRowsUpdate(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowUpdateFlags](ctx)
	if err != nil {
		return err
	}
	filter, err := flags.required()
	if err != nil {
		return err
	}
	values, err := ctx.jsonObjectFlag("values", flags.values)
	if err != nil {
		return err
	}

	return ctx.writeRows(apiRequest{method: http.MethodPut, path: rowsPath(id)},
		withStamp(map[string]any{"filter": filter, "values": values}, flags.ifUpdatedAt))
}

func runDatastoreRowUpsert(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowUpsertFlags](ctx)
	if err != nil {
		return err
	}
	filter, err := flags.required()
	if err != nil {
		return err
	}
	values, err := ctx.jsonObjectFlag("values", flags.values)
	if err != nil {
		return err
	}

	return ctx.writeRows(apiRequest{method: http.MethodPost, path: rowsPath(id, "upsert"), header: idempotencyHeader(flags.key)},
		map[string]any{"filter": filter, "values": values})
}

func runDatastoreRowsIncrement(ctx *Context, args []string) error {
	id, column, err := requireTwoIDs(args, "datastore id", "column name")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowIncrementFlags](ctx)
	if err != nil {
		return err
	}
	filter, err := flags.required()
	if err != nil {
		return err
	}

	return ctx.writeRows(apiRequest{method: http.MethodPost, path: rowsPath(id, "increment")},
		map[string]any{"filter": filter, "column": column, "amount": flags.amount})
}

func runDatastoreRowsDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowDeleteFlags](ctx)
	if err != nil {
		return err
	}
	filter, err := flags.required()
	if err != nil {
		return err
	}

	return ctx.writeRows(apiRequest{method: http.MethodDelete, path: rowsPath(id)},
		withStamp(map[string]any{"filter": filter}, flags.ifUpdatedAt))
}

// withStamp adds the updatedAt a conditional write is held to.
func withStamp(body map[string]any, stamp string) map[string]any {
	if stamp = strings.TrimSpace(stamp); stamp != "" {
		body["ifUpdatedAt"] = stamp
	}

	return body
}

// writeRows sends one row write. --quiet prints the ids of the rows it wrote,
// one per line, which are numbers in every answer that carries rows.
func (ctx *Context) writeRows(request apiRequest, body map[string]any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return usageError("could not render the request: %v", err)
	}
	request.body = encoded
	if err := ctx.send(request, ""); err != nil {
		return err
	}
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		ctx.Primary = strings.Join(writtenRowIDs(raw), "\n")
	}

	return nil
}

// writtenRowIDs reads the ids out of a write's answer: the row itself for an
// insert, and a list under rows for the others.
func writtenRowIDs(raw []byte) []string {
	type row struct {
		ID json.Number `json:"id"`
	}
	var answer struct {
		row
		Rows []row `json:"rows"`
	}
	if json.Unmarshal(raw, &answer) != nil {
		return nil
	}
	if answer.ID != "" {
		return []string{answer.ID.String()}
	}
	ids := make([]string, 0, len(answer.Rows))
	for _, written := range answer.Rows {
		if written.ID != "" {
			ids = append(ids, written.ID.String())
		}
	}

	return ids
}

// rowImportTypes are the media types the import operation reads, by --format.
var rowImportTypes = map[string]string{
	"csv":    "text/csv",
	"json":   "application/json",
	"ndjson": "application/x-ndjson",
}

// rowImportExtensions are the formats a file name says.
var rowImportExtensions = map[string]string{".csv": "csv", ".json": "json", ".ndjson": "ndjson", ".jsonl": "ndjson"}

// contentType is the media type of the file to send.
func (f *rowImportFlags) contentType() (string, error) {
	format := strings.ToLower(strings.TrimSpace(f.format))
	if format == "" {
		if strings.TrimSpace(f.file) == "-" {
			format = "json"
		} else {
			format = rowImportExtensions[strings.ToLower(filepath.Ext(f.file))]
		}
		if format == "" {
			return "", usageError("cannot tell what %s holds from its name: pass --format csv, json or ndjson", f.file)
		}
	}
	media, known := rowImportTypes[format]
	if !known {
		return "", usageError("--format wants csv, json or ndjson; got %q", f.format)
	}

	return media, nil
}

// runDatastoreRowsImport sends a file of rows as it is. The server checks every
// record before it writes any, so the bytes are not parsed here first.
func runDatastoreRowsImport(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}
	flags, err := verbFlags[rowImportFlags](ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(flags.file) == "" {
		return usageError("no rows: pass --file <path>, or --file - to read them from stdin")
	}
	media, err := flags.contentType()
	if err != nil {
		return err
	}

	var rows []byte
	if strings.TrimSpace(flags.file) == "-" {
		rows, err = io.ReadAll(ctx.Env.Stdin)
	} else {
		rows, err = ctx.Env.localFS().ReadFile(flags.file)
	}
	if err != nil {
		return usageError("could not read the rows from %s: %v", flags.file, err)
	}
	if len(bytes.TrimSpace(rows)) == 0 {
		return usageError("%s is empty: there is no row to import", flags.file)
	}

	query := url.Values{}
	if column := strings.TrimSpace(flags.upsertOn); column != "" {
		query.Set("upsertOn", column)
	}
	if zone := strings.TrimSpace(flags.timezone); zone != "" {
		query.Set("timezone", zone)
	}
	if flags.async {
		query.Set("async", "true")
	}

	return ctx.send(apiRequest{
		method: http.MethodPost, path: rowsPath(id, "import"), query: query,
		header: http.Header{"Content-Type": []string{media}}, body: rows,
	}, "")
}

func runDatastoreImportStatus(ctx *Context, args []string) error {
	id, jobID, err := requireTwoIDs(args, "datastore id", "import job id")
	if err != nil {
		return err
	}
	if err := ctx.send(apiRequest{method: http.MethodGet, path: rowsPath(id, "import", jobID)}, jobID); err != nil {
		return err
	}
	// The state is what a poll branches on, so it is what --quiet prints.
	if raw, ok := ctx.Data.(json.RawMessage); ok {
		if state := fieldValue(raw, "state"); state != "" {
			ctx.Primary = state
		}
	}

	return nil
}
