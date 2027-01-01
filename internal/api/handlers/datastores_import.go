package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/datastore"
)

// The JSON import formats and the asynchronous mode (FEAT-6r663e). Both sit
// on the CSV import's route and share its rules: every record is validated
// before any row is written, the write is one transaction, and the answer is
// the same per-row report. What a JSON body adds is the reader; what async
// adds is that the request answers before the write.

const (
	// importAsyncMaxBodyBytes is the ceiling on an asynchronous import, and
	// so the operation's own body limit: the file is held in memory until
	// its job ends, so the ceiling is what one job can cost the server.
	// Together the files take no more than Datastores.importMemory.
	importAsyncMaxBodyBytes = 16 * 1024 * 1024
	// importBodyReadTimeout gives a large upload time to arrive. The server's
	// default of a few seconds suits a JSON request, not a migration file on
	// an ordinary uplink.
	importBodyReadTimeout = 2 * time.Minute
	// importJobTimeout bounds one background import, so a job that cannot
	// finish ends as failed rather than holding its file for ever.
	importJobTimeout = 30 * time.Minute
	// importConcurrentJobs bounds the imports this process writes at once.
	// The rest wait queued; the per-tenant bound is the engine's.
	importConcurrentJobs = 2
	// importHeldJobs bounds the imports this process holds in memory at
	// once, queued and running together. The per-tenant bound alone lets
	// every tenant of a shared server queue its own files, so the memory
	// they take would grow with the number of tenants; past this count a
	// new job is refused with 429 instead.
	importHeldJobs = 8
)

// The media types the import reads.
const (
	importMediaCSV    = "text/csv"
	importMediaJSON   = "application/json"
	importMediaNDJSON = "application/x-ndjson"
)

// The formats a job records, by the name the API reports.
const (
	importFormatCSV    = "csv"
	importFormatJSON   = "json"
	importFormatNDJSON = "ndjson"
)

// importFormatOf reads Content-Type. No header is CSV, the only format there
// was before; the NDJSON spellings in use (x-ndjson, ndjson, jsonl) all read
// as NDJSON. Anything else is refused rather than guessed at: a guess that
// read JSON as CSV would report every line as a malformed row.
func importFormatOf(contentType string) (string, error) {
	if strings.TrimSpace(contentType) == "" {
		return importFormatCSV, nil
	}
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", huma.NewError(http.StatusUnsupportedMediaType, fmt.Sprintf("Content-Type %q cannot be read; send text/csv, application/json or application/x-ndjson", contentType))
	}
	switch strings.ToLower(media) {
	case importMediaCSV, "application/csv":
		return importFormatCSV, nil
	case importMediaJSON:
		return importFormatJSON, nil
	case importMediaNDJSON, "application/ndjson", "application/jsonl", "application/x-jsonlines":
		return importFormatNDJSON, nil
	default:
		return "", huma.NewError(http.StatusUnsupportedMediaType, fmt.Sprintf("an import reads text/csv, application/json or application/x-ndjson, not %s", media))
	}
}

// importFile is an uploaded file and the table it is for.
//
// Its rows are read from the text again each time they are needed: once to check
// them all, and then as they are written. As values they take many times their
// text, so a small server has room for the file but not for all of them.
type importFile struct {
	format                    string
	body                      []byte
	columns                   []datastore.ColumnDef
	maxValueBytes, maxRecords int
	// zone is that of a date without an offset.
	zone *time.Location
}

// eachImportRow is called for each record of a file, with its line. A record that
// can't be a row has an issue in place of values.
type eachImportRow func(line int, values map[string]any, issue *CSVImportIssue) error

// each reads the file from its start to its end, or to the first error of each,
// and answers how many blank lines it passed over. A file with more records than
// the table may hold can never import, so reading stops at that count.
func (file importFile) each(each eachImportRow) (skipped int, err error) {
	if err := importTextProblem(file.body); err != nil {
		return 0, err
	}
	if file.format == importFormatCSV {
		return eachCSVRow(file.body, file.columns, file.maxValueBytes, file.maxRecords, file.zone, each)
	}
	return eachJSONRow(file.body, file.columns, file.maxValueBytes, file.maxRecords, file.zone, file.format == importFormatNDJSON, each)
}

// importCheck is what reading a file for the first time says about it.
type importCheck struct {
	// records counts the rows of the file, refused ones included.
	records, skipped int
	failed           []CSVImportIssue
}

// check reads the whole file, and reports every row that can't be written. key is
// the column to upsert on, if it has a name.
func (file importFile) check(key datastore.ColumnDef) (importCheck, error) {
	var checked importCheck
	keys := importKeys{column: key.Name, firstLine: map[string]int{}}
	unkeyed := []CSVImportIssue{}
	skipped, err := file.each(func(line int, values map[string]any, issue *CSVImportIssue) error {
		checked.records++
		if issue != nil {
			checked.failed = append(checked.failed, *issue)
		} else if key.Name != "" {
			if issue := keys.issue(line, values); issue != nil {
				unkeyed = append(unkeyed, *issue)
			}
		}
		return nil
	})
	if err != nil {
		return importCheck{}, err
	}
	if key.Name != "" && file.format == importFormatCSV {
		if err := csvHeaderCarries(file.body, key); err != nil {
			return importCheck{}, err
		}
	}
	checked.skipped, checked.failed = skipped, append(checked.failed, unkeyed...)
	return checked, nil
}

// errEnoughRows ends the reading of a file whose reader needs no more of it.
var errEnoughRows = errors.New("no more rows are needed")

// rows are the values of a file that passed its check.
func (file importFile) rows() iter.Seq[map[string]any] {
	return func(yield func(map[string]any) bool) {
		_, _ = file.each(func(_ int, values map[string]any, _ *CSVImportIssue) error {
			if !yield(values) {
				return errEnoughRows
			}
			return nil
		})
	}
}

// line is where in the file the row with this index starts, or 0 without such a row.
func (file importFile) line(index int) (line int) {
	if index < 0 {
		return 0
	}
	_, _ = file.each(func(at int, _ map[string]any, _ *CSVImportIssue) error {
		if index == 0 {
			line = at
			return errEnoughRows
		}
		index--
		return nil
	})
	return line
}

// eachJSONRow reads a JSON array of row objects, or NDJSON with one row object
// per line, and hands each on as the CSV reader does, with the same per-row
// issues. Each row names its own columns, so what a CSV header refuses for the
// whole file (an unknown or reserved column, a required column left out) is
// refused here for the row that does it.
//
// The line is the one a row starts on, in both formats, so a report points at
// the same place an editor does. A JSON array that does not parse is refused
// whole (nothing after the fault can be read); an NDJSON line that does not
// parse is that line's issue, and the other lines are still read.
func eachJSONRow(body []byte, cols []datastore.ColumnDef, maxValueBytes, maxRecords int, zone *time.Location, ndjson bool, each eachImportRow) (skipped int, err error) {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(body)) == 0 {
		return 0, errors.New("the import is empty: send at least one row object, or [] for none")
	}
	records := 0
	read := func(line int, raw []byte) error {
		if records++; records > maxRecords {
			return tooManyImportRecords(maxRecords)
		}
		values, issue := jsonDecodeRow(line, raw, cols, maxValueBytes, zone)
		return each(line, values, issue)
	}
	if ndjson {
		line := 0
		for text := range bytes.SplitSeq(body, []byte("\n")) {
			line++
			if text = bytes.TrimSpace(text); len(text) == 0 {
				// A blank line is spacing, the way a blank CSV line is.
				skipped++
				continue
			}
			if err := read(line, text); err != nil {
				return 0, err
			}
		}
		// The newline after the last row ends that row; it is not a blank
		// line of its own.
		if bytes.HasSuffix(bytes.TrimRight(body, " \t\r"), []byte("\n")) {
			skipped--
		}
		return skipped, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('[') {
		return 0, errors.New("a JSON import is an array of row objects, [{...}, {...}]; for one object per line send application/x-ndjson")
	}
	line, counted := 1, 0
	for decoder.More() {
		start := jsonValueStart(body, int(decoder.InputOffset()))
		line, counted = line+bytes.Count(body[counted:start], []byte("\n")), start
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return 0, fmt.Errorf("the JSON array cannot be read from line %d: %s", line, jsonSyntaxDetail(err))
		}
		if err := read(line, raw); err != nil {
			return 0, err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return 0, fmt.Errorf("the JSON array is not closed: %s", jsonSyntaxDetail(err))
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return 0, errors.New("the JSON array is followed by more content; send one array")
	}
	return 0, nil
}

// tooManyImportRecords refuses a file holding more records than the table
// may ever hold: no import of it can succeed, so it is refused while it is
// read, before the rest of it is held in memory.
func tooManyImportRecords(maxRecords int) error {
	return fmt.Errorf("the file holds more than %d records, the most a data table holds; split it or raise the table's row limit", maxRecords)
}

// jsonValueStart skips the separator and spacing the decoder's offset sits
// in front of, so a row's line is the line its own text starts on.
func jsonValueStart(body []byte, offset int) int {
	for offset < len(body) {
		switch body[offset] {
		case ' ', '\t', '\r', '\n', ',':
			offset++
		default:
			return offset
		}
	}
	return offset
}

// jsonSyntaxDetail keeps the decoder's message and drops Go's type names,
// which mean nothing to whoever wrote the file.
func jsonSyntaxDetail(err error) string {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return syntax.Error()
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "the file ends in the middle of a value"
	}
	return "it is not valid JSON"
}

// jsonDecodeRow validates one row object against the columns, the way
// csvDecodeRecord validates a record: the first fault is the row's issue and
// names its column.
func jsonDecodeRow(line int, raw []byte, cols []datastore.ColumnDef, maxValueBytes int, zone *time.Location) (map[string]any, *CSVImportIssue) {
	fail := func(column, reason string) (map[string]any, *CSVImportIssue) {
		return nil, &CSVImportIssue{Line: line, Column: column, Severity: "blocking", Reason: reason}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fail("", "the line is not valid JSON: "+jsonSyntaxDetail(err))
		}
		return fail("", "a row is a JSON object of column names and values")
	}
	if decoder.More() {
		return fail("", "a line holds one row object; this one holds more")
	}
	if object == nil {
		return fail("", "a row is a JSON object of column names and values, not null")
	}
	values := make(map[string]any, len(object))
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if canonical, reserved := csvReservedColumns[strings.ToLower(name)]; reserved {
			return fail(name, fmt.Sprintf("%q is the system column %q, which is never imported: keep an external id in a unique column and import with upsertOn", name, canonical))
		}
		var column *datastore.ColumnDef
		for index := range cols {
			if strings.EqualFold(cols[index].Name, name) {
				column = &cols[index]
				break
			}
		}
		if column == nil {
			return fail(name, fmt.Sprintf("the table has no column %q", name))
		}
		if _, repeated := values[column.Name]; repeated {
			return fail(column.Name, fmt.Sprintf("the row names column %q twice", column.Name))
		}
		if column.Type == datastore.ColumnFile {
			// null is no file, which the row has anyway; anything else is
			// refused, as a CSV cell is.
			if object[name] != nil {
				return fail(column.Name, fileImportRefusal)
			}
			continue
		}
		value, reason := jsonImportValue(*column, object[name], maxValueBytes, zone)
		if reason != "" {
			return fail(column.Name, reason)
		}
		values[column.Name] = value
	}
	for _, column := range cols {
		// A required column needs a value in the row, or a default to take;
		// null counts as no value, as it does on every other write.
		if column.Required && column.Default == nil && values[column.Name] == nil {
			return fail(column.Name, "the column is required, but this row gives it no value")
		}
	}
	return values, nil
}

// jsonImportValue reads one JSON value for its column. The basic types must
// arrive as their own JSON type, never as a lookalike (a number for a
// string column, the text "true" for a boolean), because a migration that
// silently converts is one nobody can check afterwards. Numbers are read
// exactly: a decimal keeps every digit of its JSON text, and an integer is
// read as an integer, not through a float.
func jsonImportValue(column datastore.ColumnDef, value any, maxValueBytes int, zone *time.Location) (any, string) {
	if value == nil {
		return nil, ""
	}
	if number, ok := value.(json.Number); ok {
		switch column.Type {
		case datastore.ColumnDecimal:
			value = number.String()
		case datastore.ColumnInteger, datastore.ColumnReference:
			if whole, err := number.Int64(); err == nil {
				value = whole
			} else if float, err := number.Float64(); err == nil {
				value = float
			}
		default:
			float, err := number.Float64()
			if err != nil {
				return nil, fmt.Sprintf("value %s is not a number this column can hold", number.String())
			}
			value = float
		}
	}
	mismatch := func(want string) string {
		return fmt.Sprintf("value is %s, but the column holds %s", jsonKind(value), want)
	}
	switch column.Type {
	case datastore.ColumnString:
		text, ok := value.(string)
		if !ok {
			return nil, mismatch("text")
		}
		if size := len(text); size > maxValueBytes {
			return nil, fmt.Sprintf("value is %d bytes, past the maximum %d", size, maxValueBytes)
		}
		return text, ""
	case datastore.ColumnNumber:
		if _, ok := value.(float64); !ok {
			return nil, mismatch("numbers")
		}
	case datastore.ColumnBoolean:
		if _, ok := value.(bool); !ok {
			return nil, mismatch("true or false")
		}
	case datastore.ColumnDate, datastore.ColumnDateOnly, datastore.ColumnOptions:
		text, ok := value.(string)
		if !ok {
			return nil, mismatch("text")
		}
		if column.Type == datastore.ColumnDate {
			if at, err := datastore.ReadDate(text, zone); err == nil {
				value = at
			}
		}
	case datastore.ColumnJSON:
		// A document's own numbers read as the API reads them.
		value = jsonPlainNumbers(value)
		if _, err := datastore.CoerceValue(column, value); err != nil {
			return nil, strings.TrimPrefix(err.Error(), "datastore: ")
		}
		// The document, not its bound text: the write binds it again.
		return value, ""
	}
	bound, err := datastore.CoerceValue(column, value)
	if err != nil {
		return nil, strings.TrimPrefix(err.Error(), "datastore: ")
	}
	return bound, ""
}

// jsonPlainNumbers turns the decoder's json.Number back into float64 inside
// a document, so a json column stores what the row API would have stored.
func jsonPlainNumbers(value any) any {
	switch typed := value.(type) {
	case json.Number:
		if float, err := typed.Float64(); err == nil {
			return float
		}
		return typed.String()
	case map[string]any:
		for key, item := range typed {
			typed[key] = jsonPlainNumbers(item)
		}
	case []any:
		for index, item := range typed {
			typed[index] = jsonPlainNumbers(item)
		}
	}
	return value
}

// jsonKind names a decoded value's JSON type for a refusal.
func jsonKind(value any) string {
	switch value.(type) {
	case string:
		return "text"
	case float64, int64, json.Number:
		return "a number"
	case bool:
		return "true or false"
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	default:
		return "of another type"
	}
}

// DatastoreImportJobResource is an asynchronous import as it stands: its
// state, its counts, and once it has ended, the same per-row report a
// synchronous import answers with.
type DatastoreImportJobResource struct {
	ID          string `json:"id" doc:"The job's identifier, for get-datastore-import"`
	DatastoreID string `json:"datastoreId"`
	State       string `json:"state" enum:"queued,running,succeeded,failed" doc:"queued and running are pending; a succeeded job wrote every row, a failed one wrote none"`
	Format      string `json:"format" enum:"csv,json,ndjson"`
	UpsertOn    string `json:"upsertOn,omitempty" doc:"The unique column each row upserts on, when the import named one"`
	// Records counts what the file holds, refused rows included and blank
	// lines not, so a reader sees the size of the job from the start.
	Records  int              `json:"records" doc:"Rows the file holds, refused ones included and blank lines not"`
	Inserted int              `json:"inserted"`
	Updated  int              `json:"updated"`
	Skipped  int              `json:"skipped" doc:"Blank lines passed over"`
	Failed   []CSVImportIssue `json:"failed" doc:"The rows that kept the file out, each with its line, column and reason; empty while pending and on success"`
	Error    string           `json:"error,omitempty" doc:"Why a failed job wrote nothing"`
	// The times a job was created, started and ended.
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

type getDatastoreImportInput struct {
	ID    string `path:"id" minLength:"1" doc:"Datastore identifier"`
	JobID string `path:"jobId" minLength:"1" doc:"Import job identifier, from import-datastore-rows with async=true"`
}

type getDatastoreImportOutput struct {
	Body DatastoreImportJobResource
}

// importMemory is the memory of the files this process holds, from before one
// arrives to the end of its import. It is process-wide, as importHeld is.
var importMemory struct {
	sync.Mutex
	held int64
}

// takeImportMemory counts a file of so many bytes, until free is called. It
// reports false when the files that are held leave no room for it in most, if
// that is set. One that is larger than that has its turn when no other is held.
func takeImportMemory(bytes, most int64) (free func(), ok bool) {
	importMemory.Lock()
	defer importMemory.Unlock()
	if most > 0 && importMemory.held > 0 && importMemory.held+bytes > most {
		return nil, false
	}
	importMemory.held += bytes
	return sync.OnceFunc(func() {
		importMemory.Lock()
		defer importMemory.Unlock()
		importMemory.held -= bytes
	}), true
}

// smallImport is the size of a file that needs no room of its own.
const smallImport = 1 << 20

type importRoomKey struct{}

// importRoom is the memory that a request's file has.
type importRoom struct {
	free func()
	kept bool
}

// holdImport takes the memory for a file before it arrives, or refuses it.
func (handler *Datastores) holdImport(ctx huma.Context, next func(huma.Context)) {
	holdImportFile(handler.api, handler.importMemory, ctx, next)
}

// holdImportFile is holdImport for any operation that takes a file of up to
// importAsyncMaxBodyBytes, held beside all others in most.
func holdImportFile(api huma.API, most int64, ctx huma.Context, next func(huma.Context)) {
	bytes := int64(importAsyncMaxBodyBytes)
	if length, err := strconv.ParseInt(ctx.Header("Content-Length"), 10, 64); err == nil {
		bytes = min(bytes, max(length, 0))
		// One this small is no more than any other request may bring, and does not
		// wait behind a large one that comes slowly.
		if bytes <= smallImport {
			next(ctx)
			return
		}
	}
	free, ok := takeImportMemory(bytes, most)
	if !ok {
		// Many clients read an answer only once they have sent everything.
		_ = ctx.SetReadDeadline(time.Now().Add(importBodyReadTimeout))
		_, _ = io.Copy(io.Discard, io.LimitReader(ctx.BodyReader(), importAsyncMaxBodyBytes))
		_ = ctx.SetReadDeadline(time.Time{})
		ctx.SetHeader("Retry-After", "10")
		_ = huma.WriteErr(api, ctx, http.StatusTooManyRequests,
			"this server has no room for another file beside the imports under way; nothing was imported, try again when one has finished")
		return
	}
	room := &importRoom{free: free}
	defer func() {
		if !room.kept {
			free()
		}
	}()
	next(arrivingImport{huma.WithValue(ctx, importRoomKey{}, room)})
}

// importStandsStill is for how long a file that others wait for may send nothing. It is
// a variable for tests.
var importStandsStill = 15 * time.Second

// minImportRate is the bytes a second that a file has to make on average once that time
// has passed, so one that sends a byte now and then doesn't keep its room either.
const minImportRate = 16 << 10

// arrivingImport is a request whose file holds room that others may be refused for. It
// ends with a timeout once the file stops coming, and not only after all the time that a
// large one may take.
type arrivingImport struct{ anyRequest }

// anyRequest is huma.Context by a name that leaves room for its method Context.
type anyRequest = huma.Context

func (ctx arrivingImport) BodyReader() io.Reader {
	return &arrivingBody{ctx: ctx.anyRequest, body: ctx.anyRequest.BodyReader(), began: time.Now()}
}

func (ctx arrivingImport) Unwrap() huma.Context { return ctx.anyRequest }

type arrivingBody struct {
	ctx      huma.Context
	body     io.Reader
	began    time.Time
	received int64
}

func (body *arrivingBody) Read(into []byte) (int, error) {
	due := time.Now().Add(importStandsStill)
	for _, most := range []time.Duration{importBodyReadTimeout,
		importStandsStill + time.Duration(body.received)*time.Second/minImportRate} {
		if by := body.began.Add(most); by.Before(due) {
			due = by
		}
	}
	_ = body.ctx.SetReadDeadline(due)
	n, err := body.body.Read(into)
	body.received += int64(n)
	return n, err
}

// startImport records a queued job and hands the file to a
// background runner, answering 202 with the job. Rows refused while decoding
// still make a job: it ends failed with the same report a synchronous import
// would give, so a client polls one way whatever the file holds.
func (handler *Datastores) startImport(ctx context.Context, tenant, datastoreID, keyName string, file importFile, checked importCheck) (*importDatastoreRowsOutput, error) {
	select {
	case importHeld <- struct{}{}:
	default:
		return nil, huma.Error429TooManyRequests(fmt.Sprintf(
			"this server is already holding %d imports; try again when one has finished", importHeldJobs))
	}
	job, err := handler.store.CreateImportJob(ctx, tenant, datastoreID, datastore.ImportJobSpec{
		Format: file.format, UpsertOn: keyName, Records: checked.records,
	})
	if err != nil {
		<-importHeld
		var busy *datastore.ImportJobsBusyError
		if errors.As(err, &busy) {
			return nil, huma.Error429TooManyRequests(strings.TrimPrefix(busy.Error(), "datastore: "))
		}
		return nil, handler.problem(ctx, err)
	}
	// The request's context ends with the response; the job's must not. Its
	// values (the request id the logs carry) are kept, its cancellation is
	// not, and its own deadline bounds the work instead.
	background, cancel := context.WithTimeout(context.WithoutCancel(ctx), importJobTimeout)
	// The request's buffer is used again for another request.
	file.body = bytes.Clone(file.body)
	free := func() {}
	if room, ok := ctx.Value(importRoomKey{}).(*importRoom); ok {
		room.kept, free = true, room.free
	}
	go func() {
		defer func() { <-importHeld }()
		defer free()
		defer cancel()
		handler.runImport(background, tenant, datastoreID, job.ID, keyName, file, checked)
	}()
	return &importDatastoreRowsOutput{Status: http.StatusAccepted, Body: importJobResource(job)}, nil
}

// importSlots is the semaphore every background import of this process
// shares: process-wide, not per handler, because the cost it bounds (memory
// and a write transaction held open) is the process's.
var importSlots = make(chan struct{}, importConcurrentJobs)

// importHeld counts the jobs this process holds, from the request that
// accepts one to the end of its runner, process-wide for the same reason.
var importHeld = make(chan struct{}, importHeldJobs)

// runImport is one job's background work: wait for a slot, then either end
// the job with the rows refused while decoding, or write the rows in one
// transaction that also records the success. Every way out ends the job,
// a panic included, and a heartbeat runs the whole time so a reader can tell
// a slow job from one whose server went away.
func (handler *Datastores) runImport(ctx context.Context, tenant, datastoreID, jobID, keyName string, file importFile, checked importCheck) {
	fail := func(outcome datastore.ImportJobOutcome) {
		// The job's own context may be what ended it, and the failure still
		// has to be recorded.
		record, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		outcome.Skipped = checked.skipped
		if err := handler.store.FailImportJob(record, tenant, jobID, outcome); err != nil {
			slog.ErrorContext(ctx, "import job outcome not recorded", slog.String("job", jobID), slog.String("error", err.Error()))
		}
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.ErrorContext(ctx, "import job panicked", slog.String("job", jobID), slog.Any("panic", recovered))
			fail(datastore.ImportJobOutcome{Error: "the import failed unexpectedly; no rows were written"})
		}
	}()
	beating, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		ticker := time.NewTicker(datastore.ImportJobHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-beating.Done():
				return
			case <-ticker.C:
				_ = handler.store.HeartbeatImportJob(beating, tenant, jobID)
			}
		}
	}()

	select {
	case importSlots <- struct{}{}:
		defer func() { <-importSlots }()
	case <-ctx.Done():
		fail(datastore.ImportJobOutcome{Error: "the import waited too long for its turn; no rows were written"})
		return
	}
	if err := handler.store.StartImportJob(ctx, tenant, jobID); err != nil {
		fail(datastore.ImportJobOutcome{Error: "the import could not start; no rows were written"})
		return
	}
	if len(checked.failed) > 0 {
		report, _ := json.Marshal(checked.failed)
		fail(datastore.ImportJobOutcome{Issues: report, Error: fmt.Sprintf("%d rows were refused; no rows were written", len(checked.failed))})
		return
	}
	if _, err := handler.store.RunImportJob(ctx, tenant, datastoreID, jobID, keyName, file.rows(), checked.skipped); err != nil {
		message, internal := importRefusalMessage(ctx, err, file)
		outcome := datastore.ImportJobOutcome{Error: message}
		if internal {
			// The job's reader sees the generic message; the cause, which
			// names physical tables, stays in the server's log.
			slog.ErrorContext(ctx, "import job write failed", slog.String("job", jobID), slog.String("error", err.Error()))
		} else if issue := importRefusalIssue(confineReferenceError(ctx, err), file); issue != nil {
			report, _ := json.Marshal([]CSVImportIssue{*issue})
			outcome.Issues = report
		}
		fail(outcome)
	}
}

// importRefusalIssue is the refused row of a batch write as a report entry,
// when the engine names the row.
func importRefusalIssue(err error, file importFile) *CSVImportIssue {
	var rowErr *datastore.BatchRowError
	if !errors.As(err, &rowErr) {
		return nil
	}
	line := file.line(rowErr.Index)
	if line == 0 {
		return nil
	}
	column := ""
	var required *datastore.RequiredValueError
	var dangling *datastore.ReferenceError
	var repeat *datastore.UniqueViolationError
	switch {
	case errors.As(err, &required):
		column = required.Column
	case errors.As(err, &dangling):
		column = dangling.Column
	case errors.As(err, &repeat):
		column = repeat.Column
	}
	return &CSVImportIssue{
		Line: line, Column: column, Severity: "blocking",
		Reason: strings.TrimPrefix(rowErr.Err.Error(), "datastore: "),
	}
}

// GetImport reads one import job of the datastore. The job is the tenant's
// and the table's: any other pair, and any table an embed session is not
// bound to, reads as not found.
func (handler *Datastores) GetImport(ctx context.Context, input *getDatastoreImportInput) (*getDatastoreImportOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("datastore storage unavailable")
	}
	if err := handler.ownsDatastore(ctx, input.ID); err != nil {
		return nil, err
	}
	tenant := handler.tenants.Resolve(ctx).ID
	job, err := handler.store.GetImportJob(ctx, tenant, input.ID, input.JobID)
	if errors.Is(err, datastore.ErrImportJobNotFound) {
		return nil, huma.Error404NotFound("import job not found")
	}
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	return &getDatastoreImportOutput{Body: importJobResource(job)}, nil
}

func importJobResource(job *datastore.ImportJob) DatastoreImportJobResource {
	resource := DatastoreImportJobResource{
		ID: job.ID, DatastoreID: job.DatastoreID, State: job.State, Format: job.Format, UpsertOn: job.UpsertOn,
		Records: job.Records, Inserted: job.Inserted, Updated: job.Updated, Skipped: job.Skipped,
		Failed: []CSVImportIssue{}, Error: job.Error,
		CreatedAt: job.CreatedAt, StartedAt: job.StartedAt, FinishedAt: job.FinishedAt,
	}
	if len(job.Issues) > 0 {
		var issues []CSVImportIssue
		if err := json.Unmarshal(job.Issues, &issues); err == nil && issues != nil {
			resource.Failed = issues
		}
	}
	return resource
}
