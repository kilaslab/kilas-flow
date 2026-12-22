package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestASweepSizesItsBatchesByTheTimeTheyTake(t *testing.T) {
	// perRow is what deleting one run costs on some installation.
	for name, perRow := range map[string]time.Duration{
		"small payloads":      20 * time.Microsecond,
		"everyday payloads":   time.Millisecond,
		"large payloads":      20 * time.Millisecond,
		"one row is too much": 300 * time.Millisecond,
	} {
		t.Run(name, func(t *testing.T) {
			pace := newSweepPace(dialect("sqlite"), DefaultExecutionPruneBatch)
			var busy, idle time.Duration
			for round := range 50 {
				elapsed := time.Duration(pace.batch) * perRow
				pause := pace.took(elapsed)
				if pause > sweepLongestRest {
					t.Fatalf("the sweep rests for %s", pause)
				}
				// The first batches find the size.
				if round >= 5 {
					busy, idle = busy+elapsed, idle+pause
				}
			}
			if pace.batch < 1 || pace.batch > DefaultExecutionPruneBatch {
				t.Fatalf("the batch became %d", pace.batch)
			}
			if held := time.Duration(pace.batch) * perRow; held > sweepBatchTime && pace.batch > 1 {
				t.Errorf("a batch of %d holds the database for %s", pace.batch, held)
			}
			if perRow < sweepBatchTime && pace.batch < DefaultExecutionPruneBatch && time.Duration(pace.batch)*perRow < sweepBatchTime/2 {
				t.Errorf("a batch of %d is smaller than it has to be", pace.batch)
			}
			if idle < 3*busy {
				t.Errorf("the sweep was busy for %s and left the database alone for %s", busy, idle)
			}
		})
	}
	if pace := newSweepPace(dialect("sqlite"), 2); pace.batch != 2 || pace.took(0) != 0 || pace.batch != 2 {
		t.Errorf("a sweep limited to 2 takes %d", pace.batch)
	}
}

// On PostgreSQL a batch spends most of its time on the way to the server and
// back, 50 ms and more on some networks and the same for one row as for a
// hundred. Paced by the clock, its batches would shrink to a row each and the
// sweep would never catch up with the runs that come in.
func TestASweepOnPostgresKeepsItsBatchesFull(t *testing.T) {
	pace := newSweepPace(dialect("postgres"), DefaultExecutionPruneBatch)
	for range 20 {
		if pause := pace.took(80 * time.Millisecond); pause != 0 || pace.batch != DefaultExecutionPruneBatch {
			t.Fatalf("the sweep rests for %s and goes on with batches of %d", pause, pace.batch)
		}
	}
}

// dialect is a database of that kind that nothing connects to.
func dialect(name string) *gorm.DB {
	if name == "sqlite" {
		return &gorm.DB{Config: &gorm.Config{Dialector: sqlite.Open("")}}
	}
	return &gorm.DB{Config: &gorm.Config{Dialector: postgres.Open("")}}
}

func TestAShutdownEndsASweepsRest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rest(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("rest() = %v, want it to end with the context", err)
	}
}
