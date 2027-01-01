package datastore

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// Unique columns (FEAT-z90r5a, first slice).
//
// A unique column holds each non-null value at most once. The guarantee is a
// unique index on the physical table, named PhysicalIndexName at the column's
// catalogue position, so it survives a rename without being touched and never
// spends the column name's identifier budget. The catalogue's is_unique flag
// records that the index exists.
//
// NULL is not a value here, the way SQL has it on both drivers: any number of
// rows may leave a unique column empty. A boolean column cannot be unique.
//
// What a unique column buys is an upsert keyed on it that is one statement:
// INSERT ... ON CONFLICT (column) DO UPDATE. The legacy filter-addressed
// upsert reads, then inserts or updates, so two writers upserting the same
// email both miss and both insert; on a unique column the second one updates
// the row the first one made.

// UniqueViolationError reports a write that would have stored a value a
// unique column already holds, or a column made unique while two rows share a
// value. Column is empty when the driver's report did not say which column.
//
// It deliberately wraps nothing: the driver's text names the physical table,
// which a caller has no business seeing, and an error that wrapped a driver
// error would read to the API layer as a server fault.
type UniqueViolationError struct {
	DatastoreID string
	Column      string
	// Existing is true when the column was being made unique over rows that
	// already repeat a value, rather than a write adding a repeat.
	Existing bool
}

func (err *UniqueViolationError) Error() string {
	switch {
	case err.Existing && err.Column != "":
		return fmt.Sprintf("datastore: column %q cannot be made unique: two or more rows hold the same value. Remove the repeats first", err.Column)
	case err.Existing:
		return "datastore: the column cannot be made unique: two or more rows hold the same value. Remove the repeats first"
	case err.Column != "":
		return fmt.Sprintf("datastore: another row already holds this value in the unique column %q", err.Column)
	default:
		return "datastore: another row already holds this value in a unique column"
	}
}

// isUniqueViolation recognises a unique-index refusal from either driver,
// whether gorm translated it or it surfaced while rows were being read.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// uniqueViolation turns a unique-index refusal into a UniqueViolationError
// naming the column when the driver said which one, and returns any other
// error unchanged.
func (e *Engine) uniqueViolation(err error, dsID, table string, cols []ColumnDef) error {
	if !isUniqueViolation(err) {
		return err
	}
	column := e.violatedColumn(err, table, cols)
	if column == "" {
		// GORM's error translation keeps only gorm.ErrDuplicatedKey, without
		// the driver's text. With a single unique column there is only one
		// it can have been.
		column = soleUniqueColumn(cols)
	}
	return &UniqueViolationError{DatastoreID: dsID, Column: column}
}

// soleUniqueColumn names the table's unique column when it has exactly one.
func soleUniqueColumn(cols []ColumnDef) string {
	name := ""
	for _, col := range cols {
		if !col.Unique {
			continue
		}
		if name != "" {
			return ""
		}
		name = col.Name
	}
	return name
}

// violatedColumn reads which unique column a refusal was about. SQLite names
// it as "UNIQUE constraint failed: <table>.<column>"; PostgreSQL names the
// index, which is PhysicalIndexName at the column's position.
func (e *Engine) violatedColumn(err error, table string, cols []ColumnDef) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		surrogate := strings.TrimPrefix(table, e.prefix+"ds_")
		for _, col := range cols {
			if col.Unique && pgErr.ConstraintName == PhysicalIndexName(e.prefix, surrogate, col.Position) {
				return col.Name
			}
		}
		return ""
	}
	text := err.Error()
	_, after, found := strings.Cut(text, "UNIQUE constraint failed: ")
	if !found {
		return ""
	}
	qualified, _, _ := strings.Cut(after, " ")
	qualified = strings.TrimRight(qualified, ",)")
	_, column, found := strings.Cut(qualified, ".")
	if !found {
		return ""
	}
	for _, col := range cols {
		if strings.EqualFold(col.Name, column) {
			return col.Name
		}
	}
	return ""
}

// createUniqueIndexStatement is the DDL that makes one column unique.
func createUniqueIndexStatement(dialect, prefix, surrogate string, col ColumnDef) string {
	return "CREATE UNIQUE INDEX " + quoteIdent(dialect, PhysicalIndexName(prefix, surrogate, col.Position)) +
		" ON " + quoteIdent(dialect, PhysicalTableName(prefix, surrogate)) +
		" (" + quoteIdent(dialect, col.Name) + ")"
}

// dropUniqueIndexStatement is the DDL that stops one column being unique.
func dropUniqueIndexStatement(dialect, prefix, surrogate string, col ColumnDef) string {
	return "DROP INDEX " + quoteIdent(dialect, PhysicalIndexName(prefix, surrogate, col.Position))
}

// SetColumnUnique makes one user column unique or lets it repeat values
// again. Making it unique over rows that already repeat a value is refused
// with a UniqueViolationError and changes nothing. Asking for what the column
// already is changes nothing either.
func (e *Engine) SetColumnUnique(ctx context.Context, tenantID, id, name string, unique bool) error {
	row, existing, err := e.lookup(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("datastore: unknown datastore %q", id)
	}
	var target *ColumnDef
	for _, col := range existing {
		if strings.EqualFold(col.Name, name) {
			c := col
			target = &c
			break
		}
	}
	if target == nil {
		if canonical, reserved := reservedColumns[strings.ToLower(name)]; reserved {
			return fmt.Errorf("datastore: column name %q is reserved (reserved word %q)", name, canonical)
		}
		return fmt.Errorf("datastore: unknown column %q in %s", name, id)
	}
	if target.Unique == unique {
		return nil
	}
	if unique && target.Type == ColumnBoolean {
		return fmt.Errorf("datastore: a boolean column cannot be unique: it holds only two values. Use a string or number column as the key")
	}
	if unique && target.Type == ColumnFile {
		return fmt.Errorf("datastore: a file column cannot be unique: two rows may hold the same file. Use a string or integer column as the key")
	}
	if unique && target.Type == ColumnJSON {
		return fmt.Errorf("datastore: a json column cannot be unique: two spellings of one document are not told apart. Use a string or integer column as the key")
	}
	dialect := e.dialect()
	table := PhysicalTableName(e.prefix, row.Surrogate)
	return e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&datastoreColumnModel{}).
			Where("tenant_id = ? AND datastore_id = ? AND name = ?", tenantID, id, target.Name).
			Update("is_unique", unique).Error; err != nil {
			return err
		}
		if unique && sharesPosition(existing, *target) {
			// Tables from before positions stopped repeating: the index of the
			// other column may have the name this one's would get.
			target.Position = nextPosition(existing)
			if err := tx.Model(&datastoreColumnModel{}).
				Where("tenant_id = ? AND datastore_id = ? AND name = ?", tenantID, id, target.Name).
				Update("position", target.Position).Error; err != nil {
				return err
			}
		}
		statement := dropUniqueIndexStatement(dialect, e.prefix, row.Surrogate, *target)
		if unique {
			statement = createUniqueIndexStatement(dialect, e.prefix, row.Surrogate, *target)
		}
		e.emit(statement)
		if err := tx.Exec(statement).Error; err != nil {
			if unique && isUniqueViolation(err) {
				return &UniqueViolationError{DatastoreID: id, Column: target.Name, Existing: true}
			}
			return fmt.Errorf("datastore: change uniqueness of %s in %s: %w", target.Name, table, err)
		}
		return nil
	})
}

// sharesPosition reports whether another column of the table has target's
// position.
func sharesPosition(cols []ColumnDef, target ColumnDef) bool {
	for _, col := range cols {
		if col.Position == target.Position && col.Name != target.Name {
			return true
		}
	}
	return false
}

// uniqueAddressed reports the unique column and value a filter addresses
// exactly one row by: a single `eq` condition on a unique column with a
// non-null value. Anything else is false, and the upsert keeps its
// read-then-write path.
func uniqueAddressed(filter *Filter, cols []ColumnDef) (ColumnDef, any, bool) {
	if !filter.isFlatSingle() {
		return ColumnDef{}, nil, false
	}
	condition := filter.Conditions[0]
	if condition.Condition != CondEq || condition.Value == nil {
		return ColumnDef{}, nil, false
	}
	for _, col := range cols {
		if col.Unique && strings.EqualFold(col.Name, condition.Column) {
			return col, condition.Value, true
		}
	}
	return ColumnDef{}, nil, false
}

// upsertOnUnique creates the row whose unique column holds key, or updates
// that row in place, in one statement on both drivers:
//
//	INSERT INTO t (<key column>, <supplied columns>)
//	SELECT <placeholders>
//	WHERE EXISTS (SELECT 1 FROM t WHERE <key column> = ?) OR NOT EXISTS (SELECT 1 FROM t LIMIT 1 OFFSET ?)
//	ON CONFLICT (<key column>) DO UPDATE SET <col> = excluded.<col>, ..., updatedAt = <bump>
//	RETURNING <projection>
//
// It is UpsertByID with the unique column in place of id: only supplied
// columns are written on conflict, createdAt is left alone, and the WHERE
// clause is the MaxRowsPerDatastore gate. A value supplied for the key column
// itself must equal the key, since the filter is what addresses the row.
func (e *Engine) upsertOnUnique(ctx context.Context, tenantID, dsID, table string, cols []ColumnDef, key ColumnDef, keyValue any, values map[string]any, dryRun bool) (*UpsertResult, error) {
	keyBound, err := canonicalValues(cols, map[string]any{key.Name: keyValue})
	if err != nil {
		return nil, err
	}
	merged := map[string]any{}
	for k, v := range values {
		merged[k] = v
	}
	bound, err := canonicalValues(cols, merged)
	if err != nil {
		return nil, err
	}
	if supplied, ok := bound[key.Name]; ok && fmt.Sprint(supplied) != fmt.Sprint(keyBound[key.Name]) {
		return nil, fmt.Errorf("datastore: upsert on %q sets it to a different value than the filter addresses; change the key with an update instead", key.Name)
	}
	bound[key.Name] = keyBound[key.Name]
	if err := checkRequired(cols, bound, false); err != nil {
		return nil, err
	}
	if err := e.checkValues(bound); err != nil {
		return nil, err
	}
	if err := e.checkRowReferences(ctx, tenantID, dsID, cols, bound); err != nil {
		return nil, err
	}
	dialect := e.dialect()
	if dryRun {
		return e.upsertOnUniqueDryRun(ctx, dialect, table, cols, key, bound)
	}
	limits, err := e.limitsFor(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	statement, args := upsertOnUniqueStatement(dialect, table, cols, key, bound, limits.MaxRowsPerDatastore)
	e.emit(statement)
	// One transaction around the one statement, for the reason UpsertByID
	// gives: a required column an insert left empty rolls the insert back.
	var rows []Row
	err = e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		sqlRows, err := tx.Raw(statement, args...).Rows()
		if err != nil {
			return e.writeViolation(fmt.Errorf("datastore: upsert row on %s: %w", key.Name, err), dsID, table, cols)
		}
		rows, err = scanRows(sqlRows, cols)
		if err != nil {
			return e.writeViolation(err, dsID, table, cols)
		}
		if len(rows) == 1 && wasInserted(rows[0]) {
			return checkInsertedRequired(cols, rows[0])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		maximum := limits.MaxRowsPerDatastore
		return nil, fmt.Errorf("datastore: table holds %d rows, at the maximum %d", maximum, maximum)
	}
	row := rows[0]
	return &UpsertResult{Inserted: wasInserted(row), Matched: 1, Rows: []Row{row}}, nil
}

// KeyedUpsertCount is how many rows an UpsertAllOnUnique batch inserted and
// how many it updated in place.
type KeyedUpsertCount struct {
	Inserted int
	Updated  int
}

// UpsertAllOnUnique upserts every row on one unique column inside a single
// transaction, so a batch lands whole or not at all. Each row must carry a
// value for the key column; each runs the same one-statement upsert as
// Upsert with an eq filter on that column, row ceiling gate included. A
// refused row rolls the batch back and comes back as a BatchRowError naming
// its index.
func (e *Engine) UpsertAllOnUnique(ctx context.Context, tenantID, dsID, keyName string, rows []map[string]any) (KeyedUpsertCount, error) {
	return e.UpsertEachOnUnique(ctx, tenantID, dsID, keyName, slices.Values(rows))
}

// UpsertEachOnUnique is UpsertAllOnUnique for rows that are made one at a time (see
// InsertEach).
func (e *Engine) UpsertEachOnUnique(ctx context.Context, tenantID, dsID, keyName string, rows iter.Seq[map[string]any]) (KeyedUpsertCount, error) {
	return e.upsertEachOnUnique(ctx, tenantID, dsID, keyName, rows, nil)
}

func (e *Engine) upsertEachOnUnique(ctx context.Context, tenantID, dsID, keyName string, rows iter.Seq[map[string]any], onCommit batchCommitHook) (KeyedUpsertCount, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return KeyedUpsertCount{}, err
	}
	var key *ColumnDef
	for index := range cols {
		if cols[index].Name == keyName {
			key = &cols[index]
			break
		}
	}
	if key == nil || !key.Unique {
		return KeyedUpsertCount{}, fmt.Errorf("datastore: upsert key %q is not a unique column of %s", keyName, dsID)
	}
	batch, err := e.checkBatch(ctx, tenantID, dsID, cols, rows, func(values map[string]any) (map[string]any, error) {
		bound, err := canonicalValues(cols, values)
		if err != nil {
			return nil, err
		}
		if bound[key.Name] == nil {
			return nil, fmt.Errorf("datastore: row has no value for the key column %q", key.Name)
		}
		if err := checkRequired(cols, bound, false); err != nil {
			return nil, err
		}
		return bound, e.checkValues(bound)
	})
	if err != nil || batch.size == 0 {
		return KeyedUpsertCount{}, err
	}
	limits, err := e.limitsFor(ctx, tenantID)
	if err != nil {
		return KeyedUpsertCount{}, err
	}
	dialect := e.dialect()
	var count KeyedUpsertCount
	err = e.oneBatchAtATime(ctx, table, func(tx *gorm.DB) error {
		count = KeyedUpsertCount{}
		// Whether there is room for one more row is asked by reading the table up to its
		// maximum. So a batch that inserts many counts the rows once.
		room, counted := 0, false
		if err := batch.each(func(values map[string]any) (err error) {
			if count.Inserted == countRowsAfter && !counted {
				if room, err = e.rowRoom(tx, table, limits.MaxRowsPerDatastore); err != nil {
					return err
				}
				room, counted = room+count.Inserted, true
			}
			maximum := limits.MaxRowsPerDatastore
			if count.Inserted < room {
				maximum = 0
			}
			statement, args := upsertOnUniqueStatement(dialect, table, cols, *key, values, maximum)
			e.emit(statement)
			sqlRows, err := tx.Raw(statement, args...).Rows()
			if err != nil {
				return e.writeViolation(fmt.Errorf("datastore: upsert row on %s: %w", key.Name, err), dsID, table, cols)
			}
			written, err := scanRows(sqlRows, cols)
			if err != nil {
				return e.writeViolation(err, dsID, table, cols)
			}
			if len(written) == 0 {
				maximum := limits.MaxRowsPerDatastore
				return fmt.Errorf("datastore: table holds %d rows, at the maximum %d", maximum, maximum)
			}
			if !wasInserted(written[0]) {
				count.Updated++
				return nil
			}
			count.Inserted++
			return checkInsertedRequired(cols, written[0])
		}); err != nil {
			return err
		}
		if onCommit != nil {
			return onCommit(tx, count)
		}
		return nil
	})
	if err != nil {
		return KeyedUpsertCount{}, err
	}
	return count, nil
}

// countRowsAfter is how many rows a batch of upserts inserts before it counts those
// that are left until the table is full.
const countRowsAfter = 20

// batchUpsertLock is the first key of the PostgreSQL advisory lock that lets one
// batch at a time update the rows of a table (see lockTenantQuota in
// internal/repository for the other classes in the same space).
const batchUpsertLock int32 = 0x4b460007

// batchTurnWait is how often a batch looks whether the one before it has ended.
const batchTurnWait = 25 * time.Millisecond

// errNotMyTurn ends a transaction that found another batch on its table.
var errNotMyTurn = errors.New("datastore: another import writes to this table")

// oneBatchAtATime runs write in a transaction, after any other batch of upserts on
// the same table has ended, in whichever process that runs.
//
// A batch holds each row it updated until its end. Two that name the same rows in
// another order waited for each other, and PostgreSQL ended one of them, so that
// import failed. SQLite has one writer anyway.
//
// It asks for its turn instead of waiting for it in the database: a batch that
// waits there keeps a connection, and a few of them behind a long import would
// leave none for anything else the server does.
func (e *Engine) oneBatchAtATime(ctx context.Context, table string, write func(tx *gorm.DB) error) error {
	for {
		err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if tx.Dialector.Name() != "sqlite" {
				var mine bool
				if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?::integer, hashtext(?))", batchUpsertLock, table).Scan(&mine).Error; err != nil {
					return fmt.Errorf("datastore: wait for another import: %w", err)
				}
				if !mine {
					return errNotMyTurn
				}
			}
			return write(tx)
		})
		if !errors.Is(err, errNotMyTurn) {
			return err
		}
		select {
		case <-time.After(batchTurnWait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// wasInserted reads whether an upsert's returned row is new: a fresh row
// carries the same createdAt and updatedAt, an updated one a bumped stamp.
func wasInserted(row Row) bool {
	created, ok := row["createdAt"].(time.Time)
	if !ok {
		return false
	}
	updated, ok := row["updatedAt"].(time.Time)
	return ok && created.Equal(updated)
}

// upsertOnUniqueDryRun computes the images the statement would produce
// without writing it.
func (e *Engine) upsertOnUniqueDryRun(ctx context.Context, dialect, table string, cols []ColumnDef, key ColumnDef, bound map[string]any) (*UpsertResult, error) {
	filter := &Filter{Type: "and", Conditions: []FilterCondition{{Column: key.Name, Condition: CondEq, Value: bound[key.Name]}}}
	matching, err := e.matchIDsAndRows(ctx, dialect, table, cols, filter)
	if err != nil {
		return nil, err
	}
	if len(matching) > 0 {
		before := Row{DryRunState: "before"}
		after := Row{DryRunState: "after"}
		for k, v := range matching[0] {
			before[k] = v
			after[k] = v
		}
		for k, v := range bound {
			after[k] = v
		}
		return &UpsertResult{Matched: 1, Pairs: []DryRunPair{{Before: before, After: after}}}, nil
	}
	after := Row{DryRunState: "after"}
	for k, v := range bound {
		after[k] = v
	}
	return &UpsertResult{Inserted: true, Pairs: []DryRunPair{{After: after}}}, nil
}

// upsertOnUniqueStatement is the pure statement builder, assertable on both
// dialects without a server. Args are the supplied values in catalogue order
// (the key among them), the existence-probe key, then maxRows-1. With a maxRows of 0
// it does not ask whether the table has room, and the last two are left out.
func upsertOnUniqueStatement(dialect, table string, cols []ColumnDef, key ColumnDef, bound map[string]any, maxRows int) (string, []any) {
	q := func(name string) string { return quoteIdent(dialect, name) }
	columns := make([]string, 0, len(bound))
	selects := make([]string, 0, len(bound))
	updates := make([]string, 0, len(bound))
	args := make([]any, 0, len(bound)+2)
	for _, col := range cols {
		value, ok := bound[col.Name]
		if !ok {
			continue
		}
		typ, err := physicalType(dialect, col.Type)
		if err != nil {
			// Unreachable: canonicalValues accepted the column.
			typ = "TEXT"
		}
		columns = append(columns, q(col.Name))
		selects = append(selects, castPlaceholder(dialect, "?", typ))
		args = append(args, value)
		if col.Name != key.Name {
			updates = append(updates, q(col.Name)+" = excluded."+q(col.Name))
		}
	}
	updates = append(updates, q("updatedAt")+" = "+stampNow(dialect, table))
	keyType, err := physicalType(dialect, key.Type)
	if err != nil {
		keyType = "TEXT"
	}
	// SQLite needs some condition to tell the conflict clause from a join.
	room := "1 = 1"
	if maxRows > 0 {
		room = "EXISTS (SELECT 1 FROM " + q(table) + " WHERE " + q(key.Name) + " = " + castPlaceholder(dialect, "?", keyType) + ")" +
			" OR NOT EXISTS (SELECT 1 FROM " + q(table) + " LIMIT 1 OFFSET ?)"
		args = append(args, bound[key.Name], maxRows-1)
	}
	statement := "INSERT INTO " + q(table) +
		" (" + strings.Join(columns, ",") + ")" +
		" SELECT " + strings.Join(selects, ",") +
		" WHERE " + room +
		" ON CONFLICT (" + q(key.Name) + ") DO UPDATE SET " + strings.Join(updates, ",") +
		" RETURNING " + quotedProjection(dialect, cols)
	return statement, args
}
