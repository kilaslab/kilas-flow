package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// datastoreVerbs are the datastore verbs: the read surface with the CSV export,
// and the guarded schema verbs.
//
// `datastore export` is one of the two documented exceptions to "always one
// envelope": its body is RFC 4180 CSV, and a CSV wrapped in JSON is a CSV the
// caller has to parse twice. It is also the reason the export takes `--out` —
// with a path the verb writes the bytes and reports where they went, and
// without one it streams them, which is what `> rows.csv` wants.
//
// create, rename, delete, clear and the three column operations are guarded:
// they are the schema half of the surface, and a data table is what every
// workflow in the tenant reads and writes. `datastore create` takes the name as
// its argument rather than a document, because the API's own description of the
// operation is that columns are added afterwards — through `datastore columns
// add`, which is where a column's type is named.
//
// The verbs over the rows themselves are datastoreRowVerbs: they are the
// tenant's data rather than its schema, so most of them are not guarded.
func datastoreVerbs() []Verb {
	return []Verb{
		{
			Path:      "datastore list",
			Example:   `kilasflow datastore list`,
			Operation: "list-datastores",
			Summary:   "list datastores (`--limit`, `--cursor`)",
			Flags:     registerPageFlags,
			Run:       runDatastoreList,
			Human:     humanResourceList("id", "name"),
		},
		{
			Path:      "datastore get",
			Example:   `kilasflow datastore get "$DATASTORE_ID"`,
			Operation: "get-datastore",
			Summary:   "read one datastore and its columns",
			Args:      []Arg{arg("datastore id")},
			Run:       runDatastoreGet,
			Human:     humanDatastoreResource,
		},
		{
			Path:      "datastore rows",
			NotBlank:  []string{"where", "filter"},
			Example:   `kilasflow datastore rows "$DATASTORE_ID" --limit 50`,
			Operation: "list-datastore-rows",
			Summary:   "read one page of a datastore's rows (`--limit`, `--cursor`, `--where`, `--filter`, `--sort`, `--select`)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerRowListFlags,
			Choices:   rowMatchChoices,
			Run:       runDatastoreRows,
			Human:     humanDatastoreRows,
		},
		{
			Path:      "datastore export",
			Example:   `kilasflow datastore export "$DATASTORE_ID" > rows.csv`,
			Operation: "export-datastore-rows",
			Summary:   "export a datastore's rows as CSV (`--out <path>` writes a file, the default streams to stdout; `--system-columns` adds id, createdAt and updatedAt)",
			Args:      []Arg{arg("datastore id")},
			Flags:     registerDatastoreExportFlags,
			Run:       runDatastoreExport,
			Human:     humanDatastoreExport,
		},
		{
			Path:      "datastore create",
			Example:   `kilasflow datastore create orders --yes --quiet`,
			Operation: "create-datastore",
			Summary:   "create a data table (`--columns` for its columns, which can also be added afterwards) (guarded)",
			Args:      []Arg{arg("datastore name")},
			NotBlank:  []string{"columns"},
			Flags:     registerDatastoreCreateFlags,
			Guarded:   true,
			Refusal:   "creates a new data table",
			Run:       runDatastoreCreate,
			Human:     humanDatastoreResource,
		},
		{
			Path:      "datastore rename",
			Example:   `kilasflow datastore rename "$DATASTORE_ID" orders-2026 --yes`,
			Operation: "rename-datastore",
			Summary:   "rename a data table (`<datastoreId> <newName>`, guarded)",
			Args:      []Arg{arg("datastore id"), arg("new name")},
			Guarded:   true,
			Refusal:   "renames a data table",
			Run:       runDatastoreRename,
			Human:     humanDatastoreResource,
		},
		{
			Path:      "datastore delete",
			Example:   `kilasflow datastore delete "$DATASTORE_ID" --yes`,
			Operation: "delete-datastore",
			Summary:   "delete a data table and every row it holds (guarded)",
			Args:      []Arg{arg("datastore id")},
			Guarded:   true,
			Refusal:   "destroys a data table and every row it holds",
			Run:       runDatastoreDelete,
			Human:     humanDeletion,
		},
		{
			Path:      "datastore clear",
			Example:   `kilasflow datastore clear "$DATASTORE_ID" --yes`,
			Operation: "clear-datastore",
			Summary:   "delete every row of a data table, keeping its schema (guarded)",
			Args:      []Arg{arg("datastore id")},
			Guarded:   true,
			Refusal:   "deletes every row of a data table",
			Run:       runDatastoreClear,
			Human:     humanDatastoreClear,
		},
		{
			Path:      "datastore columns add",
			Example:   `kilasflow datastore columns add "$DATASTORE_ID" note --type string --yes`,
			Operation: "add-datastore-column",
			Summary:   "append one column to a data table (`<datastoreId> <name> --type <type>`; `--unique`, `--required`, `--default`, `--option`, `--references` and `--accept` describe it, guarded)",
			Args:      []Arg{arg("datastore id"), arg("column name")},
			Guarded:   true,
			Refusal:   "changes a data table's schema",
			Flags:     registerDatastoreColumnFlags,
			Choices:   map[string]Choice{"type": choice(datastoreColumnTypes...)},
			Run:       runDatastoreColumnAdd,
			Human:     humanDatastoreColumn,
		},
		{
			Path:      "datastore columns rename",
			Example:   `kilasflow datastore columns rename "$DATASTORE_ID" note memo --yes`,
			Operation: "rename-datastore-column",
			Summary:   "rename one column of a data table (`<datastoreId> <name> <newName>`, guarded)",
			Args:      []Arg{arg("datastore id"), arg("column name"), arg("new column name")},
			Guarded:   true,
			Refusal:   "changes a data table's schema",
			Run:       runDatastoreColumnRename,
			Human:     humanDatastoreColumn,
		},
		{
			Path:      "datastore columns drop",
			Example:   `kilasflow datastore columns drop "$DATASTORE_ID" memo --yes`,
			Operation: "delete-datastore-column",
			Summary:   "drop one column of a data table and the values in it (guarded)",
			Args:      []Arg{arg("datastore id"), arg("column name")},
			Guarded:   true,
			Refusal:   "changes a data table's schema, dropping a column and the values in it",
			Run:       runDatastoreColumnDrop,
			Human:     humanDeletion,
		},
	}
}

// datastoreExportFlags say where the CSV goes.
type datastoreExportFlags struct {
	out           string
	systemColumns bool
}

// registerDatastoreExportFlags attaches --out and --system-columns. The default is stdout, because
// that is what an export is for.
func registerDatastoreExportFlags(fs *flag.FlagSet) any {
	flags := &datastoreExportFlags{}
	fs.StringVar(&flags.out, "out", "-", "write the CSV to a file; - (the default) streams it to stdout")
	fs.BoolVar(&flags.systemColumns, "system-columns", false, "add the id, createdAt and updatedAt of each row")

	return flags
}

// runDatastoreList reads one page of datastores.
func runDatastoreList(ctx *Context, args []string) error {
	if err := refusePositional(args, "datastore list"); err != nil {
		return err
	}

	list, err := ctx.listPage("/datastores", pageQuery(ctx))
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runDatastoreGet reads one datastore.
func runDatastoreGet(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}

	return ctx.readResource(http.MethodGet, "/datastores/"+url.PathEscape(id), nil, id)
}

// runDatastoreRows reads one page of a datastore's rows.
func runDatastoreRows(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}

	flags, err := verbFlags[rowListFlags](ctx)
	if err != nil {
		return err
	}
	query, err := flags.request()
	if err != nil {
		return err
	}

	list, err := ctx.listPage(rowsPath(id), query)
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runDatastoreExport streams the CSV, or writes it where --out asked.
//
// The path is the tree's `/datastores/{id}/rows/export`, not the shorter
// `/datastores/{id}/export` the ticket cited: the shorter one is no route, and
// its 404 reads as a datastore that does not exist.
func runDatastoreExport(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}

	flags, ok := ctx.VerbFlags.(*datastoreExportFlags)
	if !ok {
		return usageError("the datastore export verb was registered without its flags")
	}

	path := "/datastores/" + url.PathEscape(id) + "/rows/export"

	var query url.Values
	if flags.systemColumns {
		query = url.Values{"includeSystemColumns": {"true"}}
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath(path), query, nil, nil)
	if err != nil {
		return err
	}

	if flags.out == "-" {
		if _, err := stdout(ctx.Env).Write(resp.Body); err != nil {
			return outputWriteError("could not write the export to stdout: %v", err)
		}
		// The bytes are the output; Run writes no envelope over them.
		ctx.Streamed = true

		return nil
	}

	// 0600: an export is the tenant's own data, and a file the operator has to
	// remember to protect is a file that leaks.
	if err := ctx.Env.localFS().WriteFile(flags.out, resp.Body, 0o600); err != nil {
		return outputWriteError("could not write %s: %v", flags.out, err)
	}

	ctx.Data = apiWritten{Path: flags.out, Bytes: len(resp.Body), ContentType: resp.ContentType}
	ctx.Primary = flags.out

	return nil
}

// humanDatastoreResource prints a datastore as the lines a person needs before
// reading its rows: what it is called and what columns it has.
func humanDatastoreResource(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}

	var resource struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Columns []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"columns"`
	}
	if err := json.Unmarshal(raw, &resource); err != nil {
		printJSONValue(w, data)

		return
	}

	columns := make([]string, 0, len(resource.Columns))
	for _, column := range resource.Columns {
		columns = append(columns, column.Name+" ("+column.Type+")")
	}

	printKV(w, [][2]string{
		{"id", resource.ID},
		{"name", resource.Name},
		{"columns", strings.Join(columns, ", ")},
	})
}

// datastoreColumnTypes are the column types the API takes, held to the engine's
// own list by TestMCPClosedSetsAreEnums.
var datastoreColumnTypes = []string{
	"string", "number", "integer", "decimal", "boolean", "date", "dateOnly", "options", "json", "reference", "file",
}

// datastoreColumnFlags describe the column being added.
type datastoreColumnFlags struct {
	columnType   string
	unique       bool
	required     bool
	defaultValue string
	options      *textFlags
	references   string
	accept       *textFlags
}

// textFlags collects a repeatable flag's values in the order they were given.
type textFlags struct{ values []string }

// String renders the flag as it would be written on a command line.
func (t *textFlags) String() string {
	if t == nil {
		return ""
	}

	return strings.Join(t.values, ",")
}

// Set records one value.
func (t *textFlags) Set(value string) error {
	t.values = append(t.values, value)

	return nil
}

// registerDatastoreColumnFlags attaches --type. It has no default: the API's
// column types are a closed set the server validates, and a CLI that guessed one
// would be choosing the type of a column the caller is about to fill.
func registerDatastoreColumnFlags(fs *flag.FlagSet) any {
	flags := &datastoreColumnFlags{options: &textFlags{}, accept: &textFlags{}}
	fs.StringVar(&flags.columnType, "type", "", "column type: "+strings.Join(datastoreColumnTypes, ", ")+" (required)")
	fs.BoolVar(&flags.unique, "unique", false, "refuse a second row with the same value; not for boolean or json columns")
	fs.BoolVar(&flags.required, "required", false, "every row must hold a value; a table that has rows also needs --default")
	fs.StringVar(&flags.defaultValue, "default", "", "value a row takes when it gives none, as JSON; text that is not JSON is sent as a string")
	fs.Var(flags.options, "option", "one allowed value of an options column (repeatable)")
	fs.StringVar(&flags.references, "references", "", "id of the data table a reference column points into")
	fs.Var(flags.accept, "accept", "a media type a file column accepts, such as application/pdf or image/* (repeatable); none accepts any")

	return flags
}

// datastoreNameBody is the one-field body `datastore create` and
// `datastore rename` send.
type datastoreNameBody struct {
	Name string `json:"name"`
}

// datastoreColumnBody is one column as the column operations send it and as the
// API answers `add` and `rename` with.
type datastoreColumnBody struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// datastoreColumnInput is a column being added: its name and type, and what
// else the API lets a new column say.
type datastoreColumnInput struct {
	datastoreColumnBody
	Unique     bool            `json:"unique,omitempty"`
	Required   bool            `json:"required,omitempty"`
	Default    json.RawMessage `json:"default,omitempty"`
	Options    []string        `json:"options,omitempty"`
	References string          `json:"references,omitempty"`
	Accept     []string        `json:"accept,omitempty"`
}

// jsonOrString is a flag's value as JSON: itself when it is JSON, and a JSON
// string otherwise, which is how the API reads a filter value in a query.
func jsonOrString(value string) json.RawMessage {
	if json.Valid([]byte(value)) {
		return json.RawMessage(value)
	}
	encoded, _ := json.Marshal(value)

	return encoded
}

// datastoreCreateFlags carry the columns of a new table.
type datastoreCreateFlags struct{ columns string }

// registerDatastoreCreateFlags attaches --columns.
func registerDatastoreCreateFlags(fs *flag.FlagSet) any {
	flags := &datastoreCreateFlags{}
	fs.StringVar(&flags.columns, "columns", "", `the table's columns as a JSON array, @<file>, or - for stdin, such as [{"name":"email","type":"string","required":true,"unique":true}]; `+
		"a column also takes default, options, references and accept")

	return flags
}

// runDatastoreCreate creates a data table, empty of rows.
//
// The name is an argument rather than part of a document: it is the one thing a
// table must have, and columns can come later with `datastore columns add`.
func runDatastoreCreate(ctx *Context, args []string) error {
	name, err := requireOneID(args, "datastore name")
	if err != nil {
		return err
	}

	flags, err := verbFlags[datastoreCreateFlags](ctx)
	if err != nil {
		return err
	}
	var columns json.RawMessage
	if flags.columns != "" {
		if columns, err = ctx.jsonArrayFlag("columns", flags.columns); err != nil {
			return err
		}
	}

	body, err := json.Marshal(struct {
		datastoreNameBody
		Columns json.RawMessage `json:"columns,omitempty"`
	}{datastoreNameBody{Name: name}, columns})
	if err != nil {
		return err
	}

	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath("/datastores"), nil, nil, body)
	if err != nil {
		return err
	}

	ctx.Data = jsonOrText(resp.Body)
	ctx.Primary = locationID(resp.Header.Get("Location"))
	if ctx.Primary == "" {
		ctx.Primary = fieldValue(resp.Body, "id")
	}

	return nil
}

// runDatastoreRename renames a data table, which is the one field of it that
// changes: rows and columns are addressed through the id.
func runDatastoreRename(ctx *Context, args []string) error {
	id, name, err := requireTwoIDs(args, "datastore id", "new name")
	if err != nil {
		return err
	}

	body, err := json.Marshal(datastoreNameBody{Name: name})
	if err != nil {
		return err
	}

	return ctx.writeResource(http.MethodPut, "/datastores/"+url.PathEscape(id), body, id)
}

// runDatastoreDelete removes a data table and every row it holds.
func runDatastoreDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}

	return ctx.deleteResource("/datastores/"+url.PathEscape(id), id)
}

// runDatastoreClear removes every row and keeps the schema.
//
// The API answers with how many rows went, which is what the verb reports: a
// clear that removed nothing and one that removed a million are the same
// success, and the count is the only thing that tells them apart.
func runDatastoreClear(ctx *Context, args []string) error {
	id, err := requireOneID(args, "datastore id")
	if err != nil {
		return err
	}

	path := "/datastores/" + url.PathEscape(id) + "/clear"

	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost, apiPath(path), nil, nil, nil)
	if err != nil {
		return err
	}

	ctx.Data = jsonOrText(resp.Body)
	ctx.Primary = id

	return nil
}

// runDatastoreColumnAdd appends one column to a data table.
func runDatastoreColumnAdd(ctx *Context, args []string) error {
	id, name, err := requireTwoIDs(args, "datastore id", "column name")
	if err != nil {
		return err
	}

	flags, ok := ctx.VerbFlags.(*datastoreColumnFlags)
	if !ok {
		return usageError("the datastore columns add verb was registered without its flags")
	}
	if strings.TrimSpace(flags.columnType) == "" {
		return usageError("no column type: pass --type %s", strings.Join(datastoreColumnTypes, "|"))
	}

	column := datastoreColumnInput{
		datastoreColumnBody: datastoreColumnBody{Name: name, Type: flags.columnType},
		Unique:              flags.unique,
		Required:            flags.required,
		Options:             flags.options.values,
		References:          strings.TrimSpace(flags.references),
		Accept:              flags.accept.values,
	}
	if ctx.Flags.wasProvided("default") {
		column.Default = jsonOrString(flags.defaultValue)
	}
	body, err := json.Marshal(column)
	if err != nil {
		return err
	}

	return ctx.writeResource(http.MethodPost, "/datastores/"+url.PathEscape(id)+"/columns", body, name)
}

// runDatastoreColumnRename renames one column, keeping the values in it.
func runDatastoreColumnRename(ctx *Context, args []string) error {
	id, name, newName, err := requireThreeIDs(args, "datastore id", "column name", "new column name")
	if err != nil {
		return err
	}

	body, err := json.Marshal(datastoreColumnBody{Name: newName})
	if err != nil {
		return err
	}

	path := "/datastores/" + url.PathEscape(id) + "/columns/" + url.PathEscape(name)

	return ctx.writeResource(http.MethodPut, path, body, newName)
}

// runDatastoreColumnDrop drops one column and the values in it.
func runDatastoreColumnDrop(ctx *Context, args []string) error {
	id, name, err := requireTwoIDs(args, "datastore id", "column name")
	if err != nil {
		return err
	}

	path := "/datastores/" + url.PathEscape(id) + "/columns/" + url.PathEscape(name)

	return ctx.deleteResource(path, name)
}

// humanDatastoreExport reports where the file went and how big it is.
func humanDatastoreExport(w io.Writer, data any) {
	written, ok := data.(apiWritten)
	if !ok {
		printJSONValue(w, data)

		return
	}

	printKV(w, [][2]string{
		{"path", written.Path},
		{"bytes", strconv.Itoa(written.Bytes)},
	})
}

// humanDatastoreClear reports how much a clear removed.
func humanDatastoreClear(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}

	var cleared struct {
		Deleted int64 `json:"deleted"`
	}
	if err := json.Unmarshal(raw, &cleared); err != nil {
		printJSONValue(w, data)

		return
	}

	printKV(w, [][2]string{{"rowsDeleted", strconv.FormatInt(cleared.Deleted, 10)}})
}

// humanDatastoreColumn prints a column as the pair a person needs to see before
// the next schema change.
func humanDatastoreColumn(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}

	var column datastoreColumnBody
	if err := json.Unmarshal(raw, &column); err != nil {
		printJSONValue(w, data)

		return
	}

	printKV(w, [][2]string{{"column", column.Name}, {"type", column.Type}})
}

// rowReservedFields are the fields every row carries beside its own columns.
var rowReservedFields = map[string]bool{"id": true, "createdAt": true, "updatedAt": true}

// humanDatastoreRows prints a page of rows as a table of the row id, every
// column the page's rows carry, and the two timestamps.
//
// The columns are read from the rows themselves, because a row is its columns:
// a table of id and timestamps alone shows that rows exist and nothing of what
// they hold. They are listed in name order, which is the order the API writes
// a row's fields in.
func humanDatastoreRows(w io.Writer, data any) {
	list, ok := data.(resourceList)
	if !ok {
		printJSONValue(w, data)

		return
	}

	rows := make([]map[string]any, 0, len(list.Items))
	seen := map[string]bool{}
	var columns []string
	for _, item := range list.Items {
		var row map[string]any
		if err := json.Unmarshal(item, &row); err != nil {
			printJSONValue(w, data)

			return
		}
		rows = append(rows, row)
		for name := range row {
			if !rowReservedFields[name] && !seen[name] {
				seen[name] = true
				columns = append(columns, name)
			}
		}
	}
	sort.Strings(columns)

	header := append(append([]string{"id"}, columns...), "createdAt", "updatedAt")
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		line := make([]string, 0, len(header))
		for _, name := range header {
			line = append(line, cellText(row[name]))
		}
		table = append(table, line)
	}

	printTable(w, header, table)
	if list.NextCursor != "" {
		fmt.Fprintf(w, "nextCursor: %s\n", list.NextCursor)
	}
}

// cellText renders one cell: a string as it is, an absent or null value as
// empty, and anything else as compact JSON, so a number keeps its digits and an
// object stays on one line.
func cellText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}

	return string(encoded)
}
