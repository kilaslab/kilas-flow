package datastore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// Column types and constraints (FEAT-z90r5a): integer, decimal, dateOnly,
// options, json and reference beside the four n8n types, and per-column
// required and default. This file holds what the new types need that the
// four did not: their value rules, the catalogue round trip of the
// constraints, and the refusals that name a column (and, in a batch, a row).

// ReferenceRule is the documented answer to "what happens to a reference when
// the row it points at is deleted", enforced by the reference column's
// foreign key rather than by the engine, so it holds for every writer on
// both drivers:
//
//   - an optional reference column is emptied (ON DELETE SET NULL): the
//     referencing row stays, its cell becomes null;
//   - a required reference column refuses the delete (and a clear of the
//     table) while any row still points at the row, answered as a
//     *ReferencedRowError naming the referencing table and column.
//
// A data table that another table's reference column points into cannot be
// dropped (*ReferencedTableError) until that column is dropped; a reference
// into the table itself does not count. References never cross tenants: the
// target is resolved in the creating tenant's own catalogue.
const ReferenceRule = "an optional reference is emptied when its row is deleted; a required reference refuses the delete"

// maxSafeInteger is the largest integer a JSON reader keeps exactly.
const maxSafeInteger = 1<<53 - 1

// Bounds on a decimal: 38 significant digits (PostgreSQL's NUMERIC holds
// more, but 38 is what every other database's DECIMAL holds, so a host's own
// table never stores one this one cannot), and at most 38 digits on either
// side of the point once the exponent is applied.
const (
	maxDecimalDigits = 38
)

// RequiredValueError refuses a write that would leave a required column
// empty: an insert that neither gives it a value nor has a default, or any
// write that sets it to null.
type RequiredValueError struct {
	Column string
}

func (err *RequiredValueError) Error() string {
	return fmt.Sprintf("datastore: column %q is required: give it a value", err.Column)
}

// ReferenceError refuses a write whose reference column names a row the
// referenced table does not hold.
type ReferenceError struct {
	Column string
	// Value is the row id the write named; 0 when the driver's refusal did
	// not say which.
	Value int64
	// Table is the referenced data table's name, when known.
	Table string
}

func (err *ReferenceError) Error() string {
	target := "the referenced data table"
	if err.Table != "" {
		target = fmt.Sprintf("data table %q", err.Table)
	}
	if err.Value != 0 {
		return fmt.Sprintf("datastore: column %q points at row %d, which %s does not hold", err.Column, err.Value, target)
	}
	return fmt.Sprintf("datastore: column %q points at a row %s does not hold", err.Column, target)
}

// ReferencedRowError refuses a delete (or a clear) of rows that a required
// reference column in some table still points at. Referrers names them as
// "table.column".
type ReferencedRowError struct {
	DatastoreID string
	Referrers   []string
}

func (err *ReferencedRowError) Error() string {
	if len(err.Referrers) == 0 {
		return "datastore: a required reference column still points at a row this would delete; delete or repoint those rows first"
	}
	return fmt.Sprintf("datastore: rows this would delete are still pointed at by the required reference column %s; delete or repoint those rows first",
		strings.Join(err.Referrers, ", "))
}

// ReferencedTableError refuses dropping a data table that another table's
// reference column points into.
type ReferencedTableError struct {
	DatastoreID string
	Referrers   []string
}

func (err *ReferencedTableError) Error() string {
	return fmt.Sprintf("datastore: data table %s cannot be deleted while the reference column %s points into it; delete that column first",
		err.DatastoreID, strings.Join(err.Referrers, ", "))
}

// columnDefOf reads one catalogue row back into a definition. A constraint
// the catalogue cannot read back (hand-edited JSON) is dropped rather than
// failing every read of the table: the physical DEFAULT and foreign key
// still hold, and the next write of the column rewrites it.
func columnDefOf(stored datastoreColumnModel) ColumnDef {
	def := ColumnDef{
		Name: stored.Name, Type: ColumnType(stored.Type), Position: stored.Position,
		Unique: stored.Unique, Required: stored.Required, References: stored.ReferenceDatastoreID,
	}
	if stored.AllowedValues != nil {
		var options []string
		if json.Unmarshal([]byte(*stored.AllowedValues), &options) == nil {
			def.Options = options
		}
	}
	if stored.AcceptTypes != nil {
		var accept []string
		if json.Unmarshal([]byte(*stored.AcceptTypes), &accept) == nil {
			def.Accept = accept
		}
	}
	if stored.DefaultValue != nil {
		var wire any
		if json.Unmarshal([]byte(*stored.DefaultValue), &wire) == nil && wire != nil {
			if bound, err := coerceColumnValue(def, wire); err == nil {
				def.Default = bound
			}
		}
	}
	return def
}

// columnModelOf writes one definition as a catalogue row.
func columnModelOf(tenantID, datastoreID string, col ColumnDef) (datastoreColumnModel, error) {
	model := datastoreColumnModel{
		TenantID: tenantID, DatastoreID: datastoreID, Name: col.Name, Type: string(col.Type),
		Position: col.Position, Unique: col.Unique, Required: col.Required,
		ReferenceDatastoreID: col.References,
	}
	if len(col.Options) > 0 {
		encoded, err := json.Marshal(col.Options)
		if err != nil {
			return model, fmt.Errorf("datastore: encode options of %s: %w", col.Name, err)
		}
		text := string(encoded)
		model.AllowedValues = &text
	}
	if len(col.Accept) > 0 {
		encoded, err := json.Marshal(col.Accept)
		if err != nil {
			return model, fmt.Errorf("datastore: encode accepted types of %s: %w", col.Name, err)
		}
		text := string(encoded)
		model.AcceptTypes = &text
	}
	if col.Default != nil {
		encoded, err := json.Marshal(OutputValue(col, col.Default))
		if err != nil {
			return model, fmt.Errorf("datastore: encode default of %s: %w", col.Name, err)
		}
		text := string(encoded)
		model.DefaultValue = &text
	}
	return model, nil
}

// OutputValue is a bound value as a read returns it: what the API, the node
// and the tool see. Most bound values already are; a json value is stored as
// its canonical text and read back as the document.
func OutputValue(col ColumnDef, bound any) any {
	if bound == nil {
		return nil
	}
	if col.Type == ColumnJSON {
		if text, ok := bound.(string); ok {
			var decoded any
			if json.Unmarshal([]byte(text), &decoded) == nil {
				return decoded
			}
		}
	}
	return bound
}

// coerceInteger binds an integer column's value. A JSON number must be
// whole; every value, a Go integer included, must lie inside the exact range
// of a JSON number, because every read hands the value back as one and a
// larger integer would come back as a different number. A Go integer reaches
// here from the CSV and JSON imports and from a node's expressions, none of
// which went through a float.
func coerceInteger(column string, value any) (any, error) {
	outside := func(shown any) error {
		return fmt.Errorf("datastore: column %q is an integer, and %v is past the exact range of a JSON number (+/-%d)", column, shown, int64(maxSafeInteger))
	}
	inRange := func(v int64) (any, error) {
		if v > maxSafeInteger || v < -maxSafeInteger {
			return nil, outside(v)
		}
		return v, nil
	}
	switch v := value.(type) {
	case int:
		return inRange(int64(v))
	case int8:
		return int64(v), nil
	case int16:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case int64:
		return inRange(v)
	case uint:
		return coerceInteger(column, uint64(v))
	case uint8:
		return int64(v), nil
	case uint16:
		return int64(v), nil
	case uint32:
		return int64(v), nil
	case uint64:
		if v > maxSafeInteger {
			return nil, outside(v)
		}
		return int64(v), nil
	case float32:
		return coerceInteger(column, float64(v))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return nil, fmt.Errorf("datastore: column %q is an integer, got %v", column, v)
		}
		if math.Abs(v) > maxSafeInteger {
			return nil, outside(v)
		}
		return int64(v), nil
	default:
		return nil, fmt.Errorf("datastore: column %q is an integer, got %T", column, value)
	}
}

// decimalPattern is a plain or scientific decimal: an optional sign, digits
// with an optional point, an optional exponent.
var decimalPattern = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?(?:[eE]([+-]?[0-9]{1,4}))?$`)

// CanonicalDecimal spells a decimal the one way the store keeps it: no
// exponent, no leading zeros, no trailing fractional zeros, no "-0". Both
// drivers bind and return that spelling, so equality is text equality and a
// unique index sees 1.50 and 1.5 as the same value. ok is false for text that
// is not a decimal or is past the bounds.
func CanonicalDecimal(text string) (string, bool) {
	match := decimalPattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil || match[2]+match[3] == "" {
		return "", false
	}
	exponent := 0
	if match[4] != "" {
		parsed, err := strconv.Atoi(match[4])
		if err != nil {
			return "", false
		}
		exponent = parsed
	}
	digits := match[2] + match[3]
	point := len(match[2]) + exponent
	trimmed := strings.TrimLeft(digits, "0")
	point -= len(digits) - len(trimmed)
	digits = strings.TrimRight(trimmed, "0")
	if digits == "" {
		return "0", true
	}
	if len(digits) > maxDecimalDigits || point > maxDecimalDigits || len(digits)-point > maxDecimalDigits {
		return "", false
	}
	var out string
	switch {
	case point <= 0:
		out = "0." + strings.Repeat("0", -point) + digits
	case point >= len(digits):
		out = digits + strings.Repeat("0", point-len(digits))
	default:
		out = digits[:point] + "." + digits[point:]
	}
	if match[1] == "-" {
		out = "-" + out
	}
	return out, true
}

// coerceDecimal binds a decimal column's value as its canonical text. A JSON
// number is taken at its shortest exact spelling, so 0.1 stays 0.1.
func coerceDecimal(column string, value any) (any, error) {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("datastore: column %q is a decimal, got %v", column, v)
		}
		text = strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		text = strconv.FormatFloat(float64(v), 'f', -1, 32)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		text = fmt.Sprint(v)
	default:
		return nil, fmt.Errorf("datastore: column %q is a decimal, got %T", column, value)
	}
	canonical, ok := CanonicalDecimal(text)
	if !ok {
		return nil, fmt.Errorf("datastore: column %q is a decimal (at most %d digits), and %q is not one", column, maxDecimalDigits, text)
	}
	return canonical, nil
}

// dateOnlyLayout is a calendar day's one spelling.
const dateOnlyLayout = "2006-01-02"

// coerceDateOnly binds a calendar day as YYYY-MM-DD. A time is read in its
// own zone — the day it says — never shifted to UTC first, which would move
// an evening in Jakarta to the next morning's date.
func coerceDateOnly(column string, value any) (any, error) {
	switch v := value.(type) {
	case time.Time:
		return v.Format(dateOnlyLayout), nil
	case string:
		parsed, err := time.Parse(dateOnlyLayout, strings.TrimSpace(v))
		if err != nil || parsed.Year() == 0 {
			// PostgreSQL has no year 0000.
			return nil, fmt.Errorf("datastore: column %q is a date without a time, written YYYY-MM-DD; %q is not one", column, v)
		}
		return parsed.Format(dateOnlyLayout), nil
	case []byte:
		return coerceDateOnly(column, string(v))
	default:
		return nil, fmt.Errorf("datastore: column %q is a date without a time, got %T", column, value)
	}
}

// coerceOption binds an options column's value: it must be one of the
// column's allowed values, exactly.
func coerceOption(col ColumnDef, value any) (any, error) {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return nil, fmt.Errorf("datastore: column %q takes one of its options, got %T", col.Name, value)
	}
	for _, option := range col.Options {
		if option == text {
			return text, nil
		}
	}
	return nil, fmt.Errorf("datastore: column %q takes one of %s; %q is not one of them", col.Name, quotedChoices(col.Options), text)
}

// quotedChoices spells a short list of values for a refusal, eliding past ten.
func quotedChoices(values []string) string {
	shown := values
	suffix := ""
	if len(shown) > 10 {
		shown = shown[:10]
		suffix = fmt.Sprintf(" and %d more", len(values)-10)
	}
	quoted := make([]string, 0, len(shown))
	for _, value := range shown {
		quoted = append(quoted, strconv.Quote(value))
	}
	return strings.Join(quoted, ", ") + suffix
}

// CanonicalJSON encodes a JSON column's value as the text the store keeps:
// object keys sorted, no HTML escaping, no trailing newline. Two writes of
// the same document store the same text, which is what makes eq on a json
// column mean "the same document".
func CanonicalJSON(column string, value any) (string, error) {
	if raw, ok := value.(json.RawMessage); ok {
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return "", fmt.Errorf("datastore: column %q holds JSON, and the value is not valid JSON", column)
		}
		value = decoded
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", fmt.Errorf("datastore: column %q holds JSON, and a %T value cannot be encoded as JSON", column, value)
	}
	// Round-trip through a decode so a Go struct, a typed map or a slice of
	// a named type all reach the same canonical spelling as the plain value.
	var decoded any
	if err := json.Unmarshal(buffer.Bytes(), &decoded); err != nil {
		return "", fmt.Errorf("datastore: column %q holds JSON: %w", column, err)
	}
	buffer.Reset()
	if err := encoder.Encode(decoded); err != nil {
		return "", fmt.Errorf("datastore: column %q holds JSON: %w", column, err)
	}
	return strings.TrimSuffix(buffer.String(), "\n"), nil
}

// coerceReference binds a reference column's value: a row id, a whole
// number from 1.
func coerceReference(column string, value any) (any, error) {
	if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("datastore: column %q is a reference and takes a row id, got an empty string", column)
	}
	id, err := coerceIntID(value)
	if err != nil || id < 1 {
		return nil, fmt.Errorf("datastore: column %q is a reference and takes a row id (a whole number from 1), got %v", column, value)
	}
	return id, nil
}

// normaliseTyped maps a raw driver value of one of the new types to the Go
// value a row carries: integers and references as int64, a decimal as its
// canonical text, a calendar day as YYYY-MM-DD, a json cell as the document.
// ok is false for a type this function does not own.
func normaliseTyped(col ColumnDef, raw any) (any, bool) {
	switch col.Type {
	case ColumnFile:
		// The metadata, never anything more: a cell whose text is not file
		// metadata (a host wrote it with SQL) reads as that text and names
		// no file a download would open.
		if meta, ok := decodeFileMeta(raw); ok {
			return meta.Value(), true
		}
		return stringOf(raw), true
	case ColumnInteger, ColumnReference:
		switch v := deref(raw).(type) {
		case int64:
			return v, true
		case float64:
			if v == math.Trunc(v) {
				return int64(v), true
			}
			return v, true
		case string:
			if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
				return parsed, true
			}
			return v, true
		default:
			if id, err := coerceIntID(v); err == nil {
				return id, true
			}
			return v, true
		}
	case ColumnDecimal:
		switch v := deref(raw).(type) {
		case float64:
			if canonical, ok := CanonicalDecimal(strconv.FormatFloat(v, 'f', -1, 64)); ok {
				return canonical, true
			}
			return v, true
		case int64:
			return strconv.FormatInt(v, 10), true
		default:
			text := stringOf(v)
			if canonical, ok := CanonicalDecimal(text); ok {
				return canonical, true
			}
			return text, true
		}
	case ColumnDateOnly:
		if t, ok := deref(raw).(time.Time); ok {
			return t.UTC().Format(dateOnlyLayout), true
		}
		text := stringOf(raw)
		if len(text) >= len(dateOnlyLayout) {
			if parsed, err := time.Parse(dateOnlyLayout, text[:len(dateOnlyLayout)]); err == nil {
				return parsed.Format(dateOnlyLayout), true
			}
		}
		return text, true
	case ColumnOptions:
		return stringOf(raw), true
	case ColumnJSON:
		text := stringOf(raw)
		var decoded any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return text, true
		}
		return decoded, true
	}
	return nil, false
}

// checkRequired refuses a bound write that leaves a required column empty.
// inserting adds the insert rule: a required column with no default must be
// among the values. An update only refuses an explicit null.
func checkRequired(cols []ColumnDef, bound map[string]any, inserting bool) error {
	for _, col := range cols {
		if !col.Required {
			continue
		}
		value, present := bound[col.Name]
		if present && value == nil {
			return &RequiredValueError{Column: col.Name}
		}
		if inserting && !present && col.Default == nil {
			return &RequiredValueError{Column: col.Name}
		}
	}
	return nil
}

// checkInsertedRequired is the after-the-fact form for the one-statement
// upserts, which learn whether they inserted only from the row they return:
// an inserted row with a required column empty is refused, and the caller's
// transaction rolls it back.
func checkInsertedRequired(cols []ColumnDef, row Row) error {
	for _, col := range cols {
		if col.Required && row[col.Name] == nil {
			return &RequiredValueError{Column: col.Name}
		}
	}
	return nil
}

// referenceTargets resolves where each reference column points: the
// referenced datastore's physical table and name, read in the tenant's own
// catalogue on the given handle. selfID and selfTable stand for the table
// the columns belong to, which may reference itself. A target the tenant
// does not hold — another tenant's id included — is refused naming the
// column, so a reference can never reach across tenants.
func (e *Engine) referenceTargets(db *gorm.DB, tenantID, selfID, selfTable, selfName string, cols []ColumnDef) (map[string]referenceTarget, error) {
	targets := map[string]referenceTarget{}
	for _, col := range cols {
		if col.Type != ColumnReference {
			continue
		}
		if col.References == selfID && selfID != "" {
			targets[col.Name] = referenceTarget{ID: selfID, Table: selfTable, Name: selfName}
			continue
		}
		var target datastoreModel
		err := db.Where("tenant_id = ? AND id = ?", tenantID, col.References).First(&target).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fielderr.New("references", "Reference column %q points into data table %q, which this workspace does not have.", col.Name, col.References)
		}
		if err != nil {
			return nil, err
		}
		targets[col.Name] = referenceTarget{ID: target.ID, Table: PhysicalTableName(e.prefix, target.Surrogate), Name: target.Name}
	}
	return targets, nil
}

// referenceTarget is where one reference column points.
type referenceTarget struct {
	ID    string
	Table string
	Name  string
}

// wantedReferences are the rows that a batch's reference columns name: for each
// column, the ids, and the first row of the batch that names each.
type wantedReferences map[string]map[int64]int

// add notes what the row at this index of the batch names.
func (wanted wantedReferences) add(cols []ColumnDef, index int, values map[string]any) {
	for _, col := range cols {
		if col.Type != ColumnReference {
			continue
		}
		id, ok := values[col.Name].(int64)
		if !ok {
			continue
		}
		if wanted[col.Name] == nil {
			wanted[col.Name] = map[int64]int{}
		}
		if _, named := wanted[col.Name][id]; !named {
			wanted[col.Name][id] = index
		}
	}
}

// checkReferences refuses rows whose reference values name rows the
// referenced table does not hold, before anything is written, so the
// refusal names the column, the id and (through BatchRowError) the row. The
// foreign key is still the guarantee: a row deleted between this check and
// the write is refused by the database and mapped by referenceViolation.
// One query per reference column for the whole batch; a refusal is a
// BatchRowError carrying the row's index.
func (e *Engine) checkReferences(ctx context.Context, tenantID, dsID string, cols []ColumnDef, wanted wantedReferences) error {
	if len(wanted) == 0 {
		return nil
	}
	var refs []ColumnDef
	for _, col := range cols {
		if col.Type == ColumnReference {
			refs = append(refs, col)
		}
	}
	db := e.db.WithContext(ctx)
	var self datastoreModel
	if err := db.Where("tenant_id = ? AND id = ?", tenantID, dsID).First(&self).Error; err != nil {
		return err
	}
	targets, err := e.referenceTargets(db, tenantID, dsID, PhysicalTableName(e.prefix, self.Surrogate), self.Name, refs)
	if err != nil {
		return err
	}
	dialect := e.dialect()
	for _, col := range refs {
		if len(wanted[col.Name]) == 0 {
			continue
		}
		ids := slices.Sorted(maps.Keys(wanted[col.Name]))
		target := targets[col.Name]
		found := map[int64]bool{}
		// Chunked so a large import never binds more placeholders than
		// either driver takes in one statement.
		for chunk := range slices.Chunk(ids, 500) {
			holders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			statement := "SELECT " + quoteIdent(dialect, "id") + " FROM " + quoteIdent(dialect, target.Table) +
				" WHERE " + quoteIdent(dialect, "id") + " IN (" + holders + ")"
			e.emit(statement)
			var present []int64
			if err := db.Raw(statement, args...).Scan(&present).Error; err != nil {
				return fmt.Errorf("datastore: check references of %s: %w", col.Name, err)
			}
			for _, id := range present {
				found[id] = true
			}
		}
		first, missing := -1, int64(0)
		for id, index := range wanted[col.Name] {
			if !found[id] && (first < 0 || index < first) {
				first, missing = index, id
			}
		}
		if first >= 0 {
			return &BatchRowError{Index: first, Err: &ReferenceError{Column: col.Name, Value: missing, Table: target.Name}}
		}
	}
	return nil
}

// checkRowReferences is checkReferences for one row: the refusal comes back
// bare rather than as row 1 of a batch.
func (e *Engine) checkRowReferences(ctx context.Context, tenantID, dsID string, cols []ColumnDef, bound map[string]any) error {
	wanted := wantedReferences{}
	wanted.add(cols, 0, bound)
	err := e.checkReferences(ctx, tenantID, dsID, cols, wanted)
	var rowErr *BatchRowError
	if errors.As(err, &rowErr) {
		return rowErr.Err
	}
	return err
}

// isForeignKeyViolation recognises a foreign-key refusal from either driver.
func isForeignKeyViolation(err error) bool {
	if err == nil {
		return false
	}
	// The handle translates driver errors (TranslateError), so a refusal
	// that went through GORM's own calls arrives as its sentinel; a raw
	// statement's rows arrive untranslated, as the driver's own error.
	if errors.Is(err, gorm.ErrForeignKeyViolated) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23503"
	}
	return strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}

// referenceViolation turns a foreign-key refusal on a write into a
// ReferenceError naming the column when the driver said which (PostgreSQL
// names the constraint) or the table has one reference column, and returns
// any other error unchanged.
func (e *Engine) referenceViolation(err error, table string, cols []ColumnDef) error {
	if !isForeignKeyViolation(err) {
		return err
	}
	column := ""
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		surrogate := strings.TrimPrefix(table, e.prefix+"ds_")
		for _, col := range cols {
			if col.Type == ColumnReference && pgErr.ConstraintName == PhysicalForeignKeyName(e.prefix, surrogate, col.Position) {
				column = col.Name
			}
		}
	}
	if column == "" {
		for _, col := range cols {
			if col.Type != ColumnReference {
				continue
			}
			if column != "" {
				column = ""
				break
			}
			column = col.Name
		}
	}
	if column == "" {
		column = "a reference column"
	}
	return &ReferenceError{Column: column}
}

// writeViolation maps a refused write to the typed refusal it is: a repeat
// in a unique column or a reference to a missing row.
func (e *Engine) writeViolation(err error, dsID, table string, cols []ColumnDef) error {
	if isForeignKeyViolation(err) {
		return e.referenceViolation(err, table, cols)
	}
	return e.uniqueViolation(err, dsID, table, cols)
}

// referrers lists the columns, as "table.column", of the tenant's other
// tables that point into dsID; requiredOnly keeps the required ones (the only
// ones that can refuse a row delete). A reference into the table itself is
// left out: dropping a table drops its own references with it.
func (e *Engine) referrers(db *gorm.DB, tenantID, dsID string, requiredOnly bool) ([]string, error) {
	var stored []datastoreColumnModel
	query := db.Where("tenant_id = ? AND reference_datastore_id = ? AND datastore_id <> ?", tenantID, dsID, dsID)
	if requiredOnly {
		query = query.Where("is_required = ?", true)
	}
	if err := query.Order("datastore_id, position").Find(&stored).Error; err != nil {
		return nil, fmt.Errorf("datastore: read references into %s: %w", dsID, err)
	}
	if len(stored) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(stored))
	for _, col := range stored {
		ids = append(ids, col.DatastoreID)
	}
	var owners []datastoreModel
	if err := db.Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&owners).Error; err != nil {
		return nil, fmt.Errorf("datastore: read referencing tables of %s: %w", dsID, err)
	}
	names := map[string]string{}
	for _, owner := range owners {
		names[owner.ID] = owner.Name
	}
	out := make([]string, 0, len(stored))
	for _, col := range stored {
		out = append(out, strconv.Quote(names[col.DatastoreID])+"."+strconv.Quote(col.Name))
	}
	return out, nil
}

// deleteViolation turns a foreign-key refusal on a delete — only a required
// reference can refuse one — into a ReferencedRowError naming the columns,
// and returns any other error unchanged.
func (e *Engine) deleteViolation(ctx context.Context, err error, tenantID, dsID string) error {
	if !isForeignKeyViolation(err) {
		return err
	}
	referrers, lookupErr := e.referrers(e.db.WithContext(ctx), tenantID, dsID, true)
	if lookupErr != nil {
		referrers = nil
	}
	if self, selfErr := e.selfRequiredReferences(ctx, tenantID, dsID); selfErr == nil {
		referrers = append(referrers, self...)
	}
	return &ReferencedRowError{DatastoreID: dsID, Referrers: referrers}
}

// selfRequiredReferences lists a table's own required references into
// itself, which can refuse a delete of one of its rows as well.
func (e *Engine) selfRequiredReferences(ctx context.Context, tenantID, dsID string) ([]string, error) {
	var stored []datastoreColumnModel
	if err := e.db.WithContext(ctx).
		Where("tenant_id = ? AND datastore_id = ? AND reference_datastore_id = ? AND is_required = ?", tenantID, dsID, dsID, true).
		Order("position").Find(&stored).Error; err != nil {
		return nil, err
	}
	var self datastoreModel
	if err := e.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, dsID).First(&self).Error; err != nil {
		return nil, err
	}
	out := make([]string, 0, len(stored))
	for _, col := range stored {
		out = append(out, strconv.Quote(self.Name)+"."+strconv.Quote(col.Name))
	}
	return out, nil
}
