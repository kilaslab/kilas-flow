package datastore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
	"gorm.io/gorm"
)

// Limits bounds how much one tenant's datastores may hold. A datastore is a
// real table created by runtime DDL inside the operator's own database, so
// an unbounded one hands a host application's end users the ability to grow
// unbounded tables inside a production database. Every bound refuses the
// write and evicts nothing: a datastore holding reference data must never
// silently shed rows to make room for new ones.
//
// There is no automatic row expiry in this slice. What reopens it is a host
// running a bounded-size log through a datastore; the answer then is an
// opt-in FIFO cap declared per datastore at creation, not a global policy.
type Limits struct {
	// MaxDatastoresPerTenant caps the catalogued datastores one tenant owns.
	MaxDatastoresPerTenant int
	// MaxColumnsPerDatastore caps the user columns of one datastore.
	MaxColumnsPerDatastore int
	// MaxRowsPerDatastore caps the rows of one physical table.
	MaxRowsPerDatastore int
	// MaxValueBytes caps one unbounded value: a string or raw bytes. Numbers,
	// booleans and dates bind fixed-width by construction and are exempt.
	MaxValueBytes int
}

// DefaultLimits is what an Engine enforces until SetLimits says otherwise.
// The numbers are starting points, not measurements: a hundred tables a
// tenant cannot surprise anyone, a hundred columns keeps DDL sane, a hundred
// thousand rows keeps the single SQLite connection moving, and a megabyte
// matches the webhook body's idea of one large value.
func DefaultLimits() Limits {
	return Limits{
		MaxDatastoresPerTenant: 100,
		MaxColumnsPerDatastore: 100,
		MaxRowsPerDatastore:    100_000,
		MaxValueBytes:          1 << 20,
	}
}

// SetLimits replaces the Engine's bounds. Every bound must be positive: zero
// or negative would refuse every write, which is an outage shaped like a
// configuration, so it is an error here rather than a quiet refusal later.
func (e *Engine) SetLimits(limits Limits) error {
	if err := limits.validate(); err != nil {
		return err
	}
	e.limits = limits
	return nil
}

// CurrentLimits reports the bounds the Engine enforces.
func (e *Engine) CurrentLimits() Limits {
	return e.limits
}

func (l Limits) validate() error {
	switch {
	case l.MaxDatastoresPerTenant <= 0:
		return fmt.Errorf("datastore: max datastores per tenant %d must be positive", l.MaxDatastoresPerTenant)
	case l.MaxColumnsPerDatastore <= 0:
		return fmt.Errorf("datastore: max columns per datastore %d must be positive", l.MaxColumnsPerDatastore)
	case l.MaxRowsPerDatastore <= 0:
		return fmt.Errorf("datastore: max rows per datastore %d must be positive", l.MaxRowsPerDatastore)
	case l.MaxValueBytes <= 0:
		return fmt.Errorf("datastore: max value bytes %d must be positive", l.MaxValueBytes)
	default:
		return nil
	}
}

// limitsFor is the Engine's bounds with the tenant's own plan applied: the
// "limits" section of the tenant's settings may replace the table and row
// bounds, up or down, for that tenant alone. The section is read from the
// tenants row on every call rather than through the settings cache, so an
// operator's PATCH holds on the next write in every process. A tenant with
// no row (an install without authentication, a test) gets the Engine's
// bounds unchanged.
func (e *Engine) limitsFor(ctx context.Context, tenantID string) (Limits, error) {
	limits := e.limits
	var stored [][]byte
	statement := "SELECT settings FROM " + quoteIdent(e.dialect(), e.prefix+"tenants") + " WHERE id = ? LIMIT 1"
	if err := e.db.WithContext(ctx).Raw(statement, tenantID).Scan(&stored).Error; err != nil {
		return Limits{}, fmt.Errorf("datastore: read tenant limits: %w", err)
	}
	if len(stored) == 0 {
		return limits, nil
	}
	plan := tenantlimits.FromDocument(stored[0])
	if n := plan.Datastores(); n > 0 {
		limits.MaxDatastoresPerTenant = n
	}
	if n := plan.RowsPerDatastore(); n > 0 {
		limits.MaxRowsPerDatastore = n
	}
	return limits, nil
}

// TenantLimits is the bounds that hold for one tenant: the Engine's with the
// tenant's plan applied, as every write checks them. A caller that must
// refuse early, before the engine sees the rows (an import bounding what it
// holds in memory), reads the same numbers the write will enforce.
func (e *Engine) TenantLimits(ctx context.Context, tenantID string) (Limits, error) {
	return e.limitsFor(ctx, tenantID)
}

// checkDatastoreLimit refuses a creation past the per-tenant ceiling. It
// names the limit and the current count, the way the webhook body refusal
// does, so the message is actionable rather than a bare "quota exceeded".
func (e *Engine) checkDatastoreLimit(ctx context.Context, tenantID string) error {
	limits, err := e.limitsFor(ctx, tenantID)
	if err != nil {
		return err
	}
	maximum := limits.MaxDatastoresPerTenant
	var count int64
	if err := e.db.WithContext(ctx).Table(e.prefix+"datastores").
		Where("tenant_id = ?", tenantID).Count(&count).Error; err != nil {
		return fmt.Errorf("datastore: count datastores: %w", err)
	}
	if count >= int64(maximum) {
		return fmt.Errorf("datastore: tenant %q holds %d datastores, at the maximum %d", tenantID, count, maximum)
	}
	return nil
}

// checkColumnLimit refuses a definition past the per-datastore column
// ceiling before any catalogue row or DDL is composed.
func (e *Engine) checkColumnLimit(datastoreID string, columns int) error {
	maximum := e.limits.MaxColumnsPerDatastore
	if columns > maximum {
		return fmt.Errorf("datastore: datastore %q holds %d columns, past the maximum %d", datastoreID, columns, maximum)
	}
	return nil
}

// valueBytes reports the stored size of an unbounded value. Only strings and
// raw bytes qualify: numbers, booleans and dates bind fixed-width whatever
// they say, so measuring them would be theatre.
func valueBytes(value any) (int, bool) {
	switch typed := value.(type) {
	case string:
		return len(typed), true
	case []byte:
		return len(typed), true
	default:
		return 0, false
	}
}

// checkValues refuses a value the database cannot take, before any SQL is
// composed: one past the byte bound, and text PostgreSQL has no way to store.
// A date for PostgreSQL is cut to its column's milliseconds here.
func (e *Engine) checkValues(values map[string]any) error {
	if err := checkValueSizes(values, e.limits.MaxValueBytes); err != nil {
		return err
	}
	if e.dialect() != "postgres" {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if err := checkPostgresText(name, values[name]); err != nil {
			return err
		}
		values[name] = postgresDate(values[name])
	}
	return nil
}

// postgresDate cuts a date to the milliseconds of a TIMESTAMPTZ(3). PostgreSQL rounds,
// so the last microsecond of a day became the next day.
func postgresDate(value any) any {
	if at, ok := value.(time.Time); ok {
		return at.Truncate(time.Millisecond)
	}
	return value
}

// checkPostgresText refuses text PostgreSQL does not store: with a NUL
// character in it, or not UTF-8. The statement would fail with an error that
// reads as the server's fault.
func checkPostgresText(column string, value any) error {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	if strings.ContainsRune(text, 0) {
		return fmt.Errorf("datastore: the text for column %q has a NUL character (\\u0000) in it, which PostgreSQL cannot store; take it out first", column)
	}
	if !utf8.ValidString(text) {
		return fmt.Errorf("datastore: the text for column %q is not UTF-8", column)
	}
	return nil
}

// checkValueSizes refuses one write whose single value exceeds the byte
// bound, before any SQL is bound. Names are sorted so the refusal is
// deterministic when several values breach at once.
func checkValueSizes(values map[string]any, maximum int) error {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if size, bounded := valueBytes(values[name]); bounded && size > maximum {
			return fmt.Errorf("datastore: value for column %q is %d bytes, past the maximum %d", name, size, maximum)
		}
	}
	return nil
}

// checkRowLimit refuses an insert into a table sitting at its row maximum.
// It is a bounded existence probe — stop at the limit-th row — never a
// COUNT(*) over the whole table, because on SQLite every datastore operation
// shares one connection and scanning a full table to answer "are there too
// many rows" blocks the API, the scheduler and every running workflow for
// its duration. The check is advisory under races: two inserts may both pass
// it, and the single-statement atomicity in concurrency.go is what still
// holds then.
func (e *Engine) checkRowLimit(ctx context.Context, table string, maximum int) error {
	statement := "SELECT 1 FROM " + quoteIdent(e.dialect(), table) + " LIMIT 1 OFFSET ?"
	e.emit(statement)
	var probe []int
	if err := e.db.WithContext(ctx).Raw(statement, maximum-1).Scan(&probe).Error; err != nil {
		return fmt.Errorf("datastore: probe row limit: %w", err)
	}
	if len(probe) > 0 {
		return fmt.Errorf("datastore: table holds %d rows, at the maximum %d", maximum, maximum)
	}
	return nil
}

// checkRowRoom refuses a batch of count rows that would take the table past
// maximum. It probes for the (maximum-count+1)-th row, so it stops at that
// row rather than counting the table, and it runs on the caller's
// transaction so the answer holds for the writes that follow it.
func (e *Engine) checkRowRoom(tx *gorm.DB, table string, maximum, count int) error {
	if count > maximum {
		return fmt.Errorf("datastore: %d rows would take the table past the maximum %d", count, maximum)
	}
	statement := "SELECT 1 FROM " + quoteIdent(e.dialect(), table) + " LIMIT 1 OFFSET ?"
	e.emit(statement)
	var probe []int
	if err := tx.Raw(statement, maximum-count).Scan(&probe).Error; err != nil {
		return fmt.Errorf("datastore: probe row limit: %w", err)
	}
	if len(probe) > 0 {
		return fmt.Errorf("datastore: %d more rows would take the table past the maximum %d", count, maximum)
	}
	return nil
}

// rowRoom is how many more rows the table takes until it holds maximum.
func (e *Engine) rowRoom(tx *gorm.DB, table string, maximum int) (int, error) {
	statement := "SELECT COUNT(*) FROM (SELECT 1 FROM " + quoteIdent(e.dialect(), table) + " LIMIT ?) AS held"
	e.emit(statement)
	var held int
	if err := tx.Raw(statement, maximum).Scan(&held).Error; err != nil {
		return 0, fmt.Errorf("datastore: count rows: %w", err)
	}
	return maximum - held, nil
}

// Usage is the observable size of one datastore: the exact row count and,
// where the driver can answer it, the exact on-disk bytes. SizeKnown is
// false on SQLite, where no per-table byte figure exists; SizeBytes is then
// zero and must be rendered as unavailable — never as "0 B" beside a table
// holding rows, which would read as empty rather than unmeasured.
type Usage struct {
	DatastoreID string
	Rows        int64
	SizeBytes   int64
	SizeKnown   bool
}

// Usage reports one datastore's size to its owning tenant. Unknown and
// foreign ids refuse alike through the catalogue lookup, so usage reveals
// nothing about another tenant's tables.
func (e *Engine) Usage(ctx context.Context, tenantID, datastoreID string) (Usage, error) {
	_, _, table, err := e.gatedLookup(ctx, tenantID, datastoreID)
	if err != nil {
		return Usage{}, err
	}
	var rows int64
	count := "SELECT COUNT(*) FROM " + quoteIdent(e.dialect(), table)
	e.emit(count)
	if err := e.db.WithContext(ctx).Raw(count).Scan(&rows).Error; err != nil {
		return Usage{}, fmt.Errorf("datastore: count rows: %w", err)
	}
	usage := Usage{DatastoreID: datastoreID, Rows: rows}
	if e.dialect() != "postgres" {
		return usage, nil
	}
	sized := "SELECT pg_total_relation_size(CAST(? AS regclass))"
	e.emit(sized)
	if err := e.db.WithContext(ctx).Raw(sized, table).Scan(&usage.SizeBytes).Error; err != nil {
		return Usage{}, fmt.Errorf("datastore: size table: %w", err)
	}
	usage.SizeKnown = true
	return usage, nil
}
