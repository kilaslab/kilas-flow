package repository

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// largeValue is more than a connection to SQLite keeps in its own cache.
const largeValue = 3 << 20

func large(size int) []byte {
	value := make([]byte, size)
	_, _ = rand.Read(value)
	return value
}

// readSoFar is how many bytes this process has read, from a disk or from the system's cache.
func readSoFar(t *testing.T) int64 {
	t.Helper()
	counters, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skipf("this system doesn't count what a process reads: %v", err)
	}
	var bytes int64
	if _, err := fmt.Sscanf(string(counters), "rchar: %d", &bytes); err != nil {
		t.Fatalf("read %q: %v", counters, err)
	}
	return bytes
}

// oldRun stores a run that finished a day ago and must go.
func oldRun(t *testing.T, db *database.DB, seed historySeed, id string, change func(run *executionModel, node *executionNodeRunModel), more ...any) {
	t.Helper()
	old := time.Now().UTC().Add(-24 * time.Hour)
	run := executionModel{
		ID: id, TenantID: seed.tenant.ID, WorkflowID: seed.workflow, WorkflowVersionID: seed.id(1), Status: "succeeded", Trigger: "manual",
		Input: []byte(`{}`), Output: []byte(`{}`), Error: []byte(`{}`), StartedAt: old, FinishedAt: &old, DiscardAfter: &old,
	}
	node := executionNodeRunModel{
		ID: id + "_node", TenantID: seed.tenant.ID, ExecutionID: id, NodeID: "node", Attempt: 1, Status: "succeeded",
		Input: []byte(`{}`), Output: []byte(`{}`), Error: []byte(`{}`), StartedAt: old, FinishedAt: &old,
	}
	if change != nil {
		change(&run, &node)
	}
	for _, row := range append([]any{&run, &node}, more...) {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
}

// Nothing but the delete itself may need the connection that writes: with another writer on
// it, a sweep reads all that it will delete, and then waits.
func TestLargeRowsAreReadBeforeTheirDelete(t *testing.T) {
	old := time.Now().UTC().Add(-24 * time.Hour)
	run := func(change func(run *executionModel, node *executionNodeRunModel), more ...any) func(*testing.T, *database.DB, historySeed) {
		return func(t *testing.T, db *database.DB, seed historySeed) { oldRun(t, db, seed, "run", change, more...) }
	}
	wait := executionWaitModel{
		TenantID: "ahead", ExecutionID: "run", WorkflowID: "wf_ahead", NodeID: "wait", TokenHash: "hash", Checkpoint: []byte(`{}`),
		ExpiresAt: old, CreatedAt: old, UpdatedAt: old,
	}
	checkpoint, resumed := wait, wait
	checkpoint.Checkpoint, resumed.ResumeOutput = large(largeValue), large(largeValue)
	row := func(row any) func(*testing.T, *database.DB, historySeed) {
		return func(t *testing.T, db *database.DB, _ historySeed) {
			if err := db.Create(row).Error; err != nil {
				t.Fatalf("create %T: %v", row, err)
			}
		}
	}

	ctx := context.Background()
	retention := func(db *gorm.DB) (int, error) {
		return NewExecutionStore(db).PruneExpired(ctx, ExecutionRetention{MaxAge: time.Hour}, nil)
	}
	for name, one := range map[string]struct {
		store  func(*testing.T, *database.DB, historySeed)
		delete func(db *gorm.DB) (int, error)
	}{
		"input":  {run(func(run *executionModel, _ *executionNodeRunModel) { run.Input = large(largeValue) }), retention},
		"output": {run(func(run *executionModel, _ *executionNodeRunModel) { run.Output = large(largeValue) }), retention},
		"error":  {run(func(run *executionModel, _ *executionNodeRunModel) { run.Error = large(largeValue) }), retention},
		"a node's input": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Input = large(largeValue)
		}), retention},
		"a node's output": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Output = large(largeValue)
		}), retention},
		"a node's error": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Error = large(largeValue)
		}), retention},
		"a node's response": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Response = large(largeValue)
		}), retention},
		"a node's console": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Response, node.Console = []byte(`{}`), large(largeValue)
		}), retention},
		"a node's response before a console": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Response, node.Console = large(largeValue), []byte(`[]`)
		}), retention},
		"a node's calls to a model": {run(func(_ *executionModel, node *executionNodeRunModel) {
			node.Console, node.AILog = []byte(`[]`), large(largeValue)
		}), retention},
		"a wait's checkpoint": {run(nil, &checkpoint), retention},
		"a wait's answer":     {run(nil, &resumed), retention},
		"a draft":             {run(nil, &executionPlanModel{ExecutionID: "run", TenantID: "ahead", DraftDefinition: large(largeValue)}), retention},
		"a run that isn't kept": {
			run(func(run *executionModel, _ *executionNodeRunModel) { run.Output = large(largeValue) }),
			func(db *gorm.DB) (int, error) {
				return NewExecutionStore(db).DiscardUnsaved(ctx, time.Now(), 0, nil)
			},
		},
		"a run somebody deletes": {
			run(func(run *executionModel, _ *executionNodeRunModel) { run.Output = large(largeValue) }),
			func(db *gorm.DB) (int, error) {
				return 1, NewExecutionStore(db).DeleteFinished(ctx, TenantScope{ID: "ahead"}, "run", nil)
			},
		},
		"a version": {
			func(t *testing.T, db *database.DB, seed historySeed) {
				if err := db.Model(&workflowVersionModel{}).Where("id = ?", seed.id(1)).Update("definition", large(largeValue)).Error; err != nil {
					t.Fatal(err)
				}
			},
			func(db *gorm.DB) (int, error) {
				return NewWorkflowStore(db).WithRetention(RetentionPolicy{MaxVersions: 1}).pruneVersions(ctx, TenantScope{ID: "ahead"}, "wf_ahead")
			},
		},
		"a kept answer": {
			row(&endpointAnswerModel{TenantID: "ahead", KeyHash: "ahead", Body: large(largeValue), Headers: []byte(`{}`), CreatedAt: old, ExpiresAt: old}),
			func(db *gorm.DB) (int, error) {
				removed, err := NewEndpointAnswerStore(db).PruneExpired(ctx, time.Now(), 0)
				return int(removed), err
			},
		},
		"an idempotency key's response": {
			row(&idempotencyKeyModel{TenantID: "ahead", IdempotencyKey: "a", Response: large(largeValue), CreatedAt: old, ExpiresAt: old}),
			func(db *gorm.DB) (int, error) {
				removed, err := NewIdempotencyStore(db).Sweep(ctx, time.Now(), 0)
				return int(removed), err
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
				if db.Dialector.Name() != "sqlite" {
					t.Skip("only SQLite reads what it deletes")
				}
				seed := historySeed{tenant: TenantScope{ID: "ahead"}, workflow: "wf_ahead", ages: make([]time.Duration, 2)}
				seed.save(t, db)
				one.store(t, db, seed)

				writer := db.Begin()
				if writer.Error != nil {
					t.Fatal(writer.Error)
				}
				defer writer.Rollback()
				before := readSoFar(t)
				type outcome struct {
					removed int
					err     error
				}
				ended := make(chan outcome, 1)
				go func() {
					removed, err := one.delete(db.DB)
					ended <- outcome{removed, err}
				}()
				for deadline := time.Now().Add(10 * time.Second); readSoFar(t)-before < largeValue; time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("read %d bytes before the delete, want the %d of the value", readSoFar(t)-before, largeValue)
					}
				}
				select {
				case got := <-ended:
					t.Fatalf("deleted beside another writer: %+v", got)
				default:
				}
				if err := writer.Commit().Error; err != nil {
					t.Fatal(err)
				}
				if got := <-ended; got.err != nil || got.removed != 1 {
					t.Errorf("the delete = (%d, %v), want one", got.removed, got.err)
				}
			})
		})
	}
}

// The last value of a node run comes into memory to be read, so it is left out where it
// doesn't fit. The run goes all the same.
func TestAValueThatDoesNotFitIsNotReadAhead(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() != "sqlite" {
			t.Skip("only SQLite reads what it deletes")
		}
		seed := historySeed{tenant: TenantScope{ID: "ahead"}, workflow: "wf_ahead", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		oldRun(t, db, seed, "run", func(_ *executionModel, node *executionNodeRunModel) { node.Response = large(largeValue) })
		runmemory.Container(1 << 20)
		t.Cleanup(func() { runmemory.Container(0) })
		store, before := NewExecutionStore(db.DB), readSoFar(t)
		if taken, err := readAhead(store.db.WithContext(context.Background()), executionData, []string{"run"}); taken != 1 || err != nil {
			t.Fatalf("readAhead() = (%d, %v)", taken, err)
		}
		if read := readSoFar(t) - before; read >= largeValue {
			t.Errorf("read %d bytes", read)
		}
		if removed, err := store.PruneExpired(context.Background(), ExecutionRetention{MaxAge: time.Hour}, nil); removed != 1 || err != nil {
			t.Errorf("PruneExpired() = (%d, %v)", removed, err)
		}
	})
}

// Runs with much data go a few at a time, whatever the pace allows, and a batch that was cut
// short is not the end of the sweep.
func TestABatchOfLargeRunsIsCutShort(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		seed := historySeed{tenant: TenantScope{ID: "ahead"}, workflow: "wf_ahead", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		t.Cleanup(func() { db.Where("tenant_id = ?", seed.tenant.ID).Delete(&executionNodeRunModel{}) })
		var ids []string
		for index, size := range []int{2, 2, 2, readAheadBytes / 2, readAheadBytes / 2, 2, readAheadBytes + 1, readAheadBytes + 1} {
			id := fmt.Sprintf("run%d", index)
			ids = append(ids, id)
			oldRun(t, db, seed, id, func(_ *executionModel, node *executionNodeRunModel) { node.Output = large(size) })
		}
		store, ctx := NewExecutionStore(db.DB), context.Background()
		sqlite := db.Dialector.Name() == "sqlite"
		for _, want := range []struct{ from, taken int }{{0, 5}, {4, 3}, {6, 1}, {7, 1}, {8, 0}} {
			if !sqlite {
				want.taken = len(ids) - want.from
			}
			if taken, err := readAhead(store.db.WithContext(ctx), executionData, ids[want.from:]); taken != want.taken || err != nil {
				t.Errorf("from run %d on it takes (%d, %v), want %d", want.from, taken, err, want.taken)
			}
		}

		var batches []int64
		if err := db.Callback().Delete().After("gorm:delete").Register("test:batches", func(tx *gorm.DB) {
			if tx.Statement.Table == db.NamingStrategy.TableName("executions") {
				batches = append(batches, tx.RowsAffected)
			}
		}); err != nil {
			t.Fatal(err)
		}
		var gone []string
		removed, err := store.PruneExpired(ctx, ExecutionRetention{MaxAge: time.Hour}, func(_, id string) error {
			gone = append(gone, id)
			return nil
		})
		if removed != len(ids) || err != nil {
			t.Errorf("PruneExpired() = (%d, %v), want all %d", removed, err, len(ids))
		}
		if sqlite && (len(batches) < 3 || batches[0] != 1) {
			t.Errorf("batches of %v runs, want the first to find out how long one takes", batches)
		}
		slices.Sort(gone)
		if strings.Join(gone, " ") != strings.Join(ids, " ") {
			t.Errorf("the files of %v went, want each run's once", gone)
		}
	})
}

// However many delete at once, some of the connections that read stay free.
func TestReadingAheadLeavesConnectionsForOthers(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() != "sqlite" {
			t.Skip("only SQLite reads what it deletes")
		}
		seed := historySeed{tenant: TenantScope{ID: "ahead"}, workflow: "wf_ahead", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		const people = 8
		for index := range people {
			oldRun(t, db, seed, fmt.Sprint("run", index), func(run *executionModel, _ *executionNodeRunModel) { run.Output = large(1 << 20) })
		}
		var now, most atomic.Int32
		callbacks := db.Callback().Row()
		if err := callbacks.Before("gorm:row").Register("test:begin", func(tx *gorm.DB) {
			if _, reads := tx.Statement.Clauses["SELECT"]; !reads && len(tx.Statement.Selects) == 0 {
				return
			}
			working := now.Add(1)
			for before := most.Load(); working > before && !most.CompareAndSwap(before, working); before = most.Load() {
			}
			time.Sleep(20 * time.Millisecond)
		}); err != nil {
			t.Fatal(err)
		}
		if err := callbacks.After("gorm:row").Register("test:end", func(tx *gorm.DB) {
			if _, reads := tx.Statement.Clauses["SELECT"]; reads || len(tx.Statement.Selects) > 0 {
				now.Add(-1)
			}
		}); err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for index := range people {
			group.Go(func() {
				if err := NewExecutionStore(db.DB).DeleteFinished(context.Background(), seed.tenant, fmt.Sprint("run", index), nil); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if got := most.Load(); got < 1 || got > 2 {
			t.Errorf("%d of the four connections that read were taken, want at most two", got)
		}
		ctx, cancel := context.WithCancel(context.Background())
		for range readAheadAtOnce {
			done, err := waitToReadAhead(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer done()
		}
		// A run that is to wait does not wait for them.
		NewExecutionStore(db.DB).readWaitAhead(context.Background(), 1)
		cancel()
		if _, err := readAhead(db.DB.WithContext(ctx), executionData, []string{"run"}); !errors.Is(err, context.Canceled) {
			t.Errorf("who gave up while it waited got %v", err)
		}
	})
}

func TestASweepLeavesTheDiskAsLongAsItRead(t *testing.T) {
	pace := newSweepPace(dialect("sqlite"), 100)
	if pause := pace.after(1, 2*sweepBatchTime, 0); pause != sweepRest*2*sweepBatchTime || pace.batch != 1 {
		t.Errorf("after one slow run it rests for %s and takes %d", pause, pace.batch)
	}
	for _, one := range []struct{ held, reading, want time.Duration }{
		{10 * time.Millisecond, time.Second, time.Second},
		{10 * time.Millisecond, 5 * time.Millisecond, sweepRest * 10 * time.Millisecond},
		{10 * time.Millisecond, time.Minute, sweepLongestRest},
	} {
		if got := pace.after(1, one.held, one.reading); got != one.want {
			t.Errorf("after(%s, %s) = %s, want %s", one.held, one.reading, got, one.want)
		}
	}
	if got := newSweepPace(dialect("postgres"), 100).after(100, time.Second, time.Second); got != 0 {
		t.Errorf("on PostgreSQL it rests for %s", got)
	}
}

func TestWhatComesSlowlyIsReadAgain(t *testing.T) {
	broken := errors.New("broken")
	for _, one := range []struct {
		slow, reads int
		err         error
	}{{0, 1, nil}, {1, 2, nil}, {99, readAheadPasses, nil}, {99, 1, broken}} {
		reads := 0
		err := untilQuick(func() (time.Duration, error) {
			if reads++; reads <= one.slow {
				return sweepBatchTime, one.err
			}
			return sweepBatchTime - 1, one.err
		})
		if reads != one.reads || !errors.Is(err, one.err) {
			t.Errorf("%d slow: read %d times, %v, want %d, %v", one.slow, reads, err, one.reads, one.err)
		}
	}
}

// While a statement reads, the write-ahead log can't start over. So none reads more than a
// part or one row, and after a slow one nothing is read for a while.
func TestReadingAheadLeavesGaps(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() != "sqlite" {
			t.Skip("only SQLite reads what it deletes")
		}
		seed := historySeed{tenant: TenantScope{ID: "ahead"}, workflow: "wf_ahead", ages: make([]time.Duration, 1)}
		seed.save(t, db)
		const nodes = 3
		var more []any
		for index := range nodes {
			more = append(more, &executionNodeRunModel{
				ID: fmt.Sprint("large", index), TenantID: seed.tenant.ID, ExecutionID: "run", NodeID: "loop", RunIndex: index, Sequence: index + 1, Attempt: 1, Status: "succeeded",
				Input: []byte(`{}`), Output: large(readAheadPart), Error: []byte(`{}`), Response: large(sqlitePage + 1), StartedAt: time.Now(),
			})
		}
		oldRun(t, db, seed, "run", nil, more...)

		const slow = 2 * sweepBatchTime
		var ends, gaps []time.Duration
		began, reads := time.Now(), 0
		counts := func(tx *gorm.DB) bool {
			return len(tx.Statement.Selects) == 1 && strings.HasPrefix(tx.Statement.Selects[0], "COUNT(")
		}
		callbacks := db.Callback().Row()
		if err := callbacks.Before("gorm:row").Register("test:begin", func(tx *gorm.DB) {
			if !counts(tx) {
				return
			}
			if len(ends) > 0 {
				gaps = append(gaps, time.Since(began)-ends[len(ends)-1])
			}
			reads++
			time.Sleep(slow)
		}); err != nil {
			t.Fatal(err)
		}
		if err := callbacks.After("gorm:row").Register("test:end", func(tx *gorm.DB) {
			if counts(tx) {
				ends = append(ends, time.Since(began))
			}
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := readAhead(db.DB.WithContext(context.Background()), executionData, []string{"run"}); err != nil {
			t.Fatal(err)
		}
		if want := 2 * nodes * readAheadPasses; reads != want {
			t.Errorf("%d statements read the run, want %d: its rows and their last values one by one, each time", reads, want)
		}
		if err := errors.Join(callbacks.Remove("test:begin"), callbacks.Remove("test:end")); err != nil {
			t.Fatal(err)
		}
		if removed, err := NewExecutionStore(db.DB).PruneExpired(context.Background(), ExecutionRetention{MaxAge: time.Hour}, nil); removed != 1 || err != nil {
			t.Errorf("PruneExpired() = (%d, %v)", removed, err)
		}
		for index, gap := range gaps {
			if gap < slow/readAheadGap {
				t.Errorf("gap %d is %s, want a quarter of the %s before it", index, gap, slow)
			}
		}
	})
}

func TestSmallRowsAreReadTogether(t *testing.T) {
	var rows []largeRow
	for index, size := range []int64{1, readAheadPart - 1, 1, readAheadPart + 1, 5, 5} {
		rows = append(rows, largeRow{ID: fmt.Sprint(index), Bytes: size})
	}
	if got := fmt.Sprint(slices.Collect(parts(rows))); got != "[[0 1] [2] [3] [4 5]]" {
		t.Errorf("parts = %s", got)
	}
	if got := slices.Collect(parts(nil)); len(got) != 0 {
		t.Errorf("nothing is divided into %v", got)
	}
}
