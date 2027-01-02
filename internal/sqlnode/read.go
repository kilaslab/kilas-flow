package sqlnode

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/sqlguard"
)

// ErrMayAct is a statement QueryTables did not run, or whose transaction the
// server refused: it may do more than read tables. It did nothing.
var ErrMayAct = errors.New("the statement may do more than read tables")

// errNotRead sends a statement the ordinary way.
var errNotRead = errors.New("not sent as a read")

// readInOneTrip runs a query that only reads (sqlguard.ReadsOnly) in a READ
// ONLY transaction, sent whole: one round trip where the ordinary way takes
// two and a third to clean the session up. There is nothing to clean up after
// it. Such a query cannot name a setting, a lock or a temporary table, and the
// transaction refuses what a view or an operator might hide; so the session is
// as it was, and what the driver learnt about the query is kept for the next
// run.
//
// Any error but the caller's own and a run's lack of memory sends the query again the ordinary way, which
// costs a second look at a wrong query and gives the answer it always had. It
// also covers what was learnt about a table that has changed since.
//
// With tablesOnly it is not run at all unless the server says, too, that it
// reads nothing but tables (readsTables).
func (connection *Connection) readInOneTrip(ctx context.Context, statement string, parameters []any, limits Limits, tablesOnly bool) (Result, error) {
	if connection.driver != DriverPostgres || connection.pool == nil || connection.used || !sqlguard.ReadsOnly(statement) {
		return Result{}, errNotRead
	}
	var result Result
	err := withPostgres(ctx, connection.db, func(session *pgx.Conn) error {
		server := session.PgConn()
		if session != connection.postgres || server.TxStatus() != 'I' {
			return errNotRead
		}
		err := func() (err error) {
			read := connection.described[statement]
			if read.description == nil {
				if read.description, err = server.Prepare(ctx, "", statement, nil); err != nil {
					return err
				}
				connection.remember(statement, read)
			}
			if tablesOnly {
				if time.Since(read.checked) > tablesCheckedFor {
					if read.tables, err = readsTables(ctx, server, statement); err != nil {
						return err
					}
					read.checked = time.Now()
					connection.remember(statement, read)
				}
				if !read.tables {
					return errNotTables
				}
			}
			result, err = sendRead(ctx, server, session.TypeMap(), read.description, parameters, limits)
			return err
		}()
		if err != nil && !errors.Is(err, errNotTables) {
			delete(connection.described, statement)
			cancelUntilEnded(server)
			if !session.IsClosed() && server.TxStatus() != 'I' && server.Exec(ctx, "rollback").Close() != nil {
				connection.unclean = true
			}
		}
		return err
	})
	var refusal *pgconn.PgError
	switch {
	case err == nil:
		return result, nil
	case ctx.Err() != nil:
		// The driver ends the connection of a query it gives up on.
		connection.unclean = true
		return Result{}, fmt.Errorf("query failed: %w", err)
	case runmemory.Refused(err):
		// The ordinary way would read all of it once more, to be refused again.
		return Result{}, fmt.Errorf("query failed: %w", err)
	case errors.As(err, &refusal) && refusal.Code == "25006":
		return Result{}, fmt.Errorf("%w: %w", ErrMayAct, err)
	default:
		return Result{}, errNotRead
	}
}

// describedRead is what the server said about a query: its parameters and
// columns, and whether it read nothing but tables when that was last checked.
type describedRead struct {
	description *pgconn.StatementDescription
	tables      bool
	checked     time.Time
}

func (connection *Connection) remember(statement string, read describedRead) {
	if connection.described == nil || len(connection.described) >= describedStatements {
		connection.described = map[string]describedRead{}
	}
	connection.described[statement] = read
}

// errNotTables is what a query gets that names a view or the like.
var errNotTables = errors.New("the statement reads more than tables")

// tablesCheckedFor is how long a connection goes by what readsTables said. A
// table that becomes a view meanwhile is read as a table was until then.
var tablesCheckedFor = 10 * time.Second

// moreThanTables returns a row if a query just parsed may do more than read
// tables. Objects the server did not bring itself have IDs from 16384 on.
const moreThanTables = `WITH acts AS MATERIALIZED (SELECT oid, proname FROM pg_catalog.pg_proc WHERE oid >= 16384 AND provolatile = 'v')
SELECT 1 WHERE EXISTS (
  SELECT 1 FROM pg_catalog.pg_locks AS held JOIN pg_catalog.pg_class AS named ON named.oid = held.relation
  WHERE held.pid = pg_catalog.pg_backend_pid() AND held.locktype = 'relation' AND named.oid >= 16384
  AND (named.relkind NOT IN ('r', 'p', 'm', 'S', 'i', 'I', 't') OR pg_catalog.row_security_active(named.oid) OR (named.relhassubclass AND EXISTS (
    SELECT 1 FROM pg_catalog.pg_inherits AS part JOIN pg_catalog.pg_class AS child ON child.oid = part.inhrelid WHERE child.relkind = 'f'))))
OR EXISTS (SELECT 1 FROM acts WHERE pg_catalog.strpos(pg_catalog.lower($1), pg_catalog.lower(proname::text)) > 0
  OR EXISTS (SELECT 1 FROM pg_catalog.pg_operator AS o WHERE o.oid >= 16384 AND o.oprcode = acts.oid)
  OR EXISTS (SELECT 1 FROM pg_catalog.pg_cast AS c WHERE c.oid >= 16384 AND c.castfunc = acts.oid)
  OR EXISTS (SELECT 1 FROM pg_catalog.pg_depend AS uses JOIN pg_catalog.pg_constraint AS rule ON rule.oid = uses.objid
    WHERE uses.classid = 'pg_catalog.pg_constraint'::pg_catalog.regclass AND uses.refclassid = 'pg_catalog.pg_proc'::pg_catalog.regclass
    AND uses.refobjid = acts.oid AND rule.contypid <> 0))`

// readsTables asks the server whether all that a query names is plain tables.
//
// A view runs whatever functions its definition calls, a table with row-level
// security those of its policies, and a foreign table is another server's
// business. A READ ONLY transaction refuses their writes, but not pg_notify, an
// advisory lock, or an extension that calls out. The query is parsed and not
// run, which leaves a lock on each relation it names until the transaction
// ends; what the server brought itself is passed over. All of it goes in one
// round trip.
//
// A query can also call a function without sqlguard.ReadsOnly seeing it: as
// t.f for f(t), by an overload of a built-in one, through an operator, a cast or
// the check of a domain. So one that somebody defined, that is volatile as
// every function that acts has to be, has the query refused if its name stands
// anywhere in it, or if any operator, cast or domain uses it.
func readsTables(ctx context.Context, server *pgconn.PgConn, statement string) (bool, error) {
	pipeline := server.StartPipeline(ctx)
	pipeline.SendQueryParams("begin read only", nil, nil, nil, nil)
	pipeline.SendPrepare("", statement, nil)
	pipeline.SendQueryParams(moreThanTables, [][]byte{[]byte(statement)}, []uint32{pgtype.TextOID}, nil, nil)
	pipeline.SendQueryParams("commit", nil, nil, nil, nil)
	if err := pipeline.Sync(); err != nil {
		return false, errors.Join(err, pipeline.Close())
	}
	tables := false
	err := func() error {
		for step := range 4 {
			answer, err := pipeline.GetResults()
			if err != nil {
				return err
			}
			if reader, ok := answer.(*pgconn.ResultReader); ok {
				found := reader.NextRow()
				if _, err := reader.Close(); err != nil {
					return err
				}
				if step == 2 {
					tables = !found
				}
			}
		}
		return nil
	}()
	if closing := pipeline.Close(); err == nil {
		err = closing
	}
	return tables && err == nil, err
}

// describedStatements bounds what a connection remembers of the queries it
// sent; past it, it starts over.
const describedStatements = 200

// sendRead sends the transaction and reads its answer. The statement goes out
// unnamed, for the poolers openPostgres speaks of.
func sendRead(ctx context.Context, server *pgconn.PgConn, types *pgtype.Map, description *pgconn.StatementDescription, parameters []any, limits Limits) (Result, error) {
	var bound pgx.ExtendedQueryBuilder
	if err := bound.Build(types, description, parameters); err != nil {
		return Result{}, err
	}
	formats := make([]int16, len(description.Fields))
	for index, field := range description.Fields {
		formats[index] = readFormats[field.DataTypeOID]
	}
	pipeline := server.StartPipeline(ctx)
	pipeline.SendQueryParams("begin read only", nil, nil, nil, nil)
	pipeline.SendQueryParams(description.SQL, bound.ParamValues, description.ParamOIDs, bound.ParamFormats, formats)
	pipeline.SendQueryParams("commit", nil, nil, nil, nil)
	if err := pipeline.Sync(); err != nil {
		return Result{}, errors.Join(err, pipeline.Close())
	}
	var result Result
	err := func() error {
		for step := range 3 {
			answer, err := pipeline.GetResults()
			if err != nil {
				return err
			}
			reader, ok := answer.(*pgconn.ResultReader)
			if !ok {
				return fmt.Errorf("an answer of type %T", answer)
			}
			if step == 1 {
				if result, err = readRows(ctx, types, reader, limits); err != nil {
					return err
				}
				continue
			}
			if _, err := reader.Close(); err != nil {
				return err
			}
		}
		return nil
	}()
	if closing := pipeline.Close(); err == nil {
		err = closing
	}
	return result, err
}

// readRows is scanRows for the driver's own rows.
func readRows(ctx context.Context, types *pgtype.Map, rows *pgconn.ResultReader, limits Limits) (Result, error) {
	fields := rows.FieldDescriptions()
	result := Result{Rows: make([]map[string]any, 0, 16), ColumnTypes: make(map[string]string, len(fields))}
	values := make([]columnReader, len(fields))
	for index, field := range fields {
		values[index] = readerFor(types, field)
		name := strconv.FormatUint(uint64(field.DataTypeOID), 10)
		if known, ok := types.TypeForOID(field.DataTypeOID); ok {
			name = strings.ToUpper(known.Name)
		}
		result.ColumnTypes[field.Name] = name
	}
	var unpacked nested
	if limits.Nested {
		unpacked = nestedColumns(DriverPostgres, result.ColumnTypes)
	}
	gatherer := runmemory.Gatherer{Context: ctx}
	for rows.NextRow() {
		if len(result.Rows) >= limits.MaxRows {
			result.Truncated = true
			break
		}
		row := make(map[string]any, len(fields))
		for index, raw := range rows.Values() {
			if raw == nil {
				row[fields[index].Name] = nil
				continue
			}
			value, err := values[index](raw)
			if err != nil {
				return Result{}, err
			}
			row[fields[index].Name] = normalize(DriverPostgres, value)
		}
		if err := unpacked.unpack(ctx, row); err != nil {
			return Result{}, err
		}
		if err := gatherer.Add(runmemory.Size(row)); err != nil {
			return Result{}, err
		}
		result.Rows = append(result.Rows, row)
	}
	_, err := rows.Close()
	return result, err
}

// readFormats are the types the driver asks for in binary for database/sql. It
// reads every other one as the server's own text.
var readFormats = map[uint32]int16{
	pgtype.BoolOID: 1, pgtype.ByteaOID: 1, pgtype.CIDOID: 1, pgtype.DateOID: 1, pgtype.Float4OID: 1, pgtype.Float8OID: 1,
	pgtype.Int2OID: 1, pgtype.Int4OID: 1, pgtype.Int8OID: 1, pgtype.OIDOID: 1, pgtype.TimestampOID: 1, pgtype.TimestamptzOID: 1, pgtype.XIDOID: 1,
}

type columnReader func([]byte) (any, error)

// readerFor converts a column as the driver does for database/sql, so that a
// query reads the same on both ways: TestReadsAnswerTheSameBothWays holds the
// two together, type by type.
func readerFor(types *pgtype.Map, field pgconn.FieldDescription) columnReader {
	switch field.DataTypeOID {
	case pgtype.BoolOID:
		return plain[bool](types, field)
	case pgtype.ByteaOID, pgtype.JSONOID, pgtype.JSONBOID, pgtype.XMLOID:
		return plain[[]byte](types, field)
	case pgtype.CIDOID, pgtype.OIDOID, pgtype.XIDOID:
		return valued[pgtype.Uint32](types, field)
	case pgtype.DateOID:
		return valued[pgtype.Date](types, field)
	case pgtype.TimestampOID:
		return valued[pgtype.Timestamp](types, field)
	case pgtype.TimestamptzOID:
		return valued[pgtype.Timestamptz](types, field)
	case pgtype.Float4OID:
		read := plain[float32](types, field)
		return func(raw []byte) (any, error) {
			value, err := read(raw)
			if err != nil {
				return nil, err
			}
			return float64(value.(float32)), nil
		}
	case pgtype.Float8OID:
		return plain[float64](types, field)
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID:
		return plain[int64](types, field)
	default:
		return plain[string](types, field)
	}
}

func plain[Value any](types *pgtype.Map, field pgconn.FieldDescription) columnReader {
	var value Value
	plan := types.PlanScan(field.DataTypeOID, field.Format, &value)
	return func(raw []byte) (any, error) {
		err := plan.Scan(raw, &value)
		return value, err
	}
}

func valued[Value driver.Valuer](types *pgtype.Map, field pgconn.FieldDescription) columnReader {
	read := plain[Value](types, field)
	return func(raw []byte) (any, error) {
		value, err := read(raw)
		if err != nil {
			return nil, err
		}
		return value.(Value).Value()
	}
}
