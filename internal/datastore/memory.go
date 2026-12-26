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
//
// The engine asks for the save of what a step returns once the step is over. With
// room for the rows alone, several runs would each hold theirs and none could go on.
// So a step asks for the save here already, and hands that on with the rows.

const (
	// askEvery is how much memory rows may take between two asks.
	askEvery = 1 << 20
	// readsForStep is how often a step reads its rows before it is refused. Each time
	// but the first it has the memory that the database says they take.
	readsForStep = 3
)

// readForStep reads rows for a workflow step. read runs the statement with this
// suffix and arguments, and shows each row to the count before it is kept.
func (e *Engine) readForStep(ctx context.Context, dialect, table string, cols []ColumnDef, suffix string, args []any, read func(count *rowCount) ([]Row, error)) ([]Row, error) {
	asked := rowMemory{ctx: ctx, withSave: true}
	for again := 1; ; again++ {
		count := &rowCount{next: asked.bytes + askEvery}
		count.ask = func() error { return asked.reach(runmemory.TryGather, count.rowsWeight) }
		rows, err := read(count)
		if err == nil {
			return rows, asked.reach(runmemory.Gather, count.rowsWeight)
		}
		asked.giveBack()
		if !errors.Is(err, runmemory.ErrBusy) || again == readsForStep {
			return nil, err
		}
		all, err := e.weigh(ctx, dialect, table, cols, suffix, args)
		if err != nil {
			return nil, err
		}
		if err := asked.reach(runmemory.Gather, count.expect(all)); err != nil {
			return nil, err
		}
	}
}

// rowMemory is what a step has asked for.
type rowMemory struct {
	ctx   context.Context
	bytes int64
	// withSave reports whether there may be room for the save as well.
	withSave bool
}

// reach asks for what these rows take beyond what was asked for before.
func (asked *rowMemory) reach(gather func(context.Context, int64) error, rows rowsWeight) error {
	need := rows.size
	if asked.withSave {
		need += runmemory.Saving(asked.ctx, rows.size, rows.count, rows.text)
	}
	if need <= asked.bytes {
		return nil
	}
	err := gather(asked.ctx, need-asked.bytes)
	var tooMuch *runmemory.TooMuch
	if asked.withSave && errors.As(err, &tooMuch) {
		// The rows may fit all the same, and a step may return less than it reads.
		asked.withSave = false
		return asked.reach(gather, rows)
	}
	if err == nil {
		asked.bytes = need
	}
	return err
}

func (asked *rowMemory) giveBack() {
	runmemory.Return(asked.ctx, asked.bytes)
	asked.bytes = 0
}

// rowsWeight is what a number of rows take: in memory, and as the text they are
// saved as.
type rowsWeight struct{ count, size, text int64 }

// rowCount counts the rows that a statement returns, as they come.
type rowCount struct {
	rowsWeight
	// long is the text of the columns whose values are as large as their text. packed
	// is that of the columns whose values are taken apart, and unpacked what they take
	// then.
	long, packed, unpacked int64
	// ask is called once the rows reach next.
	ask  func() error
	next int64
}

// cell counts one value of a row, which the database gave as raw.
func (count *rowCount) cell(name string, col ColumnDef, raw, value any) {
	size := int64(timeBytes)
	if _, ok := value.(time.Time); !ok {
		size = runmemory.Size(value)
	}
	text := textOf(raw)
	switch textIn(col) {
	case longText:
		count.long += text
	case packedText:
		count.packed += text
		count.unpacked += size
	default:
		text = shortText
	}
	count.size += size
	count.text += text + int64(len(name)) + aroundName
}

// row ends a row of so many columns.
func (count *rowCount) row(columns int) error {
	count.count++
	count.size += runmemory.ItemOf(columns)
	if count.size < count.next {
		return nil
	}
	count.next = count.size + askEvery
	return count.ask()
}

// expect is what all rows take, going by the ones that were counted and by how much
// text the database says there is.
func (count *rowCount) expect(all tableText) rowsWeight {
	rows := float64(max(count.count, 1))
	apart := unpackedText
	if count.packed > 0 {
		apart = float64(count.unpacked) / float64(count.packed)
	}
	each := max(0, float64(count.size-count.long-count.unpacked)) / rows
	eachText := max(0, float64(count.text-count.long-count.packed)) / rows
	return rowsWeight{
		count: all.Found,
		size:  int64(each*float64(all.Found)+apart*float64(all.Packed)) + all.Long,
		text:  int64(eachText*float64(all.Found)) + all.Long + all.Packed,
	}
}

const (
	// aroundName is what a value has around its name as JSON.
	aroundName = 4
	// shortText is about how long a number or a date is as JSON.
	shortText = 12
	// unpackedText is what JSON takes in memory for each byte, where none was seen yet.
	unpackedText = 4.0
	// timeBytes is a time in a row: three words.
	timeBytes = 24
)

// tableText is how many rows there are and how much text they have.
type tableText struct{ Found, Long, Packed int64 }

// weigh has the database count the rows that the suffix selects.
func (e *Engine) weigh(ctx context.Context, dialect, table string, cols []ColumnDef, suffix string, args []any) (tableText, error) {
	length := "OCTET_LENGTH(CAST(%s AS TEXT))"
	if dialect == "sqlite" {
		length = "LENGTH(CAST(%s AS BLOB))"
	}
	sums := map[textKind]string{longText: "0", packedText: "0"}
	for _, col := range cols {
		if kind := textIn(col); kind != noText {
			sums[kind] += " + COALESCE(" + fmt.Sprintf(length, quoteIdent(dialect, col.Name)) + ", 0)"
		}
	}
	statement := "SELECT COUNT(*) AS found, COALESCE(SUM(" + sums[longText] + "), 0) AS long, COALESCE(SUM(" + sums[packedText] +
		"), 0) AS packed FROM (SELECT " + quotedProjection(dialect, cols) + " FROM " + quoteIdent(dialect, table) + suffix + ") AS weighed"
	e.emit(statement)
	var found tableText
	if err := e.db.WithContext(ctx).Raw(statement, args...).Scan(&found).Error; err != nil {
		return tableText{}, fmt.Errorf("datastore: count the rows to read: %w", err)
	}
	return found, nil
}

// textKind is how a column's values relate to their text.
type textKind int

const (
	noText textKind = iota
	longText
	packedText
)

func textIn(col ColumnDef) textKind {
	switch col.Type {
	case ColumnString, ColumnOptions, ColumnDecimal:
		return longText
	case ColumnJSON, ColumnFile:
		return packedText
	default:
		return noText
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
