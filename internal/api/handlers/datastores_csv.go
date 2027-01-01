package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// csvImportMaxBodyBytes is the explicit ceiling on a CSV import upload. Huma
// refuses a body that reaches it with a 413 that names the limit, and leaving
// the operation unset would inherit the one-mebibyte default nobody chose for
// a spreadsheet. Five mebibytes holds roughly fifty thousand ordinary rows.
const csvImportMaxBodyBytes = 5 * 1024 * 1024

// csvExportPageSize is the List limit one export page reads. It matches the
// row store's maximum so each page holds SQLite's single connection as
// briefly as one listing can, and the keyset cursor carries the position
// between pages.
const csvExportPageSize = 100

// csvTimestampLayout renders instants the way n8n's grid does: RFC 3339 with
// millisecond precision. The row store parses it back through RFC3339Nano,
// so an export re-imports to the same instant.
const csvTimestampLayout = "2006-01-02T15:04:05.000Z07:00"

// csvDateLayouts mirrors the row store's accepted date spellings, so a cell
// the import refuses is one the store would refuse too. Validation happens
// once here and a time.Time flows into Insert, so the two parses can never
// disagree about the same text.
var csvDateLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02",
}

// csvReservedColumns mirrors the row store's reservation: id, createdAt and
// updatedAt are physical system columns and dryRunState is wire-only, all
// matched case-insensitively. It lives here rather than calling into the
// store because the header check must run before any row is written, and the
// store only refuses these names one Insert at a time.
var csvReservedColumns = map[string]string{
	"id":          "id",
	"createdat":   "createdAt",
	"updatedat":   "updatedAt",
	"dryrunstate": "dryRunState",
}

// CSVImportIssue is one row that kept its file out of the table. The severity
// reuses the workflow import report's vocabulary: a failed row blocks the
// whole import, so every issue here is blocking and nothing is half-written.
type CSVImportIssue struct {
	// Line is the one-based physical line where the record starts, the header
	// counted as line one.
	Line     int    `json:"line"`
	Column   string `json:"column"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
}

// CSVImportReport is the whole answer to an upload: how many rows landed,
// how many blank lines were passed over, and which rows refused the file.
// Failed is never nil, so a client renders one shape on success and on
// refusal alike.
type CSVImportReport struct {
	Inserted int `json:"inserted"`
	// Updated counts rows that matched an existing row on the upsertOn
	// column and were updated in place. Always 0 without upsertOn.
	Updated int              `json:"updated"`
	Skipped int              `json:"skipped"`
	Failed  []CSVImportIssue `json:"failed"`
}

type exportDatastoreRowsInput struct {
	ID string `path:"id" minLength:"1" doc:"Datastore identifier"`
	// IncludeSystemColumns adds id, createdAt and updatedAt around the user
	// columns. It defaults to exclusion: a sheet a person will edit and hand
	// back must not carry the system columns, while a backup must.
	IncludeSystemColumns bool `query:"includeSystemColumns" doc:"Include the id, createdAt and updatedAt columns"`
}

type importDatastoreRowsInput struct {
	ID string `path:"id" minLength:"1" doc:"Datastore identifier"`
	// RawBody carries the file in its own media type rather than
	// base64-in-JSON, which would inflate the payload by a third and hide
	// the media type from the generated clients. The operation documents all
	// three media types; Content-Type says which one this body is.
	RawBody []byte `contentType:"text/csv" doc:"The file: CSV with a header row naming user columns, a JSON array of row objects, or NDJSON with one row object per line"`
	// ContentType picks the reader. An absent header reads as CSV, which is
	// what every client sent before the JSON formats existed.
	// It is hidden from the document: OpenAPI describes Content-Type through
	// the request body's media types, and a header parameter of that name is
	// ignored by the generators anyway.
	ContentType string `header:"Content-Type" hidden:"true" doc:"text/csv (the default), application/json for an array of row objects, or application/x-ndjson for one row object per line"`
	// UpsertOn turns every row into an upsert keyed on one unique column, so
	// a re-run of the same file, or a migration that keeps the old system's
	// external id in a unique column, updates rows instead of repeating them.
	UpsertOn string `query:"upsertOn" doc:"A unique column the file carries: each row updates the row holding the same value there, or is inserted when none does. Every row needs a value in it, and the file may name each value once"`
	// Async answers before any row is written, with a job to poll. It is how
	// a file past the synchronous size limit is imported at all.
	Async bool `query:"async" doc:"Validate the file's shape, answer 202 with an import job, and import in the background; poll get-datastore-import for its state and per-row report. Required for a body over 5 MiB"`
}

// importDatastoreRowsOutput answers both modes: the per-row report with 200
// when the import ran in the request, and the job with 202 when it runs in
// the background. The two schemas are declared on the operation itself, so
// the document keeps both even though Body is untyped here.
type importDatastoreRowsOutput struct {
	Status int
	Body   any
}

// fileImportRefusal is the reason an import gives a file cell that holds
// anything. A file is uploaded to its row's cell, never imported: the
// metadata an export writes names a file of the table it came from, and
// taking it back would point a row at a file it was never given.
const fileImportRefusal = "the column is a file column, which an import cannot fill: leave its cells empty (or leave the column out) and upload each file to its row afterwards"

// registerDatastoreTransfer wires the CSV import and export beside the JSON
// row operations. The export pre-seeds its text/csv response the way the SSE
// adapter pre-seeds text/event-stream: a streamed Body function leaves no
// schema for Huma to infer, so the document states the media type itself.
func (handler *Datastores) registerDatastoreTransfer(api huma.API) {
	export := huma.Operation{
		OperationID: "export-datastore-rows",
		Method:      http.MethodGet,
		Path:        "/datastores/{id}/rows/export",
		Summary:     "Export rows as CSV",
		Description: "Streams the datastore's rows as RFC 4180 CSV in id order, one header row plus one record per row.",
		Tags:        []string{"Datastore rows"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "The datastore's rows as RFC 4180 CSV.",
				Content: map[string]*huma.MediaType{
					"text/csv": {Schema: &huma.Schema{Type: "string", Format: "binary"}},
				},
			},
		},
	}
	huma.Register(api, export, handler.ExportRows)
	registry := api.OpenAPI().Components.Schemas
	binary := func() *huma.MediaType { return &huma.MediaType{Schema: &huma.Schema{Type: "string", Format: "binary"}} }
	huma.Register(api, huma.Operation{
		OperationID: "import-datastore-rows",
		Method:      http.MethodPost,
		Path:        "/datastores/{id}/rows/import",
		Summary:     "Import rows from CSV, JSON or NDJSON",
		Description: "Validates every record before writing any row, then writes them in one transaction: a file with a failed row imports nothing and reports each failure with its line number. " +
			"The body is CSV (text/csv, a header row naming user columns), a JSON array of row objects (application/json) or one row object per line (application/x-ndjson). " +
			"With upsertOn naming a unique column, each row updates the row that holds its value there, or is inserted when none does: keep an old system's own id in a unique column to import it and re-run the import safely. " +
			"With async=true the shape is checked in the request, which answers 202 with an import job, and the rows are validated and written in the background; get-datastore-import reads the job's state, counts and per-row report. " +
			"A synchronous body may be 5 MiB, an asynchronous one 16 MiB.",
		Tags:            []string{"Datastore rows"},
		MaxBodyBytes:    importAsyncMaxBodyBytes,
		BodyReadTimeout: importBodyReadTimeout,
		Middlewares:     huma.Middlewares{handler.holdImport},
		// The application/json entry would otherwise have huma parse and
		// validate the body as a JSON document, refusing CSV as an unknown
		// type before the handler runs. The handler reads every format itself.
		SkipValidateBody: true,
		RequestBody: &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				importMediaCSV: binary(), importMediaJSON: binary(), importMediaNDJSON: binary(),
			},
		},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "The import ran in the request: its per-row report.",
				Content: map[string]*huma.MediaType{"application/json": {
					Schema: registry.Schema(reflect.TypeOf(CSVImportReport{}), true, "CSVImportReport"),
				}},
			},
			"202": {
				Description: "async=true: the import job, queued. Poll get-datastore-import for its outcome.",
				Content: map[string]*huma.MediaType{"application/json": {
					Schema: registry.Schema(reflect.TypeOf(DatastoreImportJobResource{}), true, "DatastoreImportJobResource"),
				}},
			},
			// huma adds the error response only to an operation that declares
			// at most one response, so two successes need it named here.
			"default": {
				Description: "Error",
				Content: map[string]*huma.MediaType{"application/problem+json": {
					Schema: registry.Schema(reflect.TypeOf(huma.ErrorModel{}), true, "ErrorModel"),
				}},
			},
		},
	}, handler.ImportRows)
	huma.Register(api, huma.Operation{
		OperationID: "get-datastore-import",
		Method:      http.MethodGet,
		Path:        "/datastores/{id}/rows/import/{jobId}",
		Summary:     "Get an import job",
		Description: "Reads an asynchronous import's job: its state (queued, running, succeeded or failed), its counts, and the per-row report a synchronous import would have answered with. " +
			"A job that succeeded wrote all its rows; any other job wrote none. A job whose server stopped before it finished reads failed, with a reason saying so. " +
			"Finished jobs are kept for 7 days.",
		Tags: []string{"Datastore rows"},
	}, handler.GetImport)
}

// ExportRows streams the datastore's rows as CSV in id order. The header is
// exactly the user columns in catalogue order, with the system columns
// wrapped around them when asked for. Pages of at most csvExportPageSize rows
// cross the single SQLite connection one at a time instead of one large
// query holding it for the whole table.
func (handler *Datastores) ExportRows(ctx context.Context, input *exportDatastoreRowsInput) (*huma.StreamResponse, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	tenant := handler.tenants.Resolve(ctx).ID
	definition, err := handler.store.GetDatastore(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	header := csvExportHeader(input.IncludeSystemColumns, definition.Columns)
	jsonColumns, decimals := map[string]bool{}, map[string]bool{}
	for _, col := range definition.Columns {
		// A file cell exports its metadata as a JSON object, never its
		// bytes; an import refuses it back (see decodeCSVImport).
		if col.Type == datastore.ColumnJSON || col.Type == datastore.ColumnFile {
			jsonColumns[col.Name] = true
		}
		decimals[col.Name] = col.Type == datastore.ColumnDecimal
	}
	first, err := handler.store.List(ctx, tenant, input.ID, datastore.RowQuery{Limit: csvExportPageSize})
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	disposition := csvExportDisposition(definition.Name, input.ID)
	return &huma.StreamResponse{
		Body: func(stream huma.Context) {
			stream.SetHeader("Content-Type", "text/csv; charset=utf-8")
			stream.SetHeader("Content-Disposition", disposition)
			body := stream.BodyWriter()
			writer := csv.NewWriter(body)
			if err := writer.Write(header); err != nil {
				return
			}
			page := first
			for {
				for _, row := range page.Rows {
					if err := csvWriteRecord(writer, body, csvExportRecord(header, jsonColumns, decimals, row)); err != nil {
						return
					}
				}
				writer.Flush()
				if err := writer.Error(); err != nil {
					return
				}
				if page.NextCursor == "" {
					return
				}
				next, err := handler.store.List(ctx, tenant, input.ID, datastore.RowQuery{
					Cursor: page.NextCursor,
					Limit:  csvExportPageSize,
				})
				if errors.Is(ctx.Err(), context.Canceled) {
					return // the client left
				}
				if err != nil {
					// The answer began with 200. Ending it here would hand
					// over a file that looks whole and is not, which may be
					// somebody's backup, so the connection is cut instead.
					slog.ErrorContext(ctx, "data table export stopped before its end",
						slog.String("datastore", input.ID), slog.String("error", err.Error()))
					panic(http.ErrAbortHandler)
				}
				page = next
			}
		},
	}, nil
}

// ImportRows validates every record of an uploaded file before writing any
// row. A file with a failed row imports nothing and answers 200 with the
// report naming each failure; only a file the reader cannot take at all —
// undecodable, or a CSV header carrying a reserved or unknown column — is a
// 422 that names the cause. A body past the asynchronous ceiling never
// reaches here: Huma refuses it with a 413 naming the limit. A synchronous
// body past the smaller synchronous ceiling is refused here with a 413 that
// points at async=true.
func (handler *Datastores) ImportRows(ctx context.Context, input *importDatastoreRowsInput) (*importDatastoreRowsOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	format, err := importFormatOf(input.ContentType)
	if err != nil {
		return nil, err
	}
	if !input.Async && len(input.RawBody) > csvImportMaxBodyBytes {
		return nil, huma.Error413RequestEntityTooLarge(fmt.Sprintf(
			"a synchronous import takes at most %d bytes; send this file with async=true, which takes up to %d", csvImportMaxBodyBytes, importAsyncMaxBodyBytes))
	}
	tenant := handler.tenants.Resolve(ctx).ID
	definition, err := handler.store.GetDatastore(ctx, tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	limits, err := handler.store.TenantLimits(ctx, tenant)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	file := importFile{
		format: format, body: input.RawBody, columns: definition.Columns,
		maxValueBytes: limits.MaxValueBytes, maxRecords: limits.MaxRowsPerDatastore,
	}
	var key datastore.ColumnDef
	if input.UpsertOn != "" {
		if key, err = importUpsertColumn(input.UpsertOn, definition.Columns); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
	}
	checked, err := file.check(key)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if input.Async {
		return handler.startImport(ctx, tenant, input.ID, key.Name, file, checked)
	}
	if len(checked.failed) > 0 {
		return importReport(CSVImportReport{Failed: checked.failed, Skipped: checked.skipped}), nil
	}
	// One transaction for the whole file: validation already passed, so only
	// the row ceiling or a concurrent writer can refuse here, and either way
	// nothing from the file is left behind.
	if input.UpsertOn == "" {
		inserted, err := handler.store.InsertEach(ctx, tenant, input.ID, file.rows())
		if err != nil {
			return nil, csvWriteRefusal(ctx, err, file)
		}
		return importReport(CSVImportReport{Inserted: inserted, Skipped: checked.skipped}), nil
	}
	// Each row is a single INSERT ... ON CONFLICT statement on the key column, so
	// two imports of the same file racing each other still leave one row per key.
	count, err := handler.store.UpsertEachOnUnique(ctx, tenant, input.ID, key.Name, file.rows())
	if err != nil {
		return nil, csvWriteRefusal(ctx, err, file)
	}
	return importReport(CSVImportReport{Inserted: count.Inserted, Updated: count.Updated, Skipped: checked.skipped}), nil
}

// importReport answers a synchronous import.
func importReport(report CSVImportReport) *importDatastoreRowsOutput {
	if report.Failed == nil {
		report.Failed = []CSVImportIssue{}
	}
	return &importDatastoreRowsOutput{Status: http.StatusOK, Body: report}
}

// csvWriteRefusal turns a refused batch write into the 422 the import
// answers: the file line of the refused row when the engine names one, and
// in every case that nothing from the file was written. A failure underneath
// the engine is a server fault, answered 500 without the driver's text, the
// way problem answers it.
func csvWriteRefusal(ctx context.Context, err error, file importFile) error {
	message, internal := importRefusalMessage(ctx, err, file)
	if internal {
		return serverProblem(ctx, message, err)
	}
	return huma.Error422UnprocessableEntity(message)
}

// importRefusalMessage says why a batch write was refused: the file line of
// the refused row when the engine names one, and in every case that nothing
// from the file was written. internal is true for a failure underneath the
// engine (a driver or connection error), whose text names physical tables and
// is never the caller's to fix: the message is then generic and the caller
// logs the cause. A reference refusal seen by an embed session leaves out the
// referenced table's name, which that session is not told.
func importRefusalMessage(ctx context.Context, err error, file importFile) (string, bool) {
	err = confineReferenceError(ctx, err)
	if !importRefusalTyped(err) && (internalFailure(err) || connectionLost(err)) {
		return "the import could not be written; no rows were imported", true
	}
	var rowErr *datastore.BatchRowError
	if errors.As(err, &rowErr) && file.line(rowErr.Index) > 0 {
		return fmt.Sprintf("import refused at file line %d: %s; no rows were imported",
			file.line(rowErr.Index), strings.TrimPrefix(rowErr.Err.Error(), "datastore: ")), false
	}
	return fmt.Sprintf("import refused: %s; no rows were imported", strings.TrimPrefix(err.Error(), "datastore: ")), false
}

// importRefusalTyped reports whether a refused write is one of the engine's
// own refusals about the rows, whose message is the caller's to read even
// when the refusal wraps the driver's error.
func importRefusalTyped(err error) bool {
	var required *datastore.RequiredValueError
	var dangling *datastore.ReferenceError
	var repeat *datastore.UniqueViolationError
	return errors.As(err, &required) || errors.As(err, &dangling) || errors.As(err, &repeat)
}

// confineReferenceError drops the referenced table's name from a reference
// refusal when an embed session made the write: the session is confined to
// one table and is not told the names of the others (problem holds the same
// rule for a delete a reference refuses). A batch refusal keeps its row.
func confineReferenceError(ctx context.Context, err error) error {
	if _, embedded := middleware.EmbedSessionFrom(ctx); !embedded {
		return err
	}
	var dangling *datastore.ReferenceError
	if !errors.As(err, &dangling) || dangling.Table == "" {
		return err
	}
	confined := &datastore.ReferenceError{Column: dangling.Column, Value: dangling.Value}
	var rowErr *datastore.BatchRowError
	if errors.As(err, &rowErr) {
		return &datastore.BatchRowError{Index: rowErr.Index, Err: confined}
	}
	return confined
}

// importUpsertColumn resolves upsertOn to a column that can key an upsert:
// it must exist and be unique (otherwise one value could match many rows and
// the import would rewrite all of them).
func importUpsertColumn(name string, cols []datastore.ColumnDef) (datastore.ColumnDef, error) {
	for index := range cols {
		if !strings.EqualFold(cols[index].Name, name) {
			continue
		}
		if !cols[index].Unique {
			return datastore.ColumnDef{}, fmt.Errorf("upsertOn column %q is not unique: make it unique first so each value names at most one row", cols[index].Name)
		}
		return cols[index], nil
	}
	return datastore.ColumnDef{}, fmt.Errorf("upsertOn names unknown column %q", name)
}

// csvHeaderCarries refuses a CSV file whose header leaves out the upsert key:
// every row needs its value to find the row it updates. A JSON row names its
// columns itself, so a row without the key is reported per row instead.
func csvHeaderCarries(body []byte, key datastore.ColumnDef) error {
	header, err := csvImportReader(body).Read()
	if err != nil {
		return fmt.Errorf("csv import cannot read the header row: %s", csvParseDetail(err))
	}
	for _, cell := range header {
		if strings.EqualFold(cell, key.Name) {
			return nil
		}
	}
	return fmt.Errorf("upsertOn column %q is not in the file's header: every row needs its value to find the row it updates", key.Name)
}

// importKeys refuses rows that cannot key an upsert: an empty key matches
// nothing and would insert a row the next run cannot find again, and a key the
// file repeats would have its later row silently overwrite the earlier one.
type importKeys struct {
	column    string
	firstLine map[string]int
}

// issue names the line to fix, or is nil for a row that can be keyed.
func (keys importKeys) issue(line int, values map[string]any) *CSVImportIssue {
	value := values[keys.column]
	if value == nil || value == "" {
		return &CSVImportIssue{Line: line, Column: keys.column, Severity: "blocking",
			Reason: "the upsertOn column is empty, so the row has no key to match"}
	}
	spelled := fmt.Sprint(value)
	if first, repeated := keys.firstLine[spelled]; repeated {
		return &CSVImportIssue{Line: line, Column: keys.column, Severity: "blocking",
			Reason: fmt.Sprintf("the upsertOn value %q already appears on line %d; the file may name each key once", spelled, first)}
	}
	keys.firstLine[spelled] = line
	return nil
}

// csvExportDisposition names the download after the table, the way n8n names
// its exports, rather than after an id nobody recognises in a downloads
// folder. Path separators and control characters become a hyphen so the name
// is one file, not a path; mime.FormatMediaType then quotes what needs quoting
// and switches to RFC 5987 filename* for anything outside ASCII, so a name can
// never break out of the header. A name with nothing left falls back to the id.
func csvExportDisposition(name, id string) string {
	base := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < ' ' || r == 0x7f {
			return '-'
		}
		return r
	}, name))
	if base == "" {
		base = "datastore-" + id
	}
	if disposition := mime.FormatMediaType("attachment", map[string]string{"filename": base + ".csv"}); disposition != "" {
		return disposition
	}
	return `attachment; filename="datastore.csv"`
}

// csvExportHeader is the download's first row: exactly the user columns in
// catalogue order, with id first and the timestamps last when the caller
// asked for the system columns — the same arrangement the grid renders.
func csvExportHeader(includeSystem bool, cols []datastore.ColumnDef) []string {
	header := make([]string, 0, len(cols)+3)
	if includeSystem {
		header = append(header, "id")
	}
	for _, col := range cols {
		header = append(header, col.Name)
	}
	if includeSystem {
		header = append(header, "createdAt", "updatedAt")
	}
	return header
}

// csvExportRecord renders one row against the header. Nil reads as the empty
// field; every other value renders in its column's own spelling so the file
// re-imports to the identical value.
//
// A json column's cell is the document's canonical text, so a document that
// is itself a string ("abc") exports quoted and re-imports as that string.
func csvExportRecord(header []string, jsonColumns, decimals map[string]bool, row datastore.Row) []string {
	record := make([]string, 0, len(header))
	for _, name := range header {
		value := row[name]
		if jsonColumns[name] && value != nil {
			if text, err := datastore.CanonicalJSON(name, value); err == nil {
				if !csvIsNumber(value) {
					text = csvNeutraliseCell(text)
				}
				record = append(record, text)
				continue
			}
		}
		if text, ok := value.(string); ok && decimals[name] {
			// A decimal is carried as its digits, which are a number too.
			if canonical, ok := datastore.CanonicalDecimal(text); ok {
				record = append(record, canonical)
				continue
			}
		}
		record = append(record, csvExportCell(name, value))
	}
	return record
}

// csvWriteRecord writes one exported record.
//
// encoding/csv writes a record holding one empty field as an empty line, and
// every CSV reader, encoding/csv and the import above included, skips empty
// lines. A one-column table's row holding "" or NULL therefore vanished from
// its own export on re-import. That record is written as `""` instead, which
// reads back as one empty field. Every other record goes through the writer
// unchanged.
func csvWriteRecord(writer *csv.Writer, out io.Writer, record []string) error {
	if len(record) != 1 || record[0] != "" {
		return writer.Write(record)
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return err
	}
	line := "\"\"\n"
	if writer.UseCRLF {
		line = "\"\"\r\n"
	}
	_, err := io.WriteString(out, line)
	return err
}

// csvFormulaLeads reports whether text would be read as a formula rather than
// as text by Excel, LibreOffice or Sheets.
//
// A cell whose first character is =, +, - or @ is parsed as an expression, and
// TAB and CR are equally dangerous because a spreadsheet strips them during
// import and then sees the character behind them. Datastore rows are written by
// webhooks as often as by a person (BUG-fv5fer: a value arriving from an
// inbound request becomes an active formula the moment an operator opens the
// export), so the exported sheet — not the stored row — is where the trust
// boundary sits.
//
// The leading single quotes are skipped before the test, which is what makes
// the escaping below reversible: on the way back in, exactly one quote is
// stripped from text that csvFormulaLeads accepts, so "'=1+1" (a literal value
// starting with a quote) and "'=1+1" (the escaped spelling of "=1+1") cannot be
// confused with one another.
func csvFormulaLeads(text string) bool {
	for len(text) > 0 && text[0] == '\'' {
		text = text[1:]
	}
	if text == "" {
		return false
	}
	switch text[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return true
	default:
		return false
	}
}

// csvNeutraliseCell prefixes the OWASP mitigation to any rendered cell a
// spreadsheet would otherwise evaluate.
//
// It runs on the final rendered text rather than inside the string branch, so
// there is exactly one place the rule lives and no branch can forget it. Only a
// number goes around it (csvIsNumber). The quote is not data —
// csvUnneutraliseCell removes it again on import — and what the row stores is
// never touched, because this runs on export only.
func csvNeutraliseCell(text string) string {
	if csvFormulaLeads(text) {
		return "'" + text
	}
	return text
}

// csvUnneutraliseCell reverses csvNeutraliseCell, so a datastore exported and
// re-imported holds the identical values.
//
// Without it the round trip is lossy in the direction that matters: a row
// holding "=1+1" or "-5" would come back as "'=1+1" or "'-5", and the numeric
// cell would not even import — "'-5" is not a number, so the whole file would be
// refused with one issue per negative value.
func csvUnneutraliseCell(cell string) string {
	if len(cell) > 1 && cell[0] == '\'' && csvFormulaLeads(cell[1:]) {
		return cell[1:]
	}
	return cell
}

func csvExportCell(name string, value any) string {
	if csvIsNumber(value) {
		return csvRenderCell(value)
	}
	return csvNeutraliseCell(csvRenderCell(value))
}

// csvIsNumber reports whether the value itself is a number, whose text can only
// ever be read as that number. With a quote before it a spreadsheet reads -5 as a
// text, and leaves it out of a sum. The text "-5" of a string column still gets one.
func csvIsNumber(value any) bool {
	switch typed := value.(type) {
	case float64:
		// PostgreSQL and SQLite can hold an infinity that a host wrote with SQL.
		return !math.IsInf(typed, 0) && !math.IsNaN(typed)
	case int, int64:
		return true
	default:
		return false
	}
}

// csvRenderCell is one value in its column's own spelling: the text of a
// string, and for everything else the spelling the import path parses back.
func csvRenderCell(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		// A raw driver value that slipped past normalisation still reads
		// as its text rather than Go's decimal byte list.
		return string(typed)
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(typed), 'f', -1, 64)
	case int64:
		return strconv.FormatInt(typed, 10)
	case int:
		return strconv.Itoa(typed)
	case time.Time:
		return typed.Format(csvTimestampLayout)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// importTextProblem refuses a file that is not UTF-8. Excel's plain "CSV" is
// saved in the computer's own code page, and its "Unicode text" in UTF-16: read
// as UTF-8, every accented letter of the first would be stored broken, with
// nothing to tell anybody.
func importTextProblem(body []byte) error {
	if utf8.Valid(body) {
		return nil
	}
	return errors.New("the file is not UTF-8 text, so letters such as é would be stored wrong; save it as UTF-8 (in Excel: \"CSV UTF-8\") and import it again")
}

// csvImportReader reads an uploaded CSV file.
//
// Excel writes UTF-8 CSV with a leading byte-order mark that encoding/csv
// does not strip. Left in place it glues itself to the first header cell,
// which then matches no column.
//
// Where the comma is the decimal separator, as in Indonesia and much of
// Europe, Excel separates the cells with semicolons. No column name has a
// semicolon or a tab in it, so a header with one and no comma is separated by
// it.
func csvImportReader(body []byte) *csv.Reader {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	reader := csv.NewReader(bytes.NewReader(body))
	reader.FieldsPerRecord = -1
	header, _, _ := bytes.Cut(bytes.TrimLeft(body, "\r\n"), []byte("\n"))
	switch {
	case bytes.ContainsRune(header, ','):
	case bytes.ContainsRune(header, ';'):
		reader.Comma = ';'
	case bytes.ContainsRune(header, '\t'):
		reader.Comma = '\t'
	}
	return reader
}

// eachCSVRow reads and validates a CSV file and hands every record to each, as
// importFile.each does. Structural failures (no header, a reserved or unknown
// column) are errors. A record's own failures are issues, so the caller reports
// every bad row in one answer instead of the first.
func eachCSVRow(body []byte, cols []datastore.ColumnDef, maxValueBytes, maxRecords int, each eachImportRow) (skipped int, err error) {
	reader := csvImportReader(body)
	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return 0, errors.New("csv import needs a header row naming the datastore's columns, but the file is empty")
		}
		return 0, fmt.Errorf("csv import cannot read the header row: %s", csvParseDetail(err))
	}
	targets := make([]datastore.ColumnDef, len(header))
	seen := map[string]bool{}
	// One cell more than the table has columns is refused below at the latest, so a
	// header of millions of cells needs no names after it.
	names := csvColumnNames(header[:min(len(header), len(cols)+1)])
	for index, cell := range names {
		if cell == "" {
			return 0, fmt.Errorf("csv import header column %d is empty: every header cell must name a column", index+1)
		}
		if canonical, reserved := csvReservedColumns[strings.ToLower(cell)]; reserved {
			return 0, fmt.Errorf("csv import header carries reserved column %q (system column %q): system columns are never imported", cell, canonical)
		}
		var match *datastore.ColumnDef
		for i := range cols {
			if strings.EqualFold(cols[i].Name, cell) {
				match = &cols[i]
				break
			}
		}
		if match == nil && cell != header[index] {
			return 0, fmt.Errorf("csv import header names column %q twice, and the table has no column %q for the second: remove it from the file, or add that column to the table", header[index], cell)
		}
		if match == nil {
			return 0, fmt.Errorf("csv import header names unknown column %q", cell)
		}
		seen[strings.ToLower(match.Name)] = true
		targets[index] = *match
	}
	for _, col := range cols {
		// A required column the file does not carry leaves every row empty
		// there unless the column has a default, which is a fault of the
		// file's shape, not of any one row.
		if !seen[strings.ToLower(col.Name)] && col.Required && col.Default == nil {
			return 0, fmt.Errorf("csv import header does not name required column %q: every row needs a value in it", col.Name)
		}
	}
	for records := 0; ; {
		record, err := reader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return skipped, nil
			}
			// A parse error names its own start line; the record is nil on
			// this path, so FieldPos has nothing to point at.
			line := 0
			var parseErr *csv.ParseError
			if errors.As(err, &parseErr) {
				line = parseErr.StartLine
			}
			return 0, fmt.Errorf("csv import cannot read file line %d: %s", line, csvParseDetail(err))
		}
		line := csvRecordLine(reader, record)
		if len(record) < len(header) && csvRecordBlank(record) {
			// A short line holding only spaces or delimiters is whitespace
			// noise, not a row. A full-width record of empty fields is
			// different: it is one row of empty values, which decodes to
			// NULLs (or the empty string) below. Truly empty lines never
			// reach this loop at all — encoding/csv skips them the way
			// every CSV tool does, trailing newline included.
			skipped++
			continue
		}
		if records++; records > maxRecords {
			return 0, tooManyImportRecords(maxRecords)
		}
		values, issue := csvDecodeRecord(line, record, names, targets, maxValueBytes)
		if err := each(line, values, issue); err != nil {
			return 0, err
		}
	}
}

// csvColumnNames are the columns that a header names. The second of two that are called a
// is a_1, as Extract From File names it. Upper and lower case are the same to a table.
func csvColumnNames(header []string) []string {
	names, taken := make([]string, len(header)), map[string]bool{}
	for _, cell := range header {
		taken[strings.ToLower(cell)] = true
	}
	used := map[string]bool{}
	for index, cell := range header {
		names[index] = cell
		for count := 1; cell != "" && used[strings.ToLower(names[index])]; count++ {
			if name := fmt.Sprintf("%s_%d", cell, count); !taken[strings.ToLower(name)] {
				names[index] = name
			}
		}
		used[strings.ToLower(names[index])] = true
	}
	return names
}

// csvDecodeRecord validates one record against the header. A short record
// blames its first missing column, a long one the surplus, and a wrongly
// typed cell its own column — so every issue names the column a person must
// fix.
func csvDecodeRecord(line int, record, header []string, targets []datastore.ColumnDef, maxValueBytes int) (map[string]any, *CSVImportIssue) {
	fail := func(column, reason string) (map[string]any, *CSVImportIssue) {
		return nil, &CSVImportIssue{Line: line, Column: column, Severity: "blocking", Reason: reason}
	}
	if len(record) < len(header) {
		return fail(header[len(record)], fmt.Sprintf("row has %d values but the header names %d columns", len(record), len(header)))
	}
	if len(record) > len(header) {
		return fail(header[len(header)-1], fmt.Sprintf("row has %d values but the header names %d columns", len(record), len(header)))
	}
	values := make(map[string]any, len(header))
	for index, cell := range record {
		column := targets[index]
		// Undo the export's formula neutralisation before anything reads the
		// cell: the quote is a spreadsheet marker this API wrote, not part of
		// the value, and a typed column cannot parse its own spelling with the
		// marker still attached.
		cell = csvUnneutraliseCell(cell)
		if column.Type == datastore.ColumnString {
			if cell == "" && column.Unique && !column.Required {
				// CSV writes a cell that holds nothing as empty text. In a
				// unique column two of those would be a repeat, so a table
				// could not take its own export back.
				values[column.Name] = nil
				continue
			}
			if size := len(cell); size > maxValueBytes {
				return fail(column.Name, fmt.Sprintf("value is %d bytes, past the maximum %d", size, maxValueBytes))
			}
			values[column.Name] = cell
			continue
		}
		if column.Type == datastore.ColumnOptions && cell != "" {
			// An option may begin or end with a space, and two may differ in
			// nothing else, so the cell as it is comes first.
			if bound, err := datastore.CoerceValue(column, cell); err == nil {
				values[column.Name] = bound
				continue
			}
		}
		text := strings.TrimSpace(cell)
		if text == "" {
			// The cell holds nothing. A row that is there says so, or an
			// optional column would take its default, or keep its old value
			// in an upsert, where the export had null. A required column
			// takes its default, and a file cell is never written.
			if !column.Required && column.Type != datastore.ColumnFile {
				values[column.Name] = nil
			}
			continue
		}
		switch column.Type {
		case datastore.ColumnFile:
			return fail(column.Name, fileImportRefusal)
		case datastore.ColumnNumber:
			parsed, err := strconv.ParseFloat(text, 64)
			// ParseFloat also reads NaN and ±Inf, which no JSON reader of
			// the row can take; SQLite stores NaN as NULL.
			if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
				return fail(column.Name, fmt.Sprintf("value %q is not a number", cell))
			}
			values[column.Name] = parsed
		case datastore.ColumnBoolean:
			parsed, ok := csvParseBool(text)
			if !ok {
				return fail(column.Name, fmt.Sprintf("value %q is not a boolean (true or false)", cell))
			}
			values[column.Name] = parsed
		case datastore.ColumnDate:
			parsed, err := csvParseDate(text)
			if err != nil {
				return fail(column.Name, fmt.Sprintf("value %q is not a date", cell))
			}
			values[column.Name] = parsed
		case datastore.ColumnInteger, datastore.ColumnReference:
			parsed, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				noun := "an integer"
				if column.Type == datastore.ColumnReference {
					noun = "a row id"
				}
				return fail(column.Name, fmt.Sprintf("value %q is not %s", cell, noun))
			}
			bound, err := datastore.CoerceValue(column, parsed)
			if err != nil {
				return fail(column.Name, strings.TrimPrefix(err.Error(), "datastore: "))
			}
			values[column.Name] = bound
		case datastore.ColumnJSON:
			// A json cell holds the document's own text, so a sheet carries
			// what the export wrote ({"a":1}, [1,2], "text", 3).
			var document any
			if err := json.Unmarshal([]byte(text), &document); err != nil {
				return fail(column.Name, fmt.Sprintf("value %q is not JSON", cell))
			}
			if _, err := datastore.CoerceValue(column, document); err != nil {
				return fail(column.Name, strings.TrimPrefix(err.Error(), "datastore: "))
			}
			// The document, not its bound text: the write binds it again,
			// and a string reaching a json column is a string document.
			values[column.Name] = document
		case datastore.ColumnDecimal, datastore.ColumnDateOnly, datastore.ColumnOptions:
			// Each is text on the wire too, so the engine's own rule reads
			// the cell: a decimal's digits, a calendar day, an allowed value.
			bound, err := datastore.CoerceValue(column, text)
			if err != nil {
				return fail(column.Name, strings.TrimPrefix(err.Error(), "datastore: "))
			}
			values[column.Name] = bound
		default:
			return fail(column.Name, fmt.Sprintf("column has unknown type %q", string(column.Type)))
		}
	}
	for _, column := range targets {
		// An empty cell in a required column reads as no value (a string
		// keeps "" and so has one) and takes the default when there is one.
		// The engine would refuse the row too, but only the first and with
		// no line, so it is caught here per row.
		if _, present := values[column.Name]; !present && column.Required && column.Default == nil {
			return fail(column.Name, "the column is required, but this row leaves it empty")
		}
	}
	return values, nil
}

// csvRecordBlank reports whether a record is a blank line wearing a record's
// clothes: encoding/csv already skips truly empty lines, but a line holding
// only spaces or only delimiters still arrives, and counting it skipped is
// more honest than failing the file over whitespace.
func csvRecordBlank(record []string) bool {
	for _, field := range record {
		if strings.TrimSpace(field) != "" {
			return false
		}
	}
	return true
}

// csvRecordLine is the one-based physical line where a record starts.
// FieldPos panics on an empty record, so a record with no fields reads as
// line zero rather than taking the handler down with it.
func csvRecordLine(reader *csv.Reader, record []string) int {
	if len(record) == 0 {
		return 0
	}
	line, _ := reader.FieldPos(0)
	return line
}

// csvParseBool accepts the spellings the row editor's coercion accepts, so a
// sheet and the dialog agree about what a boolean looks like.
func csvParseBool(text string) (bool, bool) {
	switch strings.ToLower(text) {
	case "true", "1", "yes":
		return true, true
	case "false", "0", "no":
		return false, true
	default:
		return false, false
	}
}

func csvParseDate(text string) (time.Time, error) {
	for _, layout := range csvDateLayouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, errors.New("not a date")
}

// csvParseDetail flattens a csv.ParseError to its bare message: the callers
// already name the line, and the error's own text would repeat it. Bare
// errors pass through untouched.
func csvParseDetail(err error) string {
	var parseErr *csv.ParseError
	if errors.As(err, &parseErr) {
		return parseErr.Err.Error()
	}
	return err.Error()
}
