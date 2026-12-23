package sqlnode

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/kilaslab/kilas-flow/internal/sqlguard"
)

// ErrWouldWrite is a statement that a READ ONLY transaction refused. It
// changed nothing.
var ErrWouldWrite = errors.New("the statement writes")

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
// Any error but the caller's own sends the query again the ordinary way, which
// costs a second look at a wrong query and gives the answer it always had. It
// also covers what was learnt about a table that has changed since.
func (connection *Connection) readInOneTrip(ctx context.Context, statement string, parameters []any, maxRows int) (Result, error) {
	if connection.driver != DriverPostgres || connection.pool == nil || connection.used || !sqlguard.ReadsOnly(statement) {
		return Result{}, errNotRead
	}
	var result Result
	err := connection.withSession(ctx, func(session *pgx.Conn) error {
		server := session.PgConn()
		if session != connection.session || server.TxStatus() != 'I' {
			return errNotRead
		}
		err := func() (err error) {
			description := connection.described[statement]
			if description == nil {
				if description, err = server.Prepare(ctx, "", statement, nil); err != nil {
					return err
				}
				if connection.described == nil || len(connection.described) >= describedStatements {
					connection.described = map[string]*pgconn.StatementDescription{}
				}
				connection.described[statement] = description
			}
			result, err = sendRead(ctx, server, session.TypeMap(), description, parameters, maxRows)
			return err
		}()
		if err != nil {
			delete(connection.described, statement)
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
	case errors.As(err, &refusal) && refusal.Code == "25006":
		return Result{}, fmt.Errorf("%w: %w", ErrWouldWrite, err)
	default:
		return Result{}, errNotRead
	}
}

// describedStatements bounds what a connection remembers of the queries it
// sent; past it, it starts over.
const describedStatements = 200

// sendRead sends the transaction and reads its answer. The statement goes out
// unnamed, for the poolers openPostgres speaks of.
func sendRead(ctx context.Context, server *pgconn.PgConn, types *pgtype.Map, description *pgconn.StatementDescription, parameters []any, maxRows int) (Result, error) {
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
				if result, err = readRows(types, reader, maxRows); err != nil {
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
func readRows(types *pgtype.Map, rows *pgconn.ResultReader, maxRows int) (Result, error) {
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
	for rows.NextRow() {
		if len(result.Rows) >= maxRows {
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
			row[fields[index].Name] = normalize(value)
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
