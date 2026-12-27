package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// To delete a row, SQLite reads all of it: a large value lies in a chain of pages, and
// only a page itself says which one is next. A run with 5 MB of data is 1,250 reads, 2.5
// seconds on a disk that does 500 a second, and nobody else could write until they were
// done.
//
// So those pages are read before the delete, on a connection that only reads. They stay in
// the system's cache, and the delete finds them there. That decides nothing: a row that is
// gone or changed by then only cost the reads.

const (
	// readAheadBytes is how much of the runs' data goes in one batch, unless a single run
	// has more. The cache has to keep it until the delete, on a small server too.
	readAheadBytes = 8 << 20
	// sqlitePage is what a value has to be larger than to have pages of its own.
	sqlitePage = 4096
	// readAheadPasses is how often untilQuick reads at most.
	readAheadPasses = 3
	// readAheadAtOnce is how many read at the same time. SQLite has four connections that
	// only read, and on a slow disk each of these takes one for seconds: several sweeps and
	// people who delete runs would leave none for the editor and the API.
	readAheadAtOnce = 2
)

var readingAhead = make(chan struct{}, readAheadAtOnce)

// waitToReadAhead waits until fewer than readAheadAtOnce others read. done lets the next in.
func waitToReadAhead(ctx context.Context) (done func(), err error) {
	select {
	case readingAhead <- struct{}{}:
		return func() { <-readingAhead }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// readAhead reads the pages of the rows that query selects.
//
// after is a column that lies behind the large ones: to get to it SQLite goes along their
// pages and keeps none of them. It must never be empty, 0, 1 or null, which take no room in
// the row.
func readAhead(query *gorm.DB, after string) error {
	if query.Dialector.Name() != "sqlite" {
		return nil
	}
	done, err := waitToReadAhead(query.Statement.Context)
	if err != nil {
		return err
	}
	defer done()
	return readPages(query, after)
}

// readPages is readAhead for who has waited already.
func readPages(query *gorm.DB, after string) error {
	query = query.Select("COUNT(" + after + ")").Session(&gorm.Session{})
	return untilQuick(func() error {
		var rows int64
		return query.Scan(&rows).Error
	})
}

// untilQuick reads again what came slowly: on a small server the first pages can be out of
// the cache by the time the last are in, and what was read twice stays longer.
func untilQuick(read func() error) error {
	for range readAheadPasses {
		began := time.Now()
		if err := read(); err != nil || time.Since(began) < sweepBatchTime {
			return err
		}
	}
	return nil
}

// largeRows is a table with large values.
type largeRows struct {
	model any
	// key is the column with the run's id.
	key string
	// size is how large the values of a row are, which SQLite knows without reading them.
	size string
	// after is as in readAhead, for the values that have such a column.
	after string
	// last is the last value of a row, for the values with nothing behind them, and rest how
	// large those are.
	last, rest string
}

// executionData is where the data of a run lies: every table with large values that
// deleteExecutionRows deletes from.
var executionData = []largeRows{
	{&executionModel{}, "id", sizeOf("input", "output", "error"), "started_at", "", "0"},
	{
		&executionNodeRunModel{}, "execution_id", sizeOf("input", "output", "error", "response", "console", "ai_log"),
		"started_at",
		"COALESCE(ai_log, console, response)",
		sizeOf("response", "console", "ai_log"),
	},
	{&executionWaitModel{}, "execution_id", sizeOf("checkpoint", "resume_output"), "created_at", "", "0"},
	{&executionPlanModel{}, "execution_id", sizeOf("draft_definition"), "", "draft_definition", sizeOf("draft_definition")},
}

func sizeOf(columns ...string) string {
	size := "0"
	for _, column := range columns {
		size += " + COALESCE(OCTET_LENGTH(" + column + "), 0)"
	}
	return size
}

// of selects the rows of these runs.
func (data largeRows) of(tx *gorm.DB, ids []string) *gorm.DB {
	return tx.Model(data.model).Where(data.key+" IN ?", ids)
}

// sizes measures the data of each of these runs in this table.
func (data largeRows) sizes(tx *gorm.DB, ids []string) *gorm.DB {
	return data.of(tx, ids).Select(data.key + " AS id, SUM(" + data.size + ") AS bytes, MAX(" + data.rest + ") AS rest").Group(data.key)
}

// readAhead reads what deleting these runs will read, and returns how many of them, from
// the first, to delete together.
func (store *GORMExecutionStore) readAhead(ctx context.Context, ids []string) (int, error) {
	if store.db.Dialector.Name() != "sqlite" || len(ids) == 0 {
		return len(ids), nil
	}
	done, err := waitToReadAhead(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	type runSize struct {
		ID          string
		Bytes, Rest int64
	}
	db := store.db.WithContext(ctx)
	sizes := make([]map[string]runSize, len(executionData))
	for index, data := range executionData {
		var found []runSize
		if err := data.sizes(db, ids).Scan(&found).Error; err != nil {
			return 0, fmt.Errorf("measure the executions to delete: %w", err)
		}
		sizes[index] = make(map[string]runSize, len(found))
		for _, run := range found {
			sizes[index][run.ID] = run
		}
	}

	taken := 0
	for total := int64(0); taken < len(ids) && total < readAheadBytes; taken++ {
		for _, table := range sizes {
			total += table[ids[taken]].Bytes
		}
	}

	for index, data := range executionData {
		var bytes, rest int64
		for _, id := range ids[:taken] {
			bytes, rest = bytes+sizes[index][id].Bytes, max(rest, sizes[index][id].Rest)
		}
		if data.after != "" && bytes > sqlitePage {
			if err := readPages(data.of(db, ids[:taken]), data.after); err != nil {
				return 0, fmt.Errorf("read the executions to delete: %w", err)
			}
		}
		if rest > sqlitePage {
			large := data.of(db, ids[:taken]).Where(data.rest+" > ?", sqlitePage)
			if err := readLast(large, data.last, rest); err != nil {
				return 0, fmt.Errorf("read the executions to delete: %w", err)
			}
		}
	}
	return taken, nil
}

// readLast reads the pages of the last value of each row. There SQLite takes the value into
// memory, one at a time, so where there is no room for the largest they are left to the
// delete.
func readLast(query *gorm.DB, last string, largest int64) error {
	if !runmemory.Fits(largest) {
		return nil
	}
	defer runmemory.Elsewhere(largest)()
	return readPages(query, "SUBSTR("+last+", 1, 1)")
}
