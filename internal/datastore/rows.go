package datastore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/atcommit"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// This file is the row store (FEAT-nrfg6e): insert, get, list, update,
// upsert, delete and clear over the physical tables the engine creates.
// Every read projects the catalogue's live columns by name — never SELECT
// * — so a physically present but deleted column can never leak into an
// output shape. Every write resolves its columns against the catalogue
// before composing SQL, and every value binds as a ? placeholder.
//
// Upsert is one statement when the filter addresses a row by id
// (INSERT ... ON CONFLICT (id) DO UPDATE); every other filter stays
// read-then-write. No path takes a row lock: see concurrency.go for the
// rules.

// Row is one datastore row: the system id, createdAt and updatedAt plus one
// entry per live user column. Values are normalised on read — numbers as
// float64, booleans as bool, dates as time.Time — whatever the driver
// stored.
type Row map[string]any

// DryRunState tags the rows of a dry-run pair: the fourth reserved name
// beside id, createdAt and updatedAt. It is wire-only, never physical.
const DryRunState = "dryRunState"

var (
	// ErrRowNotFound reports a Get for an id the table does not hold.
	ErrRowNotFound = errors.New("datastore: row not found")
	// ErrInvalidRowCursor reports a List cursor this encoder did not issue.
	ErrInvalidRowCursor = errors.New("datastore: invalid row cursor")
)

// DryRunPair is the before and after image of one row a dry run would
// touch. Both images carry DryRunState ("before"/"after"). A delete's After
// is a tombstone holding only the id and the tag; an upsert-that-inserts
// has a nil Before.
type DryRunPair struct {
	Before Row
	After  Row
}

// UpdateResult is the outcome of an Update: Matched rows, their committed
// after-images in Rows, or — when dryRun is set — the computed Pairs with
// the table left byte-identical.
type UpdateResult struct {
	Matched int64
	Rows    []Row
	Pairs   []DryRunPair
}

// DeleteResult is the outcome of a Delete: the committed before-images in
// Rows, or the computed Pairs when dryRun is set.
type DeleteResult struct {
	Deleted int64
	Rows    []Row
	Pairs   []DryRunPair
}

// UpsertResult is the outcome of an Upsert. Inserted tells whether the
// filter matched nothing and a row was inserted (or would be, on dry run).
type UpsertResult struct {
	Inserted bool
	Matched  int64
	Rows     []Row
	Pairs    []DryRunPair
}

// checkSchemaVersion refuses row operations on a datastore the engine must
// not serve: ahead of the version it serves (this build is too old, naming
// both versions) or behind it (the fleet migration has not reached it yet).
// Each refusal names both versions; every other datastore keeps serving. The
// target is the engine's own schemaVersion, the same value Create stamps and
// the fleet runner migrates towards, so the three cannot disagree.
func checkSchemaVersion(dsID string, version, target int) error {
	if version > target {
		return fmt.Errorf("datastore: %s is at schema version %d but this build knows version %d", dsID, version, target)
	}
	if version < target {
		return fmt.Errorf("datastore: %s is at schema version %d, want %d: the datastore fleet migration has not reached it yet (boot runs it; GET /api/v1/ready reports what is outstanding)",
			dsID, version, target)
	}
	return nil
}

// gatedLookup resolves the catalogue row, its live columns and its physical
// table, refusing unknown datastores and wrong-version ones before any row
// SQL is composed.
func (e *Engine) gatedLookup(ctx context.Context, tenantID, dsID string) (*datastoreModel, []ColumnDef, string, error) {
	row, cols, err := e.lookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, nil, "", err
	}
	if row == nil {
		return nil, nil, "", fmt.Errorf("datastore: unknown datastore %q", dsID)
	}
	if err := checkSchemaVersion(dsID, row.SchemaVersion, e.schemaVersion); err != nil {
		return nil, nil, "", err
	}
	return row, cols, PhysicalTableName(e.prefix, row.Surrogate), nil
}

// projectColumns is the explicit read list: the system id first, the live
// user columns in catalogue order, then the timestamps. Reads never use
// SELECT * — see the package note above.
func projectColumns(cols []ColumnDef) []string {
	names := make([]string, 0, len(cols)+3)
	names = append(names, "id")
	for _, col := range cols {
		names = append(names, col.Name)
	}
	names = append(names, "createdAt", "updatedAt")
	return names
}

// quotedProjection is projectColumns quoted for the dialect: the read list
// every SELECT-like statement returns.
func quotedProjection(dialect string, cols []ColumnDef) string {
	names := projectColumns(cols)
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, quoteIdent(dialect, name))
	}
	return strings.Join(quoted, ",")
}

// CoerceValue checks one value against a column the way every write does and
// returns it in the form the write binds, for a caller that validates a whole
// batch before handing it to the engine (the CSV and JSON imports). Nil stays
// nil; required is a row rule and is not checked here.
func CoerceValue(col ColumnDef, value any) (any, error) {
	return coerceColumnValue(col, value)
}

// finiteNumber refuses NaN and the infinities for a number column. Both bind
// (SQLite turns NaN into NULL, PostgreSQL keeps both), but no JSON encoder can
// write them, so one stored infinity made every listing of its table fail.
// CSV import could store one; this refuses one from every writer that binds
// a value. Increment adds in SQL, so a sum past float64's range is not
// caught here.
func finiteNumber(column string, value float64) (any, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, fmt.Errorf("datastore: column %q is a number, got %v", column, value)
	}
	if value == 0 {
		return 0.0, nil // PostgreSQL would keep the sign of -0, which SQLite does not.
	}
	return value, nil
}

// coerceColumnValue maps a caller-supplied value to the driver's bind type
// for the column. Nil stays nil (NULL). Anything else must fit the wire
// type; a mismatch is an error, never a silent format.
func coerceColumnValue(col ColumnDef, value any) (any, error) {
	// A file cell is written only by an upload or a clear (files.go), so a
	// value for one — null too, which would orphan its file — is refused
	// on every row write rather than bound.
	if col.Type == ColumnFile {
		return nil, &FileValueError{Column: col.Name}
	}
	if value == nil {
		return nil, nil
	}
	switch col.Type {
	case ColumnString:
		switch v := value.(type) {
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		case time.Time:
			// As an expression writes a date into a text.
			return v.Format("2006-01-02T15:04:05.000-07:00"), nil
		default:
			return nil, fmt.Errorf("datastore: column %q is a string, got %T", col.Name, value)
		}
	case ColumnNumber:
		switch v := value.(type) {
		case float64:
			return finiteNumber(col.Name, v)
		case float32:
			return finiteNumber(col.Name, float64(v))
		case int:
			return float64(v), nil
		case int8:
			return float64(v), nil
		case int16:
			return float64(v), nil
		case int32:
			return float64(v), nil
		case int64:
			return float64(v), nil
		case uint:
			return float64(v), nil
		case uint8:
			return float64(v), nil
		case uint16:
			return float64(v), nil
		case uint32:
			return float64(v), nil
		case uint64:
			return float64(v), nil
		default:
			return nil, fmt.Errorf("datastore: column %q is a number, got %T", col.Name, value)
		}
	case ColumnBoolean:
		switch v := value.(type) {
		case bool:
			return v, nil
		case int:
			return v != 0, nil
		case int64:
			return v != 0, nil
		default:
			return nil, fmt.Errorf("datastore: column %q is a boolean, got %T", col.Name, value)
		}
	case ColumnDate:
		switch v := value.(type) {
		case time.Time:
			return storableDate(col.Name, v)
		case string:
			return parseDateValue(col.Name, v)
		case []byte:
			return parseDateValue(col.Name, string(v))
		default:
			return nil, fmt.Errorf("datastore: column %q is a date, got %T", col.Name, value)
		}
	case ColumnInteger:
		return coerceInteger(col.Name, value)
	case ColumnDecimal:
		return coerceDecimal(col.Name, value)
	case ColumnDateOnly:
		return coerceDateOnly(col.Name, value)
	case ColumnOptions:
		return coerceOption(col, value)
	case ColumnJSON:
		return CanonicalJSON(col.Name, value)
	case ColumnReference:
		return coerceReference(col.Name, value)
	default:
		return nil, fmt.Errorf("datastore: unknown column type %q for column %q", string(col.Type), col.Name)
	}
}

// coerceIntID binds the system id column as an integer.
func coerceIntID(value any) (int64, error) {
	switch v := value.(type) {
	case int:
		return int64(v), nil
	case int8:
		return int64(v), nil
	case int16:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case int64:
		return v, nil
	case uint:
		return int64(v), nil
	case uint32:
		return int64(v), nil
	case uint64:
		if v > ^uint64(0)>>1 {
			return 0, fmt.Errorf("id %d overflows int64", v)
		}
		return int64(v), nil
	case float64:
		if v != float64(int64(v)) {
			return 0, fmt.Errorf("id %v is not an integer", v)
		}
		return int64(v), nil
	case string:
		id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("id %q is not an integer", v)
		}
		return id, nil
	default:
		return 0, fmt.Errorf("got %T", value)
	}
}

var dateLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04",
	"2006-01-02T15:04",
	"2006-01-02",
}

// ReadDate reads a date in the forms that a date column takes. One without an offset is
// read in the zone given, or in UTC as a column by itself does.
func ReadDate(text string, zone *time.Location) (time.Time, error) {
	if zone == nil {
		zone = time.UTC
	}
	for _, layout := range dateLayouts {
		if got, err := time.ParseInLocation(layout, text, zone); err == nil {
			return got, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date", text)
}

func parseDateValue(column, raw string) (time.Time, error) {
	got, err := parseDateText(column, raw)
	if err != nil {
		return time.Time{}, err
	}
	return storableDate(column, got)
}

func parseDateText(column, raw string) (time.Time, error) {
	got, err := ReadDate(raw, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("datastore: column %q value %q is not a date", column, raw)
	}
	return got, nil
}

// inJSONYears reports whether a time can be written as JSON, which has four
// digits for the year.
func inJSONYears(t time.Time) bool {
	year := t.UTC().Year()
	return year >= 0 && year <= 9999
}

// storableDate is a date as it is bound: in UTC, and inside the years a read
// can answer with. The last hours of 9999 west of Greenwich, which is what
// .NET's largest date gives, are in 10000 there, and one of them kept a whole
// table from being listed.
func storableDate(column string, t time.Time) (time.Time, error) {
	if !inJSONYears(t) {
		return time.Time{}, fmt.Errorf("datastore: column %q takes a date in the years 0000 to 9999 in UTC, and %s is outside them", column, t.Format(time.RFC3339))
	}
	if t.Nanosecond() >= 999_500_000 {
		// PostgreSQL keeps milliseconds and rounds to them, so the last moment of a
		// day, 23:59:59.999999, was the next day.
		t = t.Truncate(time.Millisecond)
	}
	return t.UTC(), nil
}

// canonicalValues resolves caller-supplied keys against the catalogue's live
// columns before any SQL is composed. Unknown names and reserved system
// names are errors; matching is case-insensitive and the catalogue's
// canonical spelling is what gets quoted and bound. Of several errors the same one
// is answered each time: a name before a value, and values in the table's order.
func canonicalValues(cols []ColumnDef, values map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(values))
	for key, value := range values {
		index, err := columnNamed(cols, key)
		if err == nil {
			out[cols[index].Name], err = coerceColumnValue(cols[index], value)
		}
		if err != nil {
			return nil, firstFault(cols, values)
		}
	}
	return out, nil
}

// columnNamed is the place of the column a caller names.
func columnNamed(cols []ColumnDef, key string) (int, error) {
	for index := range cols {
		if strings.EqualFold(cols[index].Name, key) {
			return index, nil
		}
	}
	if canonical, reserved := reservedColumns[strings.ToLower(key)]; reserved {
		return 0, fmt.Errorf("datastore: column name %q is reserved (reserved word %q)", key, canonical)
	}
	return 0, fmt.Errorf("datastore: unknown column %q", key)
}

// firstFault is the error of values that have one or more.
func firstFault(cols []ColumnDef, values map[string]any) error {
	fault, place := error(nil), len(cols)
	for _, key := range slices.Sorted(maps.Keys(values)) {
		index, err := columnNamed(cols, key)
		if err != nil {
			return err
		}
		if _, err := coerceColumnValue(cols[index], values[key]); err != nil && index < place {
			fault, place = err, index
		}
	}
	return fault
}

// scanRows drains sql rows into normalised Row values. Raw driver values
// differ per driver — SQLite booleans arrive as 0/1, datetimes as strings —
// so every column is normalised by its catalogue type here, once.
func scanRows(sqlRows *sql.Rows, cols []ColumnDef) ([]Row, error) {
	return scanRowsCounted(sqlRows, cols, nil)
}

// scanRowsCounted is scanRows that shows each row to count before it is kept.
func scanRowsCounted(sqlRows *sql.Rows, cols []ColumnDef, count *rowCount) ([]Row, error) {
	defer sqlRows.Close()
	names, err := sqlRows.Columns()
	if err != nil {
		return nil, fmt.Errorf("datastore: read row columns: %w", err)
	}
	byName := map[string]ColumnDef{}
	for _, col := range cols {
		byName[col.Name] = col
	}
	var out []Row
	for sqlRows.Next() {
		holders := make([]any, len(names))
		for i := range holders {
			var v any
			holders[i] = &v
		}
		if err := sqlRows.Scan(holders...); err != nil {
			return nil, fmt.Errorf("datastore: scan row: %w", err)
		}
		row := Row{}
		for i, name := range names {
			raw := *(holders[i].(*any))
			row[name] = normaliseValue(name, byName[name], raw)
			if count != nil {
				count.cell(name, byName[name], raw, row[name])
			}
		}
		if count != nil {
			if err := count.row(len(row)); err != nil {
				return nil, err
			}
		}
		out = append(out, row)
	}
	if err := sqlRows.Err(); err != nil {
		return nil, fmt.Errorf("datastore: read rows: %w", err)
	}
	return out, nil
}

// normaliseValue maps one raw driver value to the Go value the row carries.
// Unknown names (the system id and timestamps) are handled by name; user
// columns by catalogue type; nil stays nil.
func normaliseValue(name string, col ColumnDef, raw any) any {
	if raw == nil {
		return nil
	}
	switch name {
	case "id":
		id, err := coerceIntID(deref(raw))
		if err != nil {
			return raw
		}
		return id
	case "createdAt", "updatedAt":
		if t, ok := deref(raw).(time.Time); ok {
			return t
		}
		if t, err := parseDateValue(name, stringOf(raw)); err == nil {
			return t
		}
		return raw
	}
	switch col.Type {
	case ColumnString:
		return stringOf(raw)
	case ColumnNumber:
		return floatOf(raw)
	case ColumnBoolean:
		return boolOf(raw)
	case ColumnDate:
		if t, ok := deref(raw).(time.Time); ok {
			if !inJSONYears(t) {
				// Stored before such dates were refused. As text it leaves
				// the rest of the table readable.
				return t.UTC().Format(time.RFC3339Nano)
			}
			return t
		}
		if t, err := parseDateValue(name, stringOf(raw)); err == nil {
			return t
		}
		return raw
	default:
		if value, ok := normaliseTyped(col, raw); ok {
			return value
		}
		return raw
	}
}

func deref(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}

func stringOf(v any) string {
	switch v := deref(v).(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func floatOf(v any) any {
	switch v := deref(v).(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int8:
		return float64(v)
	case int16:
		return float64(v)
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case uint:
		return float64(v)
	case uint32:
		return float64(v)
	case uint64:
		return float64(v)
	case []byte:
		if f, err := strconv.ParseFloat(string(v), 64); err == nil {
			return f
		}
		return v
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
		return v
	default:
		return v
	}
}

func boolOf(v any) any {
	switch v := deref(v).(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	case float64:
		return v != 0
	case string:
		if v == "1" || strings.EqualFold(v, "true") {
			return true
		}
		if v == "0" || strings.EqualFold(v, "false") {
			return false
		}
		return v
	default:
		return v
	}
}

// selectProjection runs a SELECT over the explicit column list and returns
// normalised rows.
func (e *Engine) selectProjection(ctx context.Context, dialect, table string, cols []ColumnDef, suffix string, args ...any) ([]Row, error) {
	statement := "SELECT " + quotedProjection(dialect, cols) + " FROM " + quoteIdent(dialect, table) + suffix
	read := func(count *rowCount) ([]Row, error) {
		e.emit(statement)
		sqlRows, err := e.db.WithContext(ctx).Raw(statement, args...).Rows()
		if err != nil {
			return nil, fmt.Errorf("datastore: select rows: %w", err)
		}
		return scanRowsCounted(sqlRows, cols, count)
	}
	if !runmemory.Gathering(ctx) {
		return read(nil)
	}
	return e.readForStep(ctx, dialect, table, cols, suffix, args, read)
}

// Insert writes one row and reads it back: the id auto-increments from 1
// and both timestamps arrive set by the database. Keys must be live user
// columns; system names are refused with the reserved-word error.
func (e *Engine) Insert(ctx context.Context, tenantID, dsID string, values map[string]any) (Row, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	bound, err := canonicalValues(cols, values)
	if err != nil {
		return nil, err
	}
	if err := checkRequired(cols, bound, true); err != nil {
		return nil, err
	}
	// Both bounds refuse before any value is bound to SQL: the byte bound is
	// free to check, and the row probe stops at the limit-th row rather than
	// scanning the table behind SQLite's single connection.
	if err := e.checkValues(bound); err != nil {
		return nil, err
	}
	if err := e.checkRowReferences(ctx, tenantID, dsID, cols, bound); err != nil {
		return nil, err
	}
	limits, err := e.limitsFor(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if err := e.checkRowLimit(ctx, table, limits.MaxRowsPerDatastore); err != nil {
		return nil, err
	}
	dialect := e.dialect()
	statement, args := insertStatement(dialect, table, cols, bound)
	// RETURNING carries the whole read projection, not just the id, and the
	// row is scanned from that output: the readback must be the row this call
	// wrote. The SQLite path used to follow the INSERT with a second checkout
	// running SELECT last_insert_rowid() (per-connection state, so another
	// worker's INSERT could win the race between the two checkouts), and the
	// id-only form still re-selected the row afterwards, which left the same
	// gap open for the row's values: a neighbour's write landing between the
	// INSERT and that SELECT came back as the inserted row.
	statement += " RETURNING " + quotedProjection(dialect, cols)
	e.emit(statement)
	var row Row
	insert := func(db *gorm.DB) error {
		sqlRows, err := db.Raw(statement, args...).Rows()
		if err != nil {
			return fmt.Errorf("datastore: insert row: %w", err)
		}
		rows, err := scanRows(sqlRows, cols)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errors.New("datastore: insert row: the statement returned no row")
		}
		row = rows[0]
		return nil
	}
	db := e.db.WithContext(ctx)
	if atcommit.Wanted(ctx) {
		var recording error
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := insert(tx); err != nil {
				return err
			}
			recording = atcommit.Run(ctx, tx, row)
			return recording
		})
		if recording != nil {
			return nil, recording
		}
	} else {
		err = insert(db)
	}
	if err != nil {
		return nil, e.writeViolation(err, dsID, table, cols)
	}
	return row, nil
}

// insertStatement builds the INSERT for one row of canonical values, in
// column order, without a RETURNING clause.
func insertStatement(dialect, table string, cols []ColumnDef, bound map[string]any) (string, []any) {
	names := make([]string, 0, len(bound))
	placeholders := make([]string, 0, len(bound))
	args := make([]any, 0, len(bound))
	for _, col := range cols {
		value, ok := bound[col.Name]
		if !ok {
			continue
		}
		names = append(names, quoteIdent(dialect, col.Name))
		placeholders = append(placeholders, "?")
		args = append(args, value)
	}
	statement := "INSERT INTO " + quoteIdent(dialect, table)
	if len(names) > 0 {
		statement += " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(placeholders, ",") + ")"
	} else {
		statement += " DEFAULT VALUES"
	}
	return statement, args
}

// BatchRowError names which row of an InsertAll batch was refused. Nothing
// from the batch was written when it is returned.
type BatchRowError struct {
	Index int
	Err   error
}

func (e *BatchRowError) Error() string {
	return fmt.Sprintf("row %d: %s", e.Index+1, e.Err.Error())
}

func (e *BatchRowError) Unwrap() error { return e.Err }

// InsertAll writes every row in one transaction, so a batch lands whole or
// not at all: a refused row (a unique clash, an oversized value, a type the
// column cannot hold) rolls back the rows before it and comes back as a
// BatchRowError naming its index. The row ceiling is checked for the whole
// batch inside the same transaction, so a batch that would cross it is
// refused before any row is written. It answers how many rows it wrote.
func (e *Engine) InsertAll(ctx context.Context, tenantID, dsID string, rows []map[string]any) (int, error) {
	return e.InsertEach(ctx, tenantID, dsID, slices.Values(rows))
}

// InsertEach is InsertAll for rows that are made one at a time, so that a large
// batch is never in memory whole. It goes through them twice, and they must be the
// same both times.
func (e *Engine) InsertEach(ctx context.Context, tenantID, dsID string, rows iter.Seq[map[string]any]) (int, error) {
	return e.insertEach(ctx, tenantID, dsID, rows, nil)
}

// batchCommitHook runs as the last statement of a batch write's transaction,
// with the batch's counts, so what it records commits with the rows or not
// at all. An import job writes its success through one.
type batchCommitHook func(tx *gorm.DB, count KeyedUpsertCount) error

func (e *Engine) insertEach(ctx context.Context, tenantID, dsID string, rows iter.Seq[map[string]any], onCommit batchCommitHook) (int, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return 0, err
	}
	batch, err := e.checkBatch(ctx, tenantID, dsID, cols, rows, func(values map[string]any) (map[string]any, error) {
		bound, err := canonicalValues(cols, values)
		if err != nil {
			return nil, err
		}
		if err := checkRequired(cols, bound, true); err != nil {
			return nil, err
		}
		return bound, e.checkValues(bound)
	})
	if err != nil || batch.size == 0 {
		return 0, err
	}
	limits, err := e.limitsFor(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	dialect := e.dialect()
	err = e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := e.checkRowRoom(tx, table, limits.MaxRowsPerDatastore, batch.size); err != nil {
			return err
		}
		if err := batch.each(func(values map[string]any) error {
			statement, args := insertStatement(dialect, table, cols, values)
			e.emit(statement)
			if err := tx.Exec(statement, args...).Error; err != nil {
				return e.writeViolation(fmt.Errorf("datastore: insert row: %w", err), dsID, table, cols)
			}
			return nil
		}); err != nil {
			return err
		}
		if onCommit != nil {
			return onCommit(tx, KeyedUpsertCount{Inserted: batch.size})
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return batch.size, nil
}

// checkedBatch is a batch of rows that passed every check that needs no write.
type checkedBatch struct {
	size int
	rows iter.Seq[map[string]any]
	bind func(values map[string]any) (map[string]any, error)
}

// checkBatch goes through the rows once. bind checks one and makes the values
// that are written of it.
func (e *Engine) checkBatch(ctx context.Context, tenantID, dsID string, cols []ColumnDef, rows iter.Seq[map[string]any], bind func(values map[string]any) (map[string]any, error)) (checkedBatch, error) {
	batch, wanted := checkedBatch{rows: rows, bind: bind}, wantedReferences{}
	for values := range rows {
		bound, err := bind(values)
		if err != nil {
			return checkedBatch{}, &BatchRowError{Index: batch.size, Err: err}
		}
		wanted.add(cols, batch.size, bound)
		batch.size++
	}
	return batch, e.checkReferences(ctx, tenantID, dsID, cols, wanted)
}

// each hands every row to write, which writes it. An error is the row's.
func (batch checkedBatch) each(write func(values map[string]any) error) error {
	index := 0
	for values := range batch.rows {
		bound, err := batch.bind(values)
		if err == nil {
			err = write(bound)
		}
		if err != nil {
			return &BatchRowError{Index: index, Err: err}
		}
		index++
	}
	if index != batch.size {
		return fmt.Errorf("datastore: a batch of %d rows had %d when they were written", batch.size, index)
	}
	return nil
}

// Get returns one row by id.
func (e *Engine) Get(ctx context.Context, tenantID, dsID string, id int64) (Row, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	rows, err := e.selectProjection(ctx, e.dialect(), table, cols, " WHERE "+quoteIdent(e.dialect(), "id")+" = ?", id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: %d in %s", ErrRowNotFound, id, dsID)
	}
	return rows[0], nil
}

// List returns one page of rows in id order, or in the query's sort order
// with id as the final tiebreaker. The cursor pins the last row seen (its id,
// plus its sorted values when sorted), so a row inserted while a client pages
// lands either before the page already read or after it, never shifting rows
// onto it. ReturnAll ignores the cursor and the limit and returns every
// matching row with no next cursor; otherwise the limit is clamped to
// MaxRowPageSize and the page carries a next cursor exactly when another row
// exists.
func (e *Engine) List(ctx context.Context, tenantID, dsID string, q RowQuery) (RowPage, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return RowPage{}, err
	}
	dialect := e.dialect()
	clause, args, err := buildFilterClause(dialect, cols, q.Filter)
	if err != nil {
		return RowPage{}, err
	}
	keys, endsOnID, err := resolveSortKeys(cols, q.Sort)
	if err != nil {
		return RowPage{}, err
	}
	keep, err := resolveSelect(cols, q.Select)
	if err != nil {
		return RowPage{}, err
	}
	orderBy := orderByClause(dialect, keys, endsOnID)
	if q.ReturnAll {
		rows, err := e.selectProjection(ctx, dialect, table, cols, clause+orderBy, args...)
		if err != nil {
			return RowPage{}, err
		}
		if rows == nil {
			rows = []Row{}
		}
		applySelect(rows, keep)
		return RowPage{Rows: rows}, nil
	}
	if q.Cursor != "" {
		var predicate string
		var predArgs []any
		if len(keys) == 0 {
			after, err := decodeRowCursor(q.Cursor)
			if err != nil {
				return RowPage{}, err
			}
			predicate, predArgs = quoteIdent(dialect, "id")+" > ?", []any{after}
		} else {
			values, afterID, err := decodeSortedCursor(q.Cursor, keys)
			if err != nil {
				return RowPage{}, err
			}
			predicate, predArgs = keysetPredicate(dialect, keys, endsOnID, values, afterID)
		}
		if clause == "" {
			clause = " WHERE " + predicate
		} else {
			// buildFilterClause parenthesises the filter, so an OR filter
			// cannot swallow the keyset predicate.
			clause += " AND " + predicate
		}
		args = append(args, predArgs...)
	}
	limit := clampRowLimit(q)
	// Read one extra row to learn whether another page exists without a
	// second COUNT query over the same predicate.
	rows, err := e.selectProjection(ctx, dialect, table, cols,
		clause+orderBy+" LIMIT ?", append(args, limit+1)...)
	if err != nil {
		return RowPage{}, err
	}
	page := RowPage{Rows: rows}
	if len(rows) > limit {
		last := rows[limit-1]
		if len(keys) == 0 {
			page.NextCursor = encodeRowCursor(last["id"].(int64))
		} else {
			cursor, err := encodeSortedCursor(keys, last)
			if err != nil {
				return RowPage{}, err
			}
			page.NextCursor = cursor
		}
		page.Rows = rows[:limit]
	}
	if page.Rows == nil {
		page.Rows = []Row{}
	}
	applySelect(page.Rows, keep)
	return page, nil
}

// matchIDsAndRows returns the ids and full rows matching the filter, in id
// order. Update, upsert and delete share it so the dry-run before-images
// and the committed after-images come from one predicate.
func (e *Engine) matchIDsAndRows(ctx context.Context, dialect, table string, cols []ColumnDef, filter *Filter) ([]Row, error) {
	clause, args, err := buildFilterClause(dialect, cols, filter)
	if err != nil {
		return nil, err
	}
	return e.selectProjection(ctx, dialect, table, cols,
		clause+" ORDER BY "+quoteIdent(dialect, "id")+" ASC", args...)
}

// matchIDs is matchIDsAndRows for the ids alone.
func (e *Engine) matchIDs(ctx context.Context, dialect, table string, cols []ColumnDef, filter *Filter) ([]int64, error) {
	clause, args, err := buildFilterClause(dialect, cols, filter)
	if err != nil {
		return nil, err
	}
	id := quoteIdent(dialect, "id")
	statement := "SELECT " + id + " FROM " + quoteIdent(dialect, table) + clause + " ORDER BY " + id + " ASC"
	e.emit(statement)
	var ids []int64
	if err := e.db.WithContext(ctx).Raw(statement, args...).Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("datastore: select ids: %w", err)
	}
	return ids, nil
}

// stampNow is the updatedAt bump writers apply on write: database-set, per
// dialect, and strictly increasing per row. SQLite resolves to milliseconds
// rather than CURRENT_TIMESTAMP's whole seconds, and both dialects take the
// greater of the wall clock and one millisecond past the row's current
// stamp. A stamp that can repeat cannot tell two writes in one millisecond
// apart, which would let an optimistic precondition accept a stale write and
// let a compare-and-swap retry loop lose updates. The cost is that under a
// sustained burst above about a thousand writes a second to one row,
// updatedAt runs ahead of the wall clock by the length of the burst. The
// column is qualified with the table name because ON CONFLICT DO UPDATE sees
// both the target row and excluded, and an unqualified updatedAt is
// ambiguous there on PostgreSQL (SQLSTATE 42702).
func stampNow(dialect, table string) string {
	column := quoteIdent(dialect, table) + "." + quoteIdent(dialect, "updatedAt")
	if dialect == "postgres" {
		return "GREATEST(now(), " + column + " + interval '1 millisecond')"
	}
	now := "STRFTIME('%Y-%m-%d %H:%M:%f','now')"
	next := "COALESCE(STRFTIME('%Y-%m-%d %H:%M:%f', " + column + ", '+0.001 seconds'), " + now + ")"
	return "MAX(" + now + ", " + next + ")"
}

// Update sets the given columns on every row matching the filter. With
// dryRun it returns the paired before/after images tagged DryRunState and
// leaves the table byte-identical: the after-image is computed, never
// written — a rolled-back bulk write would hold SQLite's single connection
// for its full duration while producing nothing.
func (e *Engine) Update(ctx context.Context, tenantID, dsID string, filter *Filter, values map[string]any, dryRun bool) (*UpdateResult, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	bound, err := canonicalValues(cols, values)
	if err != nil {
		return nil, err
	}
	if err := checkRequired(cols, bound, false); err != nil {
		return nil, err
	}
	// An update binds values too, so the byte bound applies here as well —
	// still before any SQL is composed.
	if err := e.checkValues(bound); err != nil {
		return nil, err
	}
	if err := e.checkRowReferences(ctx, tenantID, dsID, cols, bound); err != nil {
		return nil, err
	}
	dialect := e.dialect()
	if dryRun {
		before, err := e.matchIDsAndRows(ctx, dialect, table, cols, filter)
		if err != nil {
			return nil, err
		}
		pairs := make([]DryRunPair, 0, len(before))
		for _, row := range before {
			after := Row{DryRunState: "after"}
			for k, v := range row {
				after[k] = v
			}
			for k, v := range bound {
				after[k] = v
			}
			clone := Row{DryRunState: "before"}
			for k, v := range row {
				clone[k] = v
			}
			pairs = append(pairs, DryRunPair{Before: clone, After: after})
		}
		return &UpdateResult{Matched: int64(len(before)), Pairs: pairs}, nil
	}
	ids, err := e.matchIDs(ctx, dialect, table, cols, filter)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return &UpdateResult{}, nil
	}
	set := make([]string, 0, len(bound)+1)
	var args []any
	for _, col := range cols {
		value, ok := bound[col.Name]
		if !ok {
			continue
		}
		set = append(set, quoteIdent(dialect, col.Name)+" = ?")
		args = append(args, value)
	}
	set = append(set, quoteIdent(dialect, "updatedAt")+" = "+stampNow(dialect, table))
	clause, filterArgs, err := buildFilterClause(dialect, cols, filter)
	if err != nil {
		return nil, err
	}
	statement := "UPDATE " + quoteIdent(dialect, table) + " SET " + strings.Join(set, ",") + clause
	e.emit(statement)
	res := e.db.WithContext(ctx).Exec(statement, append(args, filterArgs...)...)
	if res.Error != nil {
		return nil, e.writeViolation(fmt.Errorf("datastore: update rows: %w", res.Error), dsID, table, cols)
	}
	after, err := e.rowsByIDs(ctx, dialect, table, cols, ids)
	if err != nil {
		return nil, err
	}
	return &UpdateResult{Matched: res.RowsAffected, Rows: after}, nil
}

// Delete removes every row matching the filter. With dryRun it returns the
// paired images — the before-image plus a tombstone after holding only the
// id and the tag — and deletes nothing.
func (e *Engine) Delete(ctx context.Context, tenantID, dsID string, filter *Filter, dryRun bool) (*DeleteResult, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	dialect := e.dialect()
	before, err := e.matchIDsAndRows(ctx, dialect, table, cols, filter)
	if err != nil {
		return nil, err
	}
	if dryRun {
		pairs := make([]DryRunPair, 0, len(before))
		for _, row := range before {
			clone := Row{DryRunState: "before"}
			for k, v := range row {
				clone[k] = v
			}
			pairs = append(pairs, DryRunPair{
				Before: clone,
				After:  Row{"id": row["id"], DryRunState: "after"},
			})
		}
		return &DeleteResult{Deleted: int64(len(before)), Pairs: pairs}, nil
	}
	clause, args, err := buildFilterClause(dialect, cols, filter)
	if err != nil {
		return nil, err
	}
	statement := "DELETE FROM " + quoteIdent(dialect, table) + clause
	deleted, released, err := e.deleteReleasingFiles(e.db.WithContext(ctx), statement, cols, args...)
	if err != nil {
		return nil, e.deleteViolation(ctx, fmt.Errorf("datastore: delete rows: %w", err), tenantID, dsID)
	}
	e.removeFiles(tenantID, dsID, released)
	return &DeleteResult{Deleted: deleted, Rows: before}, nil
}

// Upsert updates every row matching the filter, or inserts one row when the
// filter matches nothing. The insert merges the filter's eq conditions into
// the values — the match keys travel with the new row — without overwriting
// an explicitly supplied value. With dryRun nothing is written: an update
// returns before/after pairs, an insert returns one pair with a nil Before.
//
// A filter addressing exactly one row by id (one `id eq N` condition,
// 1 <= N <= 2^53-1) takes the single-statement path in upsert_id.go, so two
// concurrent upserts of the same id cannot both insert. Every other filter
// is read-then-write inside no single transaction, so two concurrent upserts
// against the same filter may both insert.
func (e *Engine) Upsert(ctx context.Context, tenantID, dsID string, filter *Filter, values map[string]any, dryRun bool) (*UpsertResult, error) {
	if filter.IsEmpty() {
		return nil, fmt.Errorf("datastore: upsert needs a filter with at least one condition")
	}
	if id, ok := idAddressed(filter); ok && len(values) > 0 {
		return e.UpsertByID(ctx, tenantID, dsID, id, values, dryRun)
	}
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return nil, err
	}
	// A filter that names one value of a unique column addresses at most one
	// row, so the upsert is one statement that conflicts on that column.
	if key, value, ok := uniqueAddressed(filter, cols); ok {
		return e.upsertOnUnique(ctx, tenantID, dsID, table, cols, key, value, values, dryRun)
	}
	dialect := e.dialect()
	matching, err := e.matchIDs(ctx, dialect, table, cols, filter)
	if err != nil {
		return nil, err
	}
	if len(matching) > 0 {
		updated, err := e.Update(ctx, tenantID, dsID, filter, values, dryRun)
		if err != nil {
			return nil, err
		}
		return &UpsertResult{Matched: updated.Matched, Rows: updated.Rows, Pairs: updated.Pairs}, nil
	}
	merged := map[string]any{}
	for k, v := range values {
		merged[k] = v
	}
	for _, c := range filter.Conditions {
		if c.Condition != CondEq || c.Value == nil {
			continue
		}
		if _, supplied := merged[c.Column]; supplied {
			continue
		}
		// The key may use either casing; Insert validates it again.
		merged[c.Column] = c.Value
	}
	if dryRun {
		bound, err := canonicalValues(cols, merged)
		if err != nil {
			return nil, err
		}
		after := Row{DryRunState: "after"}
		for k, v := range bound {
			after[k] = v
		}
		return &UpsertResult{Inserted: true, Matched: 0, Pairs: []DryRunPair{{After: after}}}, nil
	}
	row, err := e.Insert(ctx, tenantID, dsID, merged)
	if err != nil {
		return nil, err
	}
	return &UpsertResult{Inserted: true, Matched: 1, Rows: []Row{row}}, nil
}

// Clear removes every row and keeps the schema. Ids stay monotonic: the
// auto-increment sequence is not reset, so a row inserted after a clear
// never reuses an id the table held before.
func (e *Engine) Clear(ctx context.Context, tenantID, dsID string) (int64, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return 0, err
	}
	statement := "DELETE FROM " + quoteIdent(e.dialect(), table)
	deleted, released, err := e.deleteReleasingFiles(e.db.WithContext(ctx), statement, cols)
	if err != nil {
		return 0, e.deleteViolation(ctx, fmt.Errorf("datastore: clear table: %w", err), tenantID, dsID)
	}
	e.removeFiles(tenantID, dsID, released)
	return deleted, nil
}

// rowsByIDsChunk is how many ids one statement names: SQLite takes 32,766 bound
// values and PostgreSQL 65,535.
const rowsByIDsChunk = 10_000

// rowsByIDs reads the given ids back in id order for committed
// after-images. The ids are in ascending order.
func (e *Engine) rowsByIDs(ctx context.Context, dialect, table string, cols []ColumnDef, ids []int64) ([]Row, error) {
	out := make([]Row, 0, len(ids))
	for chunk := range slices.Chunk(ids, rowsByIDsChunk) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		holders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		rows, err := e.selectProjection(ctx, dialect, table, cols,
			" WHERE "+quoteIdent(dialect, "id")+" IN ("+holders+") ORDER BY "+quoteIdent(dialect, "id")+" ASC", args...)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// countRows returns the row count for tests and smoke evidence.
func (e *Engine) countRows(ctx context.Context, table string) (int64, error) {
	var count int64
	statement := "SELECT COUNT(*) FROM " + quoteIdent(e.dialect(), table)
	e.emit(statement)
	if err := e.db.WithContext(ctx).Raw(statement).Scan(&count).Error; err != nil {
		return 0, fmt.Errorf("datastore: count rows: %w", err)
	}
	return count, nil
}
