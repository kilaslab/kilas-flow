package datastore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

// This file is the identifier layer. It never imports GORM: everything else
// here composes SQL strings, and a naming rule added after the statements
// are written has to be retrofitted into every statement already passing
// its tests. Keep it that way.

// ColumnType is a datastore column's wire type. The first four match n8n's
// Add Column dialog verbatim, except that the dialog labels the fourth
// "datetime" while the filter list and the wire carry "date": date is the
// contract, datetime is accepted as an alias and normalised to date on the
// way in so the catalogue never holds the UI label.
//
// The rest are KilasFlow's own (FEAT-z90r5a), for a host replacing its own
// typed tables. Because "date" already means an instant (and its alias
// "datetime" already means the same), the calendar day without a time is
// "dateOnly": reusing either existing name would change what every stored
// date column means.
type ColumnType string

const (
	ColumnString  ColumnType = "string"
	ColumnNumber  ColumnType = "number"
	ColumnBoolean ColumnType = "boolean"
	ColumnDate    ColumnType = "date"
	// ColumnInteger holds whole numbers, read back as JSON integers. Values
	// arriving as JSON numbers must be integral and within +/-(2^53-1), the
	// range a JSON reader keeps exactly.
	ColumnInteger ColumnType = "integer"
	// ColumnDecimal holds exact decimals, carried as canonical strings
	// ("12.5") so no JSON reader rounds them. PostgreSQL stores NUMERIC;
	// SQLite has no decimal type and stores the canonical text, comparing
	// and sorting it as a double.
	ColumnDecimal ColumnType = "decimal"
	// ColumnDateOnly holds a calendar day, "2026-12-15", with no time and no
	// zone, so it never shifts by a day across time zones.
	ColumnDateOnly ColumnType = "dateOnly"
	// ColumnOptions holds one of the column's allowed values (an enum).
	ColumnOptions ColumnType = "options"
	// ColumnJSON holds any JSON value, stored as its canonical text.
	ColumnJSON ColumnType = "json"
	// ColumnReference holds the id of a row in another data table of the
	// same tenant, enforced by a foreign key. See ReferenceRule.
	ColumnReference ColumnType = "reference"
	// ColumnFile holds one file per row (FEAT-27g2za): the bytes live in the
	// binary store under the table's own directory, and the cell holds the
	// file's metadata (FileMeta). Only the file endpoints write it; every
	// row write refuses a value for it. See files.go.
	ColumnFile ColumnType = "file"
)

// ColumnTypes lists every wire type in the order the editor offers them.
var ColumnTypes = []ColumnType{
	ColumnString, ColumnNumber, ColumnInteger, ColumnDecimal, ColumnBoolean,
	ColumnDate, ColumnDateOnly, ColumnOptions, ColumnJSON, ColumnReference, ColumnFile,
}

// columnTypeList is the refusal message's spelling of ColumnTypes.
const columnTypeList = "string, number, integer, decimal, boolean, date (or datetime), dateOnly, options, json, reference or file"

// datetimeAlias is the UI label for ColumnDate. It is accepted wherever a
// column type is read and never stored.
const datetimeAlias = "datetime"

// Bounds on an options column's allowed values: enough for any real enum,
// small enough that the list travels in every column read.
const (
	MaxColumnOptions     = 100
	maxColumnOptionBytes = 255
)

// ColumnDef describes one user column of a datastore. Position is the
// catalogue `index` that preserves column order; indexes are named from it,
// never from the column name, because a 63-byte column name appended to a
// table name is past the budget before any suffix.
type ColumnDef struct {
	Name     string
	Type     ColumnType
	Position int
	// Unique means the table holds each non-null value of the column at most
	// once, enforced by a unique index (PhysicalIndexName at Position).
	Unique bool
	// Required refuses a row that leaves the column empty: an insert must
	// give it a value (or the column a Default), and an update may not set
	// it to null. It is enforced by the engine rather than by NOT NULL,
	// because SQLite cannot add a NOT NULL column to a table without
	// rebuilding it.
	Required bool
	// Default is the value an insert that omits the column stores, in bind
	// form (what coerceColumnValue returns), or nil for none. It is a
	// physical DEFAULT clause, so every insert path honours it, and an
	// explicit null is still a null.
	Default any
	// Options are an options column's allowed values, in the order given.
	Options []string
	// References is the datastore id a reference column points into.
	References string
	// Accept is a file column's allow-list of media types ("application/pdf",
	// "image/*"), matched against the type the upload's bytes are sniffed
	// as. Empty accepts any type.
	Accept []string
}

// columnNamePattern is the whole rule for user column names: start with a
// letter, then letters, digits and underscores. Anything else — including a
// double quote — is refused before any SQL is composed.
var columnNamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

// maxColumnNameBytes is PostgreSQL's identifier limit, which SQLite accepts
// as well. Identifiers are ASCII by the pattern above, so length and bytes
// coincide.
const maxColumnNameBytes = 63

// reservedColumns may never be user columns, matched case-insensitively:
// SQLite folds ASCII identifiers while PostgreSQL treats a quoted identifier
// as case-sensitive, so "createdAt" and "CreatedAt" are two columns on one
// driver and one on the other. Reserving all four spellings is what makes a
// definition mean the same thing on both. dryRunState is not a physical
// column; it is reserved because the wire already uses it.
var reservedColumns = map[string]string{
	"id":          "id",
	"createdat":   "createdAt",
	"updatedat":   "updatedAt",
	"dryrunstate": "dryRunState",
}

// normalizeColumnType maps the accepted spellings to the wire value, so the
// catalogue stores "date" even when the caller wrote the UI label.
func normalizeColumnType(raw string) (ColumnType, error) {
	for _, known := range ColumnTypes {
		if ColumnType(raw) == known {
			return known, nil
		}
	}
	if raw == datetimeAlias {
		return ColumnDate, nil
	}
	return "", fielderr.New("type", "Column type %q is not one of %s.", raw, columnTypeList)
}

// validateColumnName refuses a name outside the pattern, past the byte
// budget, or colliding with a reserved word. It names the reserved word it
// matched so the caller knows which rule fired.
//
// The messages are sentences for the person who typed the name: they reach the
// Add column dialog as written, and a pattern or a byte count is not something
// that person can act on.
func validateColumnName(name string) error {
	if len(name) == 0 || len(name) > maxColumnNameBytes || !columnNamePattern.MatchString(name) {
		return fielderr.New("name", "Column name %q is not valid. Start with a letter, then use only letters, digits and underscores, up to %d characters.", name, maxColumnNameBytes)
	}
	if canonical, reserved := reservedColumns[strings.ToLower(name)]; reserved {
		return fielderr.New("name", "Column name %q is reserved: data tables use %q themselves. Choose another name.", name, canonical)
	}
	return nil
}

// columnRequestError re-addresses a column-list failure for a request that
// carries one column: its name is "name" and its type is "type" there, not an
// entry of a "columns" list.
func columnRequestError(err error) error {
	var failure *fielderr.Error
	if !errors.As(err, &failure) {
		return err
	}
	for _, field := range []string{"type", "unique", "required", "default", "options", "references", "accept"} {
		if strings.HasSuffix(failure.Field, "."+field) {
			return fielderr.At(err, field)
		}
	}
	return fielderr.At(err, "name")
}

// errNameRequired is the refusal of a data table without a name.
func errNameRequired() error {
	return fielderr.New("name", "Name is required. Give this data table a name.")
}

// maxTableNameRunes is what PostgreSQL's catalogue column holds.
const maxTableNameRunes = 255

// tableName is a data table's name as it is stored: without the spaces around
// it, and one both databases take.
func tableName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errNameRequired()
	case utf8.RuneCountInString(name) > maxTableNameRunes:
		return "", fielderr.New("name", "This name is too long. Use at most %d characters.", maxTableNameRunes)
	case strings.ContainsRune(name, 0) || !utf8.ValidString(name):
		return "", fielderr.New("name", "This name has a character in it that cannot be stored. Type it again.")
	}
	return name, nil
}

// ColumnInput is one user column as the caller wrote it: the type may still
// carry the "datetime" UI label, which normalisation maps to the "date"
// wire value before anything is stored or composed.
type ColumnInput struct {
	Name     string
	Type     string
	Unique   bool
	Required bool
	// Default is the value as the caller wrote it (a JSON value), or nil for
	// none. It is coerced to the column's type before anything is stored.
	Default    any
	Options    []string
	References string
	// Accept is a file column's media-type allow-list as the caller wrote
	// it; normalisation lower-cases it and refuses anything that is not a
	// type/subtype or type/* range.
	Accept []string
}

// normalizeColumns validates a definition and stamps catalogue positions in
// the order given. It runs before any SQL is composed, so an invalid
// definition fails without touching the database.
func normalizeColumns(in []ColumnInput) ([]ColumnDef, error) {
	seen := map[string]string{}
	cols := make([]ColumnDef, 0, len(in))
	for i, col := range in {
		nameField := fmt.Sprintf("columns[%d].name", i)
		if err := validateColumnName(col.Name); err != nil {
			return nil, fielderr.At(err, nameField)
		}
		lower := strings.ToLower(col.Name)
		if first, dup := seen[lower]; dup {
			// An exact repeat and a clash of case alone are told apart:
			// `"email" collides with "email" differing only in case` described
			// the first as the second.
			if first == col.Name {
				return nil, fielderr.New(nameField, "Column name %q is already used in this table. Choose another name.", col.Name)
			}
			return nil, fielderr.New(nameField, "Column name %q is too close to the existing column %q: names must differ by more than upper and lower case.", col.Name, first)
		}
		seen[lower] = col.Name
		typ, err := normalizeColumnType(col.Type)
		if err != nil {
			return nil, fielderr.At(err, fmt.Sprintf("columns[%d].type", i))
		}
		def, err := normalizeColumnMeta(i, col, typ)
		if err != nil {
			return nil, err
		}
		def.Position = i
		cols = append(cols, def)
	}
	return cols, nil
}

// normalizeColumnMeta checks what a column says beyond its name and type —
// unique, required, default, options and references — against its type, and
// returns the definition with the default coerced to bind form. Every refusal
// names the column, because the dialog and the API both show it beside the
// field that needs changing.
func normalizeColumnMeta(i int, col ColumnInput, typ ColumnType) (ColumnDef, error) {
	field := func(name string) string { return fmt.Sprintf("columns[%d].%s", i, name) }
	def := ColumnDef{Name: col.Name, Type: typ, Unique: col.Unique, Required: col.Required}
	if typ == ColumnFile {
		return normalizeFileColumn(i, col, def)
	}
	if len(col.Accept) > 0 {
		return ColumnDef{}, fielderr.New(field("accept"), "Column %q is a %s column: only a file column takes a list of accepted media types.", col.Name, typ)
	}
	if col.Unique {
		switch typ {
		case ColumnBoolean:
			return ColumnDef{}, fielderr.New(field("unique"), "A boolean column cannot be unique: it holds only two values. Use a string or number column as the key.")
		case ColumnJSON:
			return ColumnDef{}, fielderr.New(field("unique"), "A json column %q cannot be unique: two spellings of one document are not told apart. Use a string or integer column as the key.", col.Name)
		}
	}
	if typ == ColumnOptions {
		options, err := normalizeOptions(col.Name, col.Options)
		if err != nil {
			return ColumnDef{}, fielderr.At(err, field("options"))
		}
		def.Options = options
	} else if len(col.Options) > 0 {
		return ColumnDef{}, fielderr.New(field("options"), "Column %q is a %s column: only an options column takes a list of allowed values.", col.Name, typ)
	}
	if typ == ColumnReference {
		target := strings.TrimSpace(col.References)
		if target == "" {
			return ColumnDef{}, fielderr.New(field("references"), "Reference column %q needs the id of the data table it points into.", col.Name)
		}
		if col.Default != nil {
			return ColumnDef{}, fielderr.New(field("default"), "Reference column %q cannot have a default: a row id is not known before the row exists.", col.Name)
		}
		def.References = target
	} else if strings.TrimSpace(col.References) != "" {
		return ColumnDef{}, fielderr.New(field("references"), "Column %q is a %s column: only a reference column points into another data table.", col.Name, typ)
	}
	if col.Default != nil {
		bound, err := coerceColumnValue(def, col.Default)
		if err != nil {
			return ColumnDef{}, fielderr.New(field("default"), "The default of column %q does not fit it: %s", col.Name, strings.TrimPrefix(err.Error(), "datastore: "))
		}
		if text, ok := bound.(string); ok && strings.ContainsRune(text, 0) {
			return ColumnDef{}, fielderr.New(field("default"), "The default of column %q holds a NUL character, which a default cannot.", col.Name)
		}
		def.Default = bound
	}
	return def, nil
}

// normalizeOptions validates an options column's allowed values: at least
// one, each non-empty and at most 255 bytes, no repeats, at most
// MaxColumnOptions. Order is kept: it is the order the editor offers them.
func normalizeOptions(column string, in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, fielderr.New("options", "Options column %q needs at least one allowed value.", column)
	}
	if len(in) > MaxColumnOptions {
		return nil, fielderr.New("options", "Options column %q lists %d allowed values, past the maximum %d.", column, len(in), MaxColumnOptions)
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, option := range in {
		if option == "" {
			return nil, fielderr.New("options", "Options column %q has an empty allowed value.", column)
		}
		if len(option) > maxColumnOptionBytes || strings.ContainsRune(option, 0) {
			return nil, fielderr.New("options", "An allowed value of options column %q is longer than %d bytes or holds a NUL character.", column, maxColumnOptionBytes)
		}
		if seen[option] {
			return nil, fielderr.New("options", "Options column %q lists %q twice.", column, option)
		}
		seen[option] = true
		out = append(out, option)
	}
	return out, nil
}

// mintSurrogate returns sixteen hex characters of fresh randomness. It is
// random rather than derived from the datastore id on purpose: a hash is
// deterministic, so a collision is permanent, while a random collision is
// retried against the catalogue's unique constraint.
func mintSurrogate() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("datastore: mint surrogate: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}

// PhysicalTableName is the table a datastore lives in: the configured
// prefix, ds_, and the surrogate. The public id appears in no identifier on
// purpose; see the package doc for the budget that forces it.
func PhysicalTableName(prefix, surrogate string) string {
	return prefix + "ds_" + surrogate
}

// PhysicalPKName is the explicitly-named primary-key constraint on a
// physical table. The name is chosen by this package so PostgreSQL never
// names anything on its own: an unnamed inline PRIMARY KEY would read back
// as <table>_pkey, which is still deterministic, but stating it keeps every
// name in the DDL under one authority.
func PhysicalPKName(prefix, surrogate string) string {
	return prefix + "ds_" + surrogate + "_pkey"
}

// PhysicalIndexName is the deterministic name for a per-column index at the
// given catalogue position. Indexes are named from the surrogate and the
// position, never from the column name, for the budget reason ColumnDef
// states. This ticket creates no per-column indexes; the function fixes the
// rule now so a later ticket cannot invent a colliding one.
func PhysicalIndexName(prefix, surrogate string, position int) string {
	return prefix + "dsidx_" + surrogate + "_" + strconv.Itoa(position)
}

// quoteIdent quotes a bare identifier the way the dialect expects, doubling
// any embedded quote. It mirrors database.quoteIdentifier, which this
// package cannot reuse unexported; the runtime DDL path is not GORM and
// never goes through the migration runner's prefixStatement.
func quoteIdent(dialect, name string) string {
	if dialect == "sqlite" {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// physicalType maps a wire type to the dialect's storage type. The first
// four match n8n so a datastore stays portable: the read side normalises
// SQLite's 0/1 booleans and DATETIME strings back to Go values. Of the rest,
// SQLite stores what it has no type for as canonical text: a decimal as its
// exact digits, a calendar day as YYYY-MM-DD (whose text order is date
// order), and JSON as its canonical encoding.
func physicalType(dialect string, typ ColumnType) (string, error) {
	if dialect == "sqlite" {
		switch typ {
		case ColumnString, ColumnOptions, ColumnJSON, ColumnDecimal, ColumnDateOnly, ColumnFile:
			return "TEXT", nil
		case ColumnNumber:
			return "REAL", nil
		case ColumnInteger, ColumnReference:
			return "INTEGER", nil
		case ColumnBoolean:
			return "BOOLEAN", nil
		case ColumnDate:
			return "DATETIME(3)", nil
		}
	} else {
		switch typ {
		case ColumnString, ColumnOptions, ColumnJSON, ColumnFile:
			return "TEXT", nil
		case ColumnNumber:
			return "DOUBLE PRECISION", nil
		case ColumnInteger, ColumnReference:
			return "BIGINT", nil
		case ColumnDecimal:
			return "NUMERIC", nil
		case ColumnBoolean:
			return "BOOLEAN", nil
		case ColumnDate:
			return "TIMESTAMPTZ(3)", nil
		case ColumnDateOnly:
			return "DATE", nil
		}
	}
	return "", fmt.Errorf("datastore: unknown column type %q for dialect %q", string(typ), dialect)
}

// PhysicalForeignKeyName is the deterministic name of a reference column's
// foreign key, from the surrogate and the column's position for the same
// budget reason as PhysicalIndexName.
func PhysicalForeignKeyName(prefix, surrogate string, position int) string {
	return prefix + "dsfk_" + surrogate + "_" + strconv.Itoa(position)
}

// columnDefinition is one user column's clause in CREATE TABLE or ALTER
// TABLE ADD: the quoted name, the storage type, the default literal when the
// column has one, and for a reference column its foreign key. referenced is
// the physical table a reference column points into, "" otherwise.
//
// The foreign key's delete rule is ReferenceRule: an optional reference is
// emptied (ON DELETE SET NULL) and a required one refuses the delete (the
// default NO ACTION, checked at the end of the statement, so deleting every
// row of a table that references itself still works).
func columnDefinition(dialect, prefix, surrogate string, col ColumnDef, referenced string) string {
	q := func(name string) string { return quoteIdent(dialect, name) }
	typ, err := physicalType(dialect, col.Type)
	if err != nil {
		// Unreachable: normalizeColumns accepted every type before the
		// statement was composed.
		typ = "TEXT"
	}
	clause := q(col.Name) + " " + typ
	if col.Default != nil {
		clause += " DEFAULT " + defaultLiteral(dialect, col.Default)
	}
	if col.Type == ColumnReference && referenced != "" {
		clause += " CONSTRAINT " + q(PhysicalForeignKeyName(prefix, surrogate, col.Position)) +
			" REFERENCES " + q(referenced) + " (" + q("id") + ")"
		if !col.Required {
			clause += " ON DELETE SET NULL"
		}
	}
	return clause
}

// defaultLiteral renders a bound default as SQL text. DDL cannot bind a
// placeholder, so this is the one place a stored value is spelt into a
// statement: text is single-quoted with every quote doubled, numbers are Go's
// own spelling, and a time is the text the driver itself writes, so a
// defaulted cell reads back exactly like a written one. normalizeColumnMeta
// already refused a NUL.
//
// A backslash is literal in SQLite and in PostgreSQL's standard strings, but
// a PostgreSQL server running with standard_conforming_strings off reads
// a backslash before a quote as an escaped quote, so the literal would end
// at a quote the tenant chose and the rest of their default would run as
// SQL. So on PostgreSQL text holding a backslash is written as an escape string, E'...', with every backslash
// doubled: that spelling means the same text whatever the setting.
func defaultLiteral(dialect string, value any) string {
	quote := func(text string) string {
		quoted := "'" + strings.ReplaceAll(text, "'", "''") + "'"
		if dialect != "sqlite" && strings.Contains(text, `\`) {
			quoted = "E'" + strings.ReplaceAll(strings.ReplaceAll(text, `\`, `\\`), "'", "''") + "'"
		}
		return quoted
	}
	switch v := value.(type) {
	case bool:
		if dialect == "sqlite" {
			if v {
				return "1"
			}
			return "0"
		}
		if v {
			return "TRUE"
		}
		return "FALSE"
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(v, 10)
	case time.Time:
		if dialect == "sqlite" {
			return quote(v.UTC().Format(sqliteStampFormat))
		}
		return quote(v.UTC().Format(time.RFC3339Nano))
	case string:
		return quote(v)
	default:
		return quote(fmt.Sprint(v))
	}
}
