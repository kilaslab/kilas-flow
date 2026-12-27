package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// A sweep deletes in small transactions, and still it can shut everyone else
// out. SQLite has one writer and this server one connection to it, so with the
// batches back to back every query of a request waits for a batch of its own:
// clearing a quarter of an hour's runs kept webhook callers waiting for up to
// 23 seconds in a load test.
//
// PostgreSQL has room beside a sweep, so there the batches stay full and
// follow one another. Pacing them would do harm: what a batch takes there is
// mostly the way to the server and back, the same for one row as for many, and
// batches made smaller for it would fall behind the runs that come in.
const (
	// sweepBatchTime is how long one batch should hold the database.
	sweepBatchTime = 50 * time.Millisecond
	// sweepRest is how long a sweep then leaves it alone, in batches: a sweep
	// takes a quarter of the database's time and no more.
	sweepRest = 3
	// sweepLongestRest bounds that where a batch was slow for another reason,
	// such as a lock someone else held.
	sweepLongestRest = 5 * time.Second
	// sweepFirstBatch is what a sweep starts with, before it knows how long a
	// row takes here. That depends on the payloads and the disk, a hundredfold
	// between a run of a few bytes and one of a megabyte.
	sweepFirstBatch = 20
)

// sweepPace sizes a sweep's batches by how long they take, and rests between
// them.
type sweepPace struct {
	// batch is how many rows the next transaction takes, limit its most.
	batch, limit int
	// free is a sweep that takes full batches and no rest.
	free bool
}

func newSweepPace(db *gorm.DB, limit int) *sweepPace {
	if db.Dialector.Name() != "sqlite" {
		return &sweepPace{batch: limit, limit: limit, free: true}
	}
	return &sweepPace{batch: min(sweepFirstBatch, limit), limit: limit}
}

// took learns from a batch that held the database for this long, and answers
// how long to leave it alone.
func (pace *sweepPace) took(elapsed time.Duration) time.Duration {
	if pace.free {
		return 0
	}
	next := 2 * pace.batch
	if elapsed > 0 {
		next = min(next, int(time.Duration(pace.batch)*sweepBatchTime/elapsed))
	}
	pace.batch = min(max(next, 1), pace.limit)
	return min(sweepRest*elapsed, sweepLongestRest)
}

// after is took for a batch of rows that were read ahead for a while first, which may be
// fewer than the pace allowed. The reading held nobody up, but it kept the disk busy, so the
// disk gets as long for the others.
func (pace *sweepPace) after(rows int, held, reading time.Duration) time.Duration {
	if pace.free {
		return 0
	}
	pace.batch = rows
	return max(pace.took(held), min(reading, sweepLongestRest))
}

// timed runs query on a connection of its own and reports how long it took,
// without the time spent waiting for that connection: on a busy SQLite server
// that wait is most of it, and would shrink the batches until a sweep could
// not keep up.
func timed(db *gorm.DB, query func(*gorm.DB) error) (held time.Duration, err error) {
	err = db.Connection(func(tx *gorm.DB) error {
		began := time.Now()
		defer func() { held = time.Since(began) }()
		return query(tx)
	})
	return held, err
}

// rest leaves the database alone for a while, or until ctx ends.
func rest(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// sweepRows deletes the rows that find names, at most batch at a time and at the
// pace of a sweepPace, and returns how many went. what names them in an error.
//
// remove has to ask again whether a row may go: it can have changed since it was found.
func sweepRows[K any](
	ctx context.Context, db *gorm.DB, batch int, what string,
	find func(tx *gorm.DB, limit int) ([]K, error),
	remove func(tx *gorm.DB, keys []K) *gorm.DB,
) (int64, error) {
	pace := newSweepPace(db, batch)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		wanted := pace.batch
		keys, err := find(db.WithContext(ctx), wanted)
		if err != nil {
			return total, fmt.Errorf("read %s: %w", what, err)
		}
		if len(keys) == 0 {
			return total, nil
		}
		var removed int64
		held, err := timed(db.WithContext(ctx), func(tx *gorm.DB) error {
			result := remove(tx, keys)
			removed = result.RowsAffected
			return result.Error
		})
		if err != nil {
			return total, fmt.Errorf("delete %s: %w", what, err)
		}
		total += removed
		// A batch that removed nothing means that another process was there first,
		// and the same rows would be found for ever.
		if removed == 0 || len(keys) < wanted {
			return total, nil
		}
		if err := rest(ctx, pace.took(held)); err != nil {
			return total, err
		}
	}
}
