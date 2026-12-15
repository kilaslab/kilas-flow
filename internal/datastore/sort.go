package datastore

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// This file is the row listing's sort layer (FEAT-5g42rz, first slice). A
// listing orders by the caller's sort keys and then by id ascending, so the
// order is total and keyset pagination stays exact under concurrent inserts.
//
// NULL placement is pinned the same on both drivers: a NULL is the smallest
// value, first in ascending order and last in descending order. SQLite
// already sorts that way; PostgreSQL sorts NULL as the largest value, so the
// ORDER BY spells NULLS FIRST or NULLS LAST explicitly and the keyset
// predicate below follows the same rule.

// MaxSortKeys caps the number of sort keys on one listing. Each key widens
// the keyset predicate by one OR branch, so the cap bounds the statement.
const MaxSortKeys = 5

// SortKey is one ordering key: a column and its direction.
type SortKey struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// ParseSortKeys reads the wire spelling shared by the API, the SDK and the
// Data table node: "column" or "column:asc" or "column:desc", one key per
// entry, entries also splittable on commas. Empty entries are skipped.
func ParseSortKeys(entries []string) ([]SortKey, error) {
	var keys []SortKey
	for _, entry := range entries {
		for _, part := range strings.Split(entry, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, dir, _ := strings.Cut(part, ":")
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, fmt.Errorf("datastore: sort key %q names no column", part)
			}
			key := SortKey{Column: name}
			switch strings.ToLower(strings.TrimSpace(dir)) {
			case "", "asc", "ascending":
			case "desc", "descending":
				key.Desc = true
			default:
				return nil, fmt.Errorf("datastore: sort key %q has direction %q, want asc or desc", part, dir)
			}
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// String renders a key in the wire spelling ParseSortKeys reads.
func (k SortKey) String() string {
	if k.Desc {
		return k.Column + ":desc"
	}
	return k.Column + ":asc"
}

// resolvedSort is a sort key resolved against the catalogue: the canonical
// column definition plus the direction.
type resolvedSort struct {
	col  ColumnDef
	desc bool
}

// resolveSortKeys resolves every key against the live columns, refusing an
// unknown column, a duplicate, and more than MaxSortKeys keys. A key on id
// ends the list: id is unique, so nothing after it can change the order,
// and the implicit id tiebreaker is then dropped.
func resolveSortKeys(cols []ColumnDef, keys []SortKey) ([]resolvedSort, bool, error) {
	if len(keys) > MaxSortKeys {
		return nil, false, fmt.Errorf("datastore: at most %d sort keys, got %d", MaxSortKeys, len(keys))
	}
	out := make([]resolvedSort, 0, len(keys))
	seen := map[string]bool{}
	for _, key := range keys {
		col, err := resolveFilterColumn(key.Column, cols)
		if err != nil {
			return nil, false, err
		}
		if col.Type == ColumnFile {
			return nil, false, fmt.Errorf("datastore: column %q is a file column and cannot be sorted on", col.Name)
		}
		if col.Type == ColumnJSON {
			// Documents have no order a person would expect; the text
			// order of their canonical form would sort anyway, silently.
			return nil, false, fmt.Errorf("datastore: column %q is a json column and cannot be sorted on", col.Name)
		}
		lower := strings.ToLower(col.Name)
		if seen[lower] {
			return nil, false, fmt.Errorf("datastore: column %q appears twice in the sort", col.Name)
		}
		seen[lower] = true
		out = append(out, resolvedSort{col: col, desc: key.Desc})
		if lower == "id" {
			return out, true, nil
		}
	}
	return out, false, nil
}

// sortSignature names the resolved order in the cursor, so a cursor issued
// for one sort is refused under another instead of skipping or repeating
// rows silently.
func sortSignature(keys []resolvedSort) string {
	parts := make([]string, len(keys))
	for i, key := range keys {
		parts[i] = SortKey{Column: key.col.Name, Desc: key.desc}.String()
	}
	return strings.Join(parts, ",")
}

// orderByClause renders " ORDER BY ..." for the resolved keys plus the id
// tiebreaker unless a key already is id.
func orderByClause(dialect string, keys []resolvedSort, endsOnID bool) string {
	parts := make([]string, 0, len(keys)+1)
	for _, key := range keys {
		quoted := sortExpr(dialect, key.col)
		switch {
		case strings.EqualFold(key.col.Name, "id"):
			// id is never NULL; no placement clause needed.
			if key.desc {
				parts = append(parts, quoted+" DESC")
			} else {
				parts = append(parts, quoted+" ASC")
			}
		case key.desc:
			parts = append(parts, quoted+" DESC NULLS LAST")
		default:
			parts = append(parts, quoted+" ASC NULLS FIRST")
		}
	}
	if !endsOnID {
		parts = append(parts, quoteIdent(dialect, "id")+" ASC")
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}

// rowCursorV2Prefix carries the sorted values beside the id. The v1 format
// (id only) is still issued and accepted for an unsorted listing.
const rowCursorV2Prefix = "row-v2"

// sortedCursor is the v2 cursor payload. Values are rendered to strings so a
// float or a timestamp survives the round trip exactly; a nil entry is a
// NULL.
type sortedCursor struct {
	Sort   string    `json:"s"`
	Values []*string `json:"v"`
	ID     int64     `json:"i"`
}

func encodeSortedCursor(keys []resolvedSort, row Row) (string, error) {
	cur := sortedCursor{Sort: sortSignature(keys), Values: make([]*string, len(keys))}
	id, ok := row["id"].(int64)
	if !ok {
		return "", fmt.Errorf("datastore: row has no integer id to pin the cursor")
	}
	cur.ID = id
	for i, key := range keys {
		raw := row[key.col.Name]
		if raw == nil {
			continue
		}
		s, err := cursorValueString(key.col, raw)
		if err != nil {
			return "", err
		}
		cur.Values[i] = &s
	}
	payload, err := json.Marshal(cur)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(append([]byte(rowCursorV2Prefix+"\x00"), payload...)), nil
}

// cursorValueString renders one sorted value losslessly.
func cursorValueString(col ColumnDef, raw any) (string, error) {
	switch v := raw.(type) {
	case string:
		return v, nil
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case bool:
		return strconv.FormatBool(v), nil
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano), nil
	default:
		return "", fmt.Errorf("datastore: column %q holds %T, which a sorted cursor cannot carry", col.Name, raw)
	}
}

// cursorBindValue turns a cursor string back into the bind value the column
// compares against.
func cursorBindValue(col ColumnDef, s string) (any, error) {
	if strings.EqualFold(col.Name, "id") {
		return strconv.ParseInt(s, 10, 64)
	}
	switch col.Type {
	case ColumnString:
		return s, nil
	case ColumnNumber:
		return strconv.ParseFloat(s, 64)
	case ColumnInteger, ColumnReference:
		return strconv.ParseInt(s, 10, 64)
	case ColumnDecimal, ColumnDateOnly, ColumnOptions:
		// Each reads back as its canonical text, which is also what it
		// binds as on both drivers.
		return s, nil
	case ColumnBoolean:
		return strconv.ParseBool(s)
	case ColumnDate:
		return parseDateValue(col.Name, s)
	default:
		return nil, fmt.Errorf("datastore: unknown column type %q", string(col.Type))
	}
}

// decodeSortedCursor inverts encodeSortedCursor and checks it was issued for
// this exact order.
func decodeSortedCursor(cursor string, keys []resolvedSort) ([]any, int64, error) {
	malformed := fmt.Errorf("%w: row cursor is malformed", ErrInvalidRowCursor)
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, 0, malformed
	}
	prefix, payload, found := strings.Cut(string(decoded), "\x00")
	if !found {
		return nil, 0, malformed
	}
	if prefix == rowCursorPrefix {
		return nil, 0, fmt.Errorf("%w: the cursor was issued for an unsorted listing; start again without a cursor", ErrInvalidRowCursor)
	}
	if prefix != rowCursorV2Prefix {
		return nil, 0, malformed
	}
	var cur sortedCursor
	if err := json.Unmarshal([]byte(payload), &cur); err != nil || cur.ID < 0 {
		return nil, 0, malformed
	}
	if cur.Sort != sortSignature(keys) {
		return nil, 0, fmt.Errorf("%w: the cursor was issued for sort %q, not %q; start again without a cursor", ErrInvalidRowCursor, cur.Sort, sortSignature(keys))
	}
	if len(cur.Values) != len(keys) {
		return nil, 0, malformed
	}
	values := make([]any, len(keys))
	for i, key := range keys {
		if cur.Values[i] == nil {
			continue
		}
		v, err := cursorBindValue(key.col, *cur.Values[i])
		if err != nil {
			return nil, 0, malformed
		}
		values[i] = v
	}
	return values, cur.ID, nil
}

// keysetPredicate renders the "row comes after the cursor" predicate for the
// lexicographic order (k1, ..., kn, id). It is the OR, over each position i,
// of "every earlier key equals the cursor's value and key i is strictly
// after it", plus "every key equals and id is greater" when id is the
// implicit tiebreaker. NULL is the smallest value of every key, matching
// orderByClause:
//
//	ascending,  cursor NULL:     after = k IS NOT NULL
//	ascending,  cursor v:        after = k > v
//	descending, cursor NULL:     nothing comes after (branch dropped)
//	descending, cursor v:        after = (k < v OR k IS NULL)
//
// and "equals" is k IS NULL for a NULL cursor value, k = v otherwise.
func keysetPredicate(dialect string, keys []resolvedSort, endsOnID bool, values []any, afterID int64) (string, []any) {
	var branches []string
	var args []any
	var eqParts []string
	var eqArgs []any
	for i, key := range keys {
		quoted := sortExpr(dialect, key.col)
		holder := bindHolder(dialect, key.col)
		v := values[i]
		isID := strings.EqualFold(key.col.Name, "id")
		if isID {
			v = afterID
		}
		var after string
		var afterArgs []any
		switch {
		case v == nil && !key.desc:
			after = quoted + " IS NOT NULL"
		case v == nil && key.desc:
			after = ""
		case !key.desc:
			after = quoted + " > " + holder
			afterArgs = []any{bindSortValue(dialect, key.col, v)}
		case isID:
			after = quoted + " < " + holder
			afterArgs = []any{v}
		default:
			after = "(" + quoted + " < " + holder + " OR " + quoted + " IS NULL)"
			afterArgs = []any{bindSortValue(dialect, key.col, v)}
		}
		if after != "" {
			branch := append(append([]string{}, eqParts...), after)
			branches = append(branches, "("+strings.Join(branch, " AND ")+")")
			args = append(args, eqArgs...)
			args = append(args, afterArgs...)
		}
		if v == nil {
			eqParts = append(eqParts, quoted+" IS NULL")
		} else {
			eqParts = append(eqParts, quoted+" = "+holder)
			eqArgs = append(eqArgs, bindSortValue(dialect, key.col, v))
		}
	}
	if !endsOnID {
		branch := append(append([]string{}, eqParts...), quoteIdent(dialect, "id")+" > ?")
		branches = append(branches, "("+strings.Join(branch, " AND ")+")")
		args = append(args, eqArgs...)
		args = append(args, afterID)
	}
	if len(branches) == 0 {
		// Unreachable: the id tiebreaker or an id key always yields a branch.
		return "1 = 0", nil
	}
	return "(" + strings.Join(branches, " OR ") + ")", args
}

// sqliteStampFormat is the text the SQLite driver writes for a time.Time, so
// a bound cursor value and a stored value reach strftime as the same text.
const sqliteStampFormat = "2006-01-02 15:04:05.999999999-07:00"

// isDateColumn reports a column compared as a timestamp: a user date column
// or one of the system stamps.
func isDateColumn(col ColumnDef) bool {
	return col.Type == ColumnDate && !strings.EqualFold(col.Name, "id")
}

// sortExpr is the expression a key orders and compares by. On SQLite a date
// is text whose spelling varies by writer (the driver's time.Time text, the
// millisecond strftime stamp, second-precision CURRENT_TIMESTAMP), so text
// order is not time order; both the ORDER BY and the keyset predicate go
// through the same strftime so they agree. PostgreSQL compares timestamptz
// natively.
//
// A decimal on SQLite is its canonical text, whose order is not numeric, so
// it orders and compares as REAL there; PostgreSQL's NUMERIC orders exactly.
func sortExpr(dialect string, col ColumnDef) string {
	quoted := quoteIdent(dialect, col.Name)
	if dialect == "sqlite" && isDateColumn(col) {
		return "strftime('%Y-%m-%d %H:%M:%f', " + quoted + ")"
	}
	if dialect == "sqlite" && col.Type == ColumnDecimal {
		return "CAST(" + quoted + " AS REAL)"
	}
	return quoted
}

// bindHolder is the placeholder a cursor value binds through, wrapped the
// same way as sortExpr.
func bindHolder(dialect string, col ColumnDef) string {
	if dialect == "sqlite" && isDateColumn(col) {
		return "strftime('%Y-%m-%d %H:%M:%f', ?)"
	}
	if dialect == "sqlite" && col.Type == ColumnDecimal {
		return "CAST(? AS REAL)"
	}
	return "?"
}

// bindSortValue renders a SQLite date as the driver's own text so strftime
// sees what it sees for a stored value.
func bindSortValue(dialect string, col ColumnDef, v any) any {
	if t, ok := v.(time.Time); ok && dialect == "sqlite" && isDateColumn(col) {
		return t.UTC().Format(sqliteStampFormat)
	}
	return v
}
