package datastore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A workflow step may read a whole table, and a table may be larger than the
// server's memory. So a step asks for the memory of the rows as they come, and is
// refused when there will never be room (see runmemory).
//
// It does not wait for room while it reads: that holds a database connection, and
// the runs that it waits for need one to end. It lets go of everything then, waits
// for the memory of all the rows, and reads again.

// askEvery is how much memory rows may take between two asks.
const askEvery = 1 << 20

// readForStep reads rows for a workflow step. read runs the statement with this
// suffix and arguments, and has its argument look at each row before it is kept.
func (e *Engine) readForStep(ctx context.Context, dialect, table string, cols []ColumnDef, suffix string, args []any, read func(count func(row Row, text int64) error) ([]Row, error)) ([]Row, error) {
	var size, asked, weight int64
	rows, err := read(func(row Row, text int64) error {
		size, weight = size+rowSize(row), weight+rowWeight+text
		if size < asked+askEvery {
			return nil
		}
		if err := runmemory.TryGather(ctx, size-asked); err != nil {
			return err
		}
		asked = size
		return nil
	})
	if err == nil {
		return rows, runmemory.Gather(ctx, size-asked)
	}
	runmemory.Return(ctx, asked)
	if !errors.Is(err, runmemory.ErrBusy) {
		return nil, err
	}

	// All rows take as much as these did, for their number and text.
	total, err := e.weigh(ctx, dialect, table, cols, suffix, args)
	if err != nil {
		return nil, err
	}
	asked = int64(float64(size) * float64(total) / float64(weight))
	if err := runmemory.Gather(ctx, asked); err != nil {
		return nil, err
	}
	now, cancel := context.WithCancelCause(ctx)
	cancel(runmemory.ErrBusy)
	size = 0
	return read(func(row Row, _ int64) error {
		if size += rowSize(row); size < asked+askEvery {
			return nil
		}
		more := size - asked
		asked = size
		return runmemory.Gather(now, more)
	})
}

// rowWeight is what a row weighs beside its text.
const rowWeight = 64

// weigh is the weight of the rows that the suffix selects, counted by the database.
func (e *Engine) weigh(ctx context.Context, dialect, table string, cols []ColumnDef, suffix string, args []any) (int64, error) {
	length := "OCTET_LENGTH(CAST(%s AS TEXT))"
	if dialect == "sqlite" {
		length = "LENGTH(CAST(%s AS BLOB))"
	}
	text := "0"
	for _, col := range cols {
		if isText(col) {
			text += " + COALESCE(" + fmt.Sprintf(length, quoteIdent(dialect, col.Name)) + ", 0)"
		}
	}
	statement := "SELECT COUNT(*) AS found, COALESCE(SUM(" + text + "), 0) AS text FROM (SELECT " +
		quotedProjection(dialect, cols) + " FROM " + quoteIdent(dialect, table) + suffix + ") AS weighed"
	e.emit(statement)
	var sum struct{ Found, Text int64 }
	if err := e.db.WithContext(ctx).Raw(statement, args...).Scan(&sum).Error; err != nil {
		return 0, fmt.Errorf("datastore: count the rows to read: %w", err)
	}
	return sum.Found*rowWeight + sum.Text, nil
}

// isText reports whether a column's values are as large as their text.
func isText(col ColumnDef) bool {
	switch col.Type {
	case ColumnString, ColumnJSON, ColumnOptions, ColumnDecimal, ColumnFile:
		return true
	default:
		return false
	}
}

// textOf is how long the text of a raw value is.
func textOf(raw any) int64 {
	switch typed := raw.(type) {
	case string:
		return int64(len(typed))
	case []byte:
		return int64(len(typed))
	default:
		return 0
	}
}

// rowSize is the memory a row takes as an item.
func rowSize(row Row) int64 {
	size := runmemory.ItemOf(len(row))
	for _, value := range row {
		if _, ok := value.(time.Time); ok {
			size += timeBytes
			continue
		}
		size += runmemory.Size(value)
	}
	return size
}

// timeBytes is a time in a row: three words.
const timeBytes = 24
