package repository

import (
	"context"
	"fmt"
	"iter"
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
	// readAheadBytes is how much data goes in one batch, unless a single run or row has
	// more. The cache has to keep it until the delete, on a small server too.
	readAheadBytes = 8 << 20
	// readAheadPart is how much one statement reads, unless a single row has more. A
	// statement sees the database as it was when it began, and until it ends the write-ahead
	// log can't start over: it grows with all that is written meanwhile.
	readAheadPart = 1 << 20
	// readAheadGap is the share of a slow statement's time that nothing is read after it.
	// The log starts over in it, and others get the disk.
	readAheadGap = 4
	// sqlitePage is what a row has to be larger than to have pages of its own.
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

// readPages reads the pages of those of these rows that have pages of their own.
func (rows largeRows) readPages(db *gorm.DB, ids any) error {
	var found []largeRow
	size := rows.size + " + " + rows.rest
	if err := rows.of(db, ids).Select(rows.id+" AS id, "+rows.size+" AS bytes, "+rows.rest+" AS rest").
		Where(size+" > ?", sqlitePage).Scan(&found).Error; err != nil {
		return err
	}
	ctx := db.Statement.Context
	return untilQuick(func() (took time.Duration, err error) {
		read := func(ids []string, column string) error {
			began := time.Now()
			var count int64
			err := db.Model(rows.model).Where(rows.id+" IN ?", ids).Select("COUNT(" + column + ")").Scan(&count).Error
			elapsed := time.Since(began)
			took += elapsed
			if err != nil || elapsed < sweepBatchTime {
				return err
			}
			return rest(ctx, elapsed/readAheadGap)
		}
		if rows.after != "" {
			for part := range parts(found) {
				if err := read(part, rows.after); err != nil {
					return took, err
				}
			}
		}
		for _, row := range found {
			// There SQLite takes the value into memory, so where there is no room for it, it
			// is left to the delete.
			if row.Rest <= sqlitePage || !runmemory.Fits(row.Rest) {
				continue
			}
			release := runmemory.Elsewhere(row.Rest)
			err := read([]string{row.ID}, "SUBSTR("+rows.last+", 1, 1)")
			release()
			if err != nil {
				return took, err
			}
		}
		return took, nil
	})
}

// largeRow is a row with pages of its own: how large the values are that lie before the
// column after, and the ones behind it.
type largeRow struct {
	ID          string
	Bytes, Rest int64
}

// parts divides the rows into what one statement reads.
func parts(rows []largeRow) iter.Seq[[]string] {
	return func(yield func([]string) bool) {
		var part []string
		var bytes int64
		for _, row := range rows {
			if len(part) > 0 && bytes+row.Bytes > readAheadPart {
				if !yield(part) {
					return
				}
				part, bytes = nil, 0
			}
			part, bytes = append(part, row.ID), bytes+row.Bytes
		}
		if len(part) > 0 {
			yield(part)
		}
	}
}

// untilQuick reads again what came slowly: on a small server the first pages can be out of
// the cache by the time the last are in, and what was read twice stays longer. read says how
// long it took, without its rests.
func untilQuick(read func() (time.Duration, error)) error {
	for range readAheadPasses {
		if took, err := read(); err != nil || took < sweepBatchTime {
			return err
		}
	}
	return nil
}

// largeRows is a table with large values.
type largeRows struct {
	model any
	// key is the column by which its rows are deleted, and id the one that tells them apart.
	key, id string
	// size is how large the values are that lie before after, which SQLite knows without
	// reading them.
	size string
	// after is a column behind them: to get to it SQLite goes along their pages and keeps
	// none of them. It must never be empty, 0, 1 or null, which take no room in the row.
	after string
	// last is the last value of a row, for the values with nothing behind them, and rest how
	// large those are.
	last, rest string
}

// waitsOfRuns has the waits of a run, and waitData one of them.
var (
	waitsOfRuns = largeRows{&executionWaitModel{}, "execution_id", "id", sizeOf("checkpoint", "resume_output"), "created_at", "", "0"}
	waitData    = largeRows{&executionWaitModel{}, "id", "id", waitsOfRuns.size, waitsOfRuns.after, "", "0"}
)

// executionData is where the data of a run lies: every table with large values that
// deleteExecutionRows deletes from.
var executionData = []largeRows{
	{&executionModel{}, "id", "id", sizeOf("input", "output", "error"), "started_at", "", "0"},
	{
		&executionNodeRunModel{}, "execution_id", "id", sizeOf("input", "output", "error"), "started_at",
		"COALESCE(ai_log, console, response)", sizeOf("response", "console", "ai_log"),
	},
	waitsOfRuns,
	{&executionPlanModel{}, "execution_id", "execution_id", "0", "", "draft_definition", sizeOf("draft_definition")},
}

// The other tables with large values that a sweep deletes from.
var (
	versionData     = []largeRows{{&workflowVersionModel{}, "id", "id", sizeOf("definition"), "created_at", "", "0"}}
	idempotencyData = []largeRows{{&idempotencyKeyModel{}, "id", "id", sizeOf("response"), "created_at", "", "0"}}
	answerData      = []largeRows{{&endpointAnswerModel{}, "key_hash", "key_hash", sizeOf("headers", "body"), "created_at", "", "0"}}
)

func sizeOf(columns ...string) string {
	size := "0"
	for _, column := range columns {
		size += " + COALESCE(OCTET_LENGTH(" + column + "), 0)"
	}
	return size
}

// of selects the rows with these keys.
func (rows largeRows) of(tx *gorm.DB, keys any) *gorm.DB {
	return tx.Model(rows.model).Where(rows.key+" IN ?", keys)
}

// sizes measures the data under each of these keys.
func (rows largeRows) sizes(tx *gorm.DB, keys any) *gorm.DB {
	return rows.of(tx, keys).Select(rows.key + " AS id, SUM(" + rows.size + " + " + rows.rest + ") AS bytes").Group(rows.key)
}

// readAhead reads what deleting the rows under these keys from these tables will read, and
// returns how many of the keys, from the first, to delete together.
func readAhead[K any](db *gorm.DB, tables []largeRows, keys []K) (int, error) {
	if db.Dialector.Name() != "sqlite" || len(tables) == 0 || len(keys) == 0 {
		return len(keys), nil
	}
	done, err := waitToReadAhead(db.Statement.Context)
	if err != nil {
		return 0, err
	}
	defer done()
	sizes := make(map[string]int64, len(keys))
	var large []largeRows
	for _, rows := range tables {
		var found []largeRow
		if err := rows.sizes(db, keys).Scan(&found).Error; err != nil {
			return 0, fmt.Errorf("measure: %w", err)
		}
		all := int64(0)
		for _, row := range found {
			sizes[row.ID] += row.Bytes
			all += row.Bytes
		}
		if all > sqlitePage {
			large = append(large, rows)
		}
	}
	taken := 0
	for total := int64(0); taken < len(keys) && total < readAheadBytes; taken++ {
		total += sizes[fmt.Sprint(keys[taken])]
	}
	for _, rows := range large {
		if err := rows.readPages(db, keys[:taken]); err != nil {
			return 0, err
		}
	}
	return taken, nil
}
