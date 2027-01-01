package datastore

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// This file is the row-store filter layer (FEAT-nrfg6e). It owns the n8n
// filter surface, the keyset cursor, and the page-size bounds. It composes
// SQL text but never touches the driver: values leave here as bound args
// only, and every column name is resolved against the catalogue before it
// is quoted.

// Condition is one n8n data-table filter operator. The set comes from n8n's
// own type union (design-refs/n8n-v2 shot 32), not from the screenshot,
// which did not render as a plain listbox: eq, neq, like, ilike, gt, gte,
// lt, lte. isEmpty and isNotEmpty complete the service surface the ticket
// names.
type Condition string

const (
	CondEq         Condition = "eq"
	CondNeq        Condition = "neq"
	CondLike       Condition = "like"
	CondILike      Condition = "ilike"
	CondGt         Condition = "gt"
	CondGte        Condition = "gte"
	CondLt         Condition = "lt"
	CondLte        Condition = "lte"
	CondIsEmpty    Condition = "isEmpty"
	CondIsNotEmpty Condition = "isNotEmpty"
)

// supportedConditions is the refusal message's source of truth: an
// unrecognised operator is an error naming this set, never a dropped
// predicate. A map of operator to fragment would miss into the zero string
// and compose a WHERE clause that still parses with the predicate gone; the
// switch in conditionFragment cannot be used that way.
const supportedConditions = "eq, neq, like, ilike, gt, gte, lt, lte, isEmpty, isNotEmpty"

// TakesValue reports whether a condition compares with a value. Emptiness
// does not, so whatever a filter carries beside it is ignored.
func (condition Condition) TakesValue() bool {
	return condition != CondIsEmpty && condition != CondIsNotEmpty
}

// FilterCondition is one predicate in the service-API shape:
// {columnName, condition, value}. The node speaks keyName/keyValue instead;
// NodeConditionsToFilter maps between the two.
type FilterCondition struct {
	Column    string    `json:"columnName"`
	Condition Condition `json:"condition"`
	Value     any       `json:"value,omitempty"`
}

// Filter is the service-API envelope: {type: and|or, filters: [...]}, with
// optional nested groups joined by the same type. A group is a Filter of its
// own, so "status = open AND (tier = pro OR seats > 10)" is one condition and
// one group.
type Filter struct {
	Type       string            `json:"type"`
	Conditions []FilterCondition `json:"filters"`
	Groups     []Filter          `json:"groups,omitempty" doc:"Nested groups, each {type, filters, groups}, joined to the filters by this level's type. At most 4 levels deep and 100 conditions in all"`
}

const (
	// MaxFilterDepth bounds how deeply groups nest, counting the top level.
	MaxFilterDepth = 4
	// MaxFilterConditions bounds the conditions across every level, so one
	// request cannot compile to a statement the database spends seconds
	// planning.
	MaxFilterConditions = 100
)

// IsEmpty is true when the filter holds no condition at any level: it would
// compile to no predicate. A write refuses such a filter rather than
// touching every row.
func (f *Filter) IsEmpty() bool {
	if f == nil {
		return true
	}
	if len(f.Conditions) > 0 {
		return false
	}
	for i := range f.Groups {
		if !f.Groups[i].IsEmpty() {
			return false
		}
	}
	return true
}

// isFlatSingle is true for a filter that is exactly one condition and no
// groups: the shape the single-statement upserts recognise.
func (f *Filter) isFlatSingle() bool {
	return f != nil && len(f.Conditions) == 1 && len(f.Groups) == 0
}

// filterJoin reads a level's type the way buildFilterGroup does, so the two
// never disagree on which levels join alike: "and" or "or", or "" when the
// type is not one the compiler takes.
func filterJoin(typ string) string {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "and", "all", "all conditions", "all condition":
		return "and"
	case "or", "any", "any condition", "any conditions", "":
		return "or"
	default:
		return ""
	}
}

// Flatten returns the one-level filter that matches exactly the rows f
// matches, and false when there is none. A group folds into its parent when
// it joins the same way, or holds a single condition (whose join cannot
// matter), and a level whose only member is a group takes that group's join.
// "a AND (b AND c)" flattens; "a AND (b OR c)" does not.
//
// It exists for the consumers whose filter model is flat: n8n's Data table
// node, which a workflow exports to. A filter that flattens leaves without
// loss; one that does not is the exporter's to report, never to rewrite
// into something that reads other rows. A group with no conditions does not
// flatten either: the compiler refuses it, so its meaning is not to be
// guessed at.
func (f *Filter) Flatten() (*Filter, bool) {
	if f == nil {
		return nil, true
	}
	join := filterJoin(f.Type)
	if join == "" {
		return nil, false
	}
	out := &Filter{Type: join, Conditions: append([]FilterCondition(nil), f.Conditions...)}
	members := make([]*Filter, 0, len(f.Groups))
	for i := range f.Groups {
		if f.Groups[i].IsEmpty() {
			return nil, false
		}
		flat, ok := f.Groups[i].Flatten()
		if !ok {
			return nil, false
		}
		members = append(members, flat)
	}
	if len(out.Conditions) == 0 && len(members) == 1 {
		return members[0], true
	}
	for _, member := range members {
		if member.Type != join && len(member.Conditions) != 1 {
			return nil, false
		}
		out.Conditions = append(out.Conditions, member.Conditions...)
	}
	return out, true
}

// NodeFilterCondition is one condition row in the node's parameter shape,
// verbatim from the DOM (design-refs/n8n-v2 shot 31):
// filters.conditions[i].keyName (Column), .condition (default eq),
// .keyValue (Value).
type NodeFilterCondition struct {
	KeyName   string    `json:"keyName"`
	Condition Condition `json:"condition"`
	KeyValue  any       `json:"keyValue"`
}

// NodeMatchToFilterType maps the Get row(s) Must Match control to the
// service envelope: Any Condition matches any (or), All Conditions matches
// all (and). Matching is case-insensitive and accepts the bare and/or the
// service values already, so a caller holding either spelling converges.
func NodeMatchToFilterType(match string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(match)) {
	case "any", "any condition", "any conditions", "or":
		return "or", nil
	case "all", "all conditions", "all condition", "and":
		return "and", nil
	default:
		return "", fmt.Errorf("datastore: unknown match mode %q, want Any condition or All conditions", match)
	}
}

// NodeConditionsToFilter maps the node's condition rows to the service
// filter: keyName becomes columnName, keyValue becomes value, and the Must
// Match mode becomes the envelope type. The table update operation the node
// lists is surfaced as Rename; it never reaches this filter path.
func NodeConditionsToFilter(match string, conds []NodeFilterCondition) (*Filter, error) {
	typ, err := NodeMatchToFilterType(match)
	if err != nil {
		return nil, err
	}
	out := &Filter{Type: typ}
	for _, c := range conds {
		out.Conditions = append(out.Conditions, FilterCondition{
			Column:    c.KeyName,
			Condition: c.Condition,
			Value:     c.KeyValue,
		})
	}
	return out, nil
}

// conditionFragment resolves every filter operator through one Go switch to
// a compile-time SQL fragment plus its placeholder count. An unrecognised
// operator is an error naming the supported set.
//
// Dialect matters only for the LIKE pair, and the mapping is explicit per
// driver because the defaults disagree silently: PostgreSQL LIKE is
// case-sensitive with ILIKE as the insensitive one, while SQLite has no
// ILIKE and its LIKE is case-insensitive for ASCII. So like is the
// case-sensitive match on both (GLOB on SQLite, LIKE on PostgreSQL) and
// ilike is the insensitive one (LIKE on SQLite, ILIKE on PostgreSQL). A
// fixture asserting like/ilike equivalence across drivers pins this.
func conditionFragment(dialect string, cond Condition) (string, int, error) {
	switch cond {
	case CondEq:
		return "= ?", 1, nil
	case CondNeq:
		return "<> ?", 1, nil
	case CondLike:
		if dialect == "sqlite" {
			return "GLOB ?", 1, nil
		}
		return "LIKE ?", 1, nil
	case CondILike:
		if dialect == "postgres" {
			return "ILIKE ?", 1, nil
		}
		return "LIKE ?", 1, nil
	case CondGt:
		return "> ?", 1, nil
	case CondGte:
		return ">= ?", 1, nil
	case CondLt:
		return "< ?", 1, nil
	case CondLte:
		return "<= ?", 1, nil
	case CondIsEmpty:
		return "IS EMPTY", 0, nil
	case CondIsNotEmpty:
		return "IS NOT EMPTY", 0, nil
	default:
		return "", 0, fmt.Errorf("datastore: unsupported filter condition %q, want one of %s", string(cond), supportedConditions)
	}
}

// likePatternToGlob translates a LIKE pattern to the GLOB pattern matching
// the same strings, so the case-sensitive like on SQLite agrees with LIKE
// on PostgreSQL: % becomes *, _ becomes ?, and every GLOB metacharacter in
// the literal text is bracketed. A backslash is literal text here; on
// PostgreSQL it is too, but in front of a wildcard (likePatternForPostgres).
func likePatternToGlob(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern))
	for _, r := range pattern {
		switch r {
		case '*', '?', '[', ']', '\\':
			b.WriteRune('[')
			b.WriteRune(r)
			b.WriteRune(']')
		case '%':
			b.WriteString("*")
		case '_':
			b.WriteString("?")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// likePatternForPostgres doubles a backslash that stands in front of anything
// but a wildcard or another backslash. PostgreSQL drops such a backslash from
// the pattern, so that a path like C:\files never matched itself, and refuses
// one at the end. In front of %, _ and \ it stays the escape people use.
func likePatternForPostgres(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern))
	for i := 0; i < len(pattern); i++ {
		b.WriteByte(pattern[i])
		if pattern[i] != '\\' {
			continue
		}
		if i+1 < len(pattern) && strings.IndexByte(`%_\`, pattern[i+1]) >= 0 {
			i++
			b.WriteByte(pattern[i])
			continue
		}
		b.WriteByte('\\')
	}
	return b.String()
}

// postgresPatternText is what a pattern is matched against. PostgreSQL has no
// LIKE for a number, a boolean or a time and fails the statement, where SQLite
// matches their text.
func postgresPatternText(col ColumnDef) string {
	quoted := quoteIdent("postgres", col.Name)
	switch col.Type {
	case ColumnNumber, ColumnBoolean:
		return "CAST(" + quoted + " AS TEXT)"
	case ColumnDate:
		return "to_char(" + quoted + " AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS.MS')"
	default:
		return quoted
	}
}

// isStampColumn reports the two times the database itself writes.
func isStampColumn(col ColumnDef) bool {
	return col.Name == "createdAt" || col.Name == "updatedAt"
}

// resolveFilterColumn resolves a filter's column name against the
// catalogue's live columns plus the system columns the node's Column select
// offers (id, createdAt, updatedAt). Quoting is the second line of defence,
// never the first: a name that is a legal identifier but belongs to no
// column of this datastore is rejected before any SQL text is built.
// Matching is case-insensitive so the two drivers agree; the returned
// definition carries the catalogue's canonical spelling, which is what gets
// quoted. dryRunState is reserved, not physical, so filtering on it is a
// reserved-word error rather than "unknown".
func resolveFilterColumn(name string, cols []ColumnDef) (ColumnDef, error) {
	for _, col := range cols {
		if strings.EqualFold(col.Name, name) {
			return col, nil
		}
	}
	switch strings.ToLower(name) {
	case "id":
		return ColumnDef{Name: "id", Type: ColumnNumber}, nil
	case "createdat":
		return ColumnDef{Name: "createdAt", Type: ColumnDate}, nil
	case "updatedat":
		return ColumnDef{Name: "updatedAt", Type: ColumnDate}, nil
	}
	if canonical, reserved := reservedColumns[strings.ToLower(name)]; reserved {
		return ColumnDef{}, fmt.Errorf("datastore: column name %q is reserved (reserved word %q)", name, canonical)
	}
	return ColumnDef{}, fmt.Errorf("datastore: unknown column %q", name)
}

// buildFilterClause renders the WHERE clause (with leading space, without
// the WHERE when the filter is empty) and the bound args. Values reach the
// database only as ? placeholders: the composed text never contains a byte
// of a supplied value. An unknown column or operator aborts before any
// statement is emitted.
func buildFilterClause(dialect string, cols []ColumnDef, filter *Filter) (string, []any, error) {
	if filter.IsEmpty() {
		if filter != nil && len(filter.Groups) > 0 {
			return "", nil, fmt.Errorf("datastore: a filter group needs at least one condition")
		}
		return "", nil, nil
	}
	count := 0
	expr, args, err := buildFilterGroup(dialect, cols, filter, 1, &count)
	if err != nil {
		return "", nil, err
	}
	return " WHERE " + expr, args, nil
}

// buildFilterGroup renders one level of a filter, parenthesised, and its
// groups below it. depth counts the top level as 1; count runs across every
// level so the cap holds for the whole tree.
func buildFilterGroup(dialect string, cols []ColumnDef, filter *Filter, depth int, count *int) (string, []any, error) {
	if depth > MaxFilterDepth {
		return "", nil, fmt.Errorf("datastore: filter groups nest at most %d levels deep", MaxFilterDepth)
	}
	if len(filter.Conditions) == 0 && len(filter.Groups) == 0 {
		return "", nil, fmt.Errorf("datastore: a filter group needs at least one condition")
	}
	*count += len(filter.Conditions)
	if *count > MaxFilterConditions {
		return "", nil, fmt.Errorf("datastore: a filter holds at most %d conditions across all groups", MaxFilterConditions)
	}
	joiner := ""
	switch filterJoin(filter.Type) {
	case "and":
		joiner = " AND "
	case "or":
		joiner = " OR "
	default:
		return "", nil, fmt.Errorf("datastore: unknown filter type %q, want and or or", filter.Type)
	}
	parts := make([]string, 0, len(filter.Conditions)+len(filter.Groups))
	var args []any
	for _, c := range filter.Conditions {
		col, err := resolveFilterColumn(c.Column, cols)
		if err != nil {
			return "", nil, err
		}
		fragment, placeholders, err := conditionFragment(dialect, c.Condition)
		if err != nil {
			return "", nil, err
		}
		if col.Type == ColumnFile && placeholders != 0 {
			// A file cell's text is its metadata, which no comparison
			// would match the way a person means: whether it holds a file
			// is the one question it answers.
			return "", nil, fmt.Errorf("datastore: column %q is a file column; filter it with isEmpty or isNotEmpty, not %q", col.Name, string(c.Condition))
		}
		quoted := quoteIdent(dialect, col.Name)
		switch {
		case placeholders == 0:
			// Emptiness is null for every type, plus the empty string
			// for text: a string column holding "" reads empty in the
			// grid while a number holding 0 does not.
			empty := quoted + " IS NULL"
			if col.Type == ColumnString {
				empty = "(" + quoted + " IS NULL OR " + quoted + " = '')"
			}
			if c.Condition == CondIsEmpty {
				parts = append(parts, empty)
			} else {
				parts = append(parts, "NOT "+empty)
			}
		case c.Value == nil && c.Condition == CondEq:
			parts = append(parts, quoted+" IS NULL")
		case c.Value == nil && c.Condition == CondNeq:
			parts = append(parts, quoted+" IS NOT NULL")
		case c.Value == nil:
			return "", nil, fmt.Errorf("datastore: filter on column %q with condition %q needs a value", col.Name, string(c.Condition))
		default:
			arg, err := coerceFilterValue(col, c.Condition, c.Value)
			if err != nil {
				return "", nil, err
			}
			if dialect == "postgres" {
				if err := checkPostgresText(col.Name, arg); err != nil {
					return "", nil, err
				}
				// The column holds milliseconds. Cut off, a bound between two of them
				// would be the earlier one: no longer after it.
				if c.Condition != CondLt && c.Condition != CondGte {
					arg = postgresDate(arg)
				}
			}
			if (c.Condition == CondLike || c.Condition == CondILike) && !patternMatchable(col.Type) {
				// PostgreSQL stores these as BIGINT, NUMERIC or DATE, which
				// LIKE does not take: the statement would fail there as a
				// server error while SQLite, storing them as text or
				// integers, answered. Refused on both, so the drivers agree.
				return "", nil, fmt.Errorf("datastore: column %q is a %s column; filter it with eq, neq, gt, gte, lt, lte, isEmpty or isNotEmpty, not %q", col.Name, col.Type, string(c.Condition))
			}
			if dialect == "sqlite" && (c.Condition == CondLike || c.Condition == CondILike) {
				pattern, ok := arg.(string)
				if !ok {
					return "", nil, fmt.Errorf("datastore: filter on column %q with condition %q needs a string pattern", col.Name, string(c.Condition))
				}
				if c.Condition == CondLike {
					arg = likePatternToGlob(pattern)
				} else {
					arg = pattern
				}
			}
			if isOrdering(c.Condition) {
				if col.Type == ColumnJSON {
					// Two documents have no order a person would expect,
					// and the text order of their canonical form would
					// answer anyway, silently.
					return "", nil, fmt.Errorf("datastore: column %q is a json column; filter it with eq, neq, like, ilike, isEmpty or isNotEmpty, not %q", col.Name, string(c.Condition))
				}
				if col.Type == ColumnDecimal && dialect == "sqlite" {
					// SQLite keeps a decimal as its canonical text, whose
					// order is not numeric ("10" < "9"), so the range
					// conditions compare it as a number. Equality stays on
					// the text, which is exact because the text is canonical.
					parts = append(parts, "CAST("+quoted+" AS REAL) "+strings.TrimSuffix(fragment, "?")+"CAST(? AS REAL)")
					args = append(args, arg)
					continue
				}
			}
			switch {
			case dialect == "postgres" && (c.Condition == CondLike || c.Condition == CondILike):
				if pattern, ok := arg.(string); ok {
					arg = likePatternForPostgres(pattern)
				}
				parts = append(parts, postgresPatternText(col)+" "+fragment)
			case dialect == "sqlite" && col.Type == ColumnDate && (c.Condition == CondLike || c.Condition == CondILike):
				// The stored text ends in a zone, and has no milliseconds when they are
				// zero. This is the text that PostgreSQL matches.
				parts = append(parts, sortExpr(dialect, col)+" "+fragment)
			case dialect == "sqlite" && isStampColumn(col) && c.Condition != CondLike && c.Condition != CondILike:
				// SQLite's own stamps are stored without a zone, and a bound
				// time is text with one, so the two never compared equal.
				parts = append(parts, sortExpr(dialect, col)+" "+strings.TrimSuffix(fragment, "?")+bindHolder(dialect, col))
				arg = bindSortValue(dialect, col, arg)
			default:
				parts = append(parts, quoted+" "+fragment)
			}
			args = append(args, arg)
		}
	}
	for i := range filter.Groups {
		expr, groupArgs, err := buildFilterGroup(dialect, cols, &filter.Groups[i], depth+1, count)
		if err != nil {
			return "", nil, err
		}
		parts = append(parts, expr)
		args = append(args, groupArgs...)
	}
	return "(" + strings.Join(parts, joiner) + ")", args, nil
}

// patternMatchable reports whether like and ilike may filter a column of
// this type. The four n8n types keep the behaviour they always had; of the
// types FEAT-z90r5a added, the ones PostgreSQL stores as text (options and
// json) take a pattern and the rest do not.
func patternMatchable(typ ColumnType) bool {
	switch typ {
	case ColumnInteger, ColumnDecimal, ColumnDateOnly, ColumnReference:
		return false
	default:
		return true
	}
}

// isOrdering reports whether a condition compares by order rather than by
// equality or pattern.
func isOrdering(cond Condition) bool {
	return cond == CondGt || cond == CondGte || cond == CondLt || cond == CondLte
}

// coerceFilterValue coerces a filter value the way the write path coerces
// it, with three filter-specific rules: LIKE patterns must be strings, the
// system id column binds as an integer rather than a float, and a value that
// spells one of the column's type is read as it. A condition's value is typed
// into a text box, so "10" is how a person writes the number.
func coerceFilterValue(col ColumnDef, cond Condition, value any) (any, error) {
	if cond == CondLike || cond == CondILike {
		switch v := value.(type) {
		case string:
			return v, nil
		case []byte:
			return string(v), nil
		default:
			return nil, fmt.Errorf("datastore: filter on column %q with condition %q needs a string pattern, got %T", col.Name, string(cond), value)
		}
	}
	if strings.EqualFold(col.Name, "id") {
		id, err := coerceIntID(value)
		if err != nil {
			return nil, fmt.Errorf("datastore: filter on column %q needs an integer id: %w", col.Name, err)
		}
		return id, nil
	}
	if col.Type == ColumnDate {
		if text, ok := value.(string); ok {
			if got, err := parseDateText(col.Name, text); err == nil {
				value = got
			}
		}
		// "No end" is often the last second of 9999 in the caller's own zone.
		// Such a bound is kept inside the years a row can have, not refused.
		if got, ok := value.(time.Time); ok && !inJSONYears(got) {
			value = time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)
			if got.UTC().Year() > 9999 {
				value = time.Date(9999, 12, 31, 23, 59, 59, 999_000_000, time.UTC)
			}
		}
	}
	return coerceColumnValue(col, spelledValue(col.Type, value))
}

// spelledValue is a filter's value in the type of its column where it spells
// one: "10" for a number, "true" for a boolean, 10 for a text. Any other is
// left as it is, for the column to refuse.
func spelledValue(kind ColumnType, value any) any {
	switch typed := value.(type) {
	case string:
		text := strings.TrimSpace(typed)
		switch kind {
		case ColumnNumber:
			if number, err := strconv.ParseFloat(text, 64); err == nil {
				return number
			}
		case ColumnBoolean:
			if text == "true" || text == "false" {
				return text == "true"
			}
		}
	case float64:
		if kind == ColumnString {
			return strconv.FormatFloat(typed, 'f', -1, 64)
		}
	case bool:
		if kind == ColumnString {
			return strconv.FormatBool(typed)
		}
	}
	return value
}

// DefaultRowPageSize and MaxRowPageSize bound a row listing the way the
// execution bounds bound history: a missing limit reads the default, a
// limit past the maximum is clamped. ReturnAll bypasses both by design —
// the node exposes it beside the limit — and the caller owns the size.
const (
	DefaultRowPageSize = 25
	MaxRowPageSize     = 100
)

// RowQuery is one row listing: the filter, the keyset cursor pinning the
// last id seen, and the limit. LimitPerInputRow is a node concern, not a
// store one: the node calls List once per input item with Limit set to the
// per-row value, so the store only ever sees one limit.
type RowQuery struct {
	Filter    *Filter
	Cursor    string
	Limit     int
	ReturnAll bool
	// Sort orders the listing by these keys, then by id ascending. Empty
	// keeps id order and the v1 cursor.
	Sort []SortKey
	// Select limits each returned row to these user columns plus id,
	// createdAt and updatedAt. Empty returns every column.
	Select []string
}

// RowPage is one page of rows in the query's order with the cursor for the
// next.
type RowPage struct {
	Rows       []Row
	NextCursor string
}

// rowCursorPrefix versions the row cursor wire format, so carrying a sorted
// value beside the id later is a new version rather than a format change.
const rowCursorPrefix = "row-v1"

// encodeRowCursor pins the last id seen. Pagination is keyset on the
// integer id alone rather than on (createdAt, id): both drivers stamp at
// millisecond precision so ties are ordinary, and a single integer drops
// the timestamp round-trip. A row inserted while a client pages lands past
// every issued cursor, so it cannot shift rows onto a page already read.
func encodeRowCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(rowCursorPrefix + "\x00" + strconv.FormatInt(id, 10)))
}

// decodeRowCursor inverts encodeRowCursor. A cursor from another format is
// an error, never a row offset.
func decodeRowCursor(cursor string) (int64, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("%w: row cursor is malformed", ErrInvalidRowCursor)
	}
	prefix, raw, found := strings.Cut(string(decoded), "\x00")
	if !found || prefix != rowCursorPrefix {
		return 0, fmt.Errorf("%w: row cursor is malformed", ErrInvalidRowCursor)
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("%w: row cursor is malformed", ErrInvalidRowCursor)
	}
	return id, nil
}

// clampRowLimit resolves the query's effective limit: ReturnAll reports no
// limit (-1), otherwise the default fills a missing value and the maximum
// clamps an excessive one.
func clampRowLimit(q RowQuery) int {
	if q.ReturnAll {
		return -1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultRowPageSize
	}
	if limit > MaxRowPageSize {
		limit = MaxRowPageSize
	}
	return limit
}
