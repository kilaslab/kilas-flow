package engine

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// countedStore is an execution store that knows how many runs a month has.
type countedStore struct {
	ExecutionStore
	mu   sync.Mutex
	runs map[string]int64 // by month, as 2026-12
	// during, if set, runs while they are counted.
	during func(context.Context)
	err    error
	asked  int
}

func (store *countedStore) RunsInMonth(ctx context.Context, _ repository.TenantScope, month time.Time) (int64, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.asked++
	if store.during != nil {
		store.during(ctx)
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return store.runs[month.UTC().Format("2006-01")], store.err
}

type monthFixture struct {
	*Service
	store *countedStore
	limit int
	at    time.Time
	log   bytes.Buffer
}

func newMonthFixture(limit int) *monthFixture {
	fixture := &monthFixture{store: &countedStore{runs: map[string]int64{}}, limit: limit, at: time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)}
	fixture.Service = &Service{
		executions: fixture.store, log: slog.New(slog.NewTextHandler(&fixture.log, nil)),
		runsPerMonth: func(context.Context, string) int { return fixture.limit },
		now:          func() time.Time { return fixture.at },
	}
	return fixture
}

func (fixture *monthFixture) refused(t *testing.T) *execution.MonthlyLimitError {
	t.Helper()
	err := fixture.AdmitMonth(context.Background(), "acme")
	if err == nil {
		return nil
	}
	refused, ok := errors.AsType[*execution.MonthlyLimitError](err)
	if !ok {
		t.Fatalf("AdmitMonth() = %v, want a *MonthlyLimitError", err)
	}
	return refused
}

func TestTheMonthsRunsAreCountedNowAndThenAndOftenerNearTheLimit(t *testing.T) {
	month := newMonthFixture(1000)
	for started := range 250 {
		if refused := month.refused(t); refused != nil {
			t.Fatalf("refused with %d runs used: %v", started, refused)
		}
		month.months.started("acme")
	}
	if month.store.asked != 1 {
		t.Errorf("the runs were counted %d times for the first quarter of them, want once", month.store.asked)
	}
	// Another process started as many.
	month.store.runs["2026-12"] = 500
	for started := range 124 {
		if refused := month.refused(t); refused != nil {
			t.Fatalf("refused with %d runs used: %v", 500+started, refused)
		}
		month.months.started("acme")
	}
	if month.store.asked != 2 {
		t.Errorf("the runs were counted %d times, want again after a quarter of what was left", month.store.asked)
	}
	month.store.runs["2026-12"], month.at = 1000, month.at.Add(monthCountedFor)
	refused := month.refused(t)
	if refused == nil || refused.Limit != 1000 || refused.Used != 1000 || !refused.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("refused = %+v, want 1000 of 1000 until January", refused)
	}
	if _ = month.refused(t); month.store.asked != 3 {
		t.Errorf("the runs were counted %d times, want three: a refusal stands for a while", month.store.asked)
	}
	// Counted again they are what the database says.
	month.store.runs["2026-12"], month.at = 999, month.at.Add(monthCountedFor)
	if refused := month.refused(t); refused != nil {
		t.Fatalf("refused = %+v with 999 runs counted", refused)
	}
}

// Two processes near the limit at once go past it by next to nothing.
func TestTwoProcessesStopTogether(t *testing.T) {
	first := newMonthFixture(1000)
	second := newMonthFixture(1000)
	second.store = first.store
	second.Service.executions = first.store
	processes := []*monthFixture{first, second}
	var started int64
	for refused := 0; refused < 2; {
		refused = 0
		for _, process := range processes {
			if process.refused(t) != nil {
				refused++
				continue
			}
			started++
			first.store.runs["2026-12"] = started
			process.months.started("acme")
		}
		if started > 1100 {
			break
		}
	}
	if started < 1000 || started > 1001 {
		t.Errorf("two processes started %d runs of 1000", started)
	}
	if first.store.asked > 100 {
		t.Errorf("the runs were counted %d times", first.store.asked)
	}
}

func TestANewMonthStartsAtNoneAndARaisedLimitCountsAtOnce(t *testing.T) {
	month := newMonthFixture(2)
	month.store.runs["2026-12"] = 2
	if month.refused(t) == nil {
		t.Fatal("admitted with every run used")
	}
	month.limit = 3
	if refused := month.refused(t); refused != nil {
		t.Fatalf("refused = %v after the limit was raised", refused)
	}
	month.limit = 2
	// Three seconds on, sooner than the runs are counted again, it is January.
	month.at = month.at.Add(58 * time.Second)
	if month.refused(t) == nil {
		t.Fatal("admitted a moment before the month ended")
	}
	month.at = month.at.Add(3 * time.Second)
	if refused := month.refused(t); refused != nil {
		t.Fatalf("refused = %v in a new month", refused)
	}
	if got := strings.Count(month.log.String(), "has used its runs for the month"); got != 1 {
		t.Errorf("logged %d times that December's runs are used, want once:\n%s", got, month.log.String())
	}
	month.store.runs["2027-01"], month.at = 2, month.at.Add(time.Hour+monthCountedFor)
	first, second := month.refused(t), month.refused(t)
	if first == nil || second == nil {
		t.Fatal("admitted with January's runs used")
	}
	if got := strings.Count(month.log.String(), "has used its runs for the month"); got != 2 {
		t.Errorf("logged %d times, want once for each month:\n%s", got, month.log.String())
	}
}

// A run that began just before the count is in it and noted after it. Added twice it
// has the tenant's runs counted again, and refuses nothing.
func TestARunNotedTwiceRefusesNothing(t *testing.T) {
	month := newMonthFixture(5)
	month.store.runs["2026-12"] = 4
	_ = month.refused(t)
	month.months.started("acme")
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %+v with 4 runs in the database", refused)
	}
	month.store.runs["2026-12"] = 5
	month.months.started("acme")
	if month.refused(t) == nil {
		t.Error("admitted with 5 of 5 runs")
	}
}

// Who asks while the runs are counted again goes by the last count, and waits only
// where there is none or it would be refused.
func TestACountHoldsUpOnlyWhoItWouldRefuse(t *testing.T) {
	month := newMonthFixture(3)
	month.store.runs["2026-12"] = 1
	_ = month.refused(t)
	month.at = month.at.Add(monthCountedFor)
	month.store.mu.Lock() // The database is slow.
	counting := make(chan error, 1)
	go func() { counting <- month.AdmitMonth(context.Background(), "acme") }()
	known := month.months.of("acme", month.at)
	for len(known.counting) == 0 {
		time.Sleep(time.Millisecond)
	}
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %v while the runs are counted", refused)
	}
	month.months.started("acme")
	month.months.started("acme")
	waiting := make(chan error, 1)
	go func() { waiting <- month.AdmitMonth(context.Background(), "acme") }()
	select {
	case err := <-waiting:
		t.Errorf("who may be the last one did not wait for the count: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	month.store.runs["2026-12"] = 3
	month.store.mu.Unlock()
	if err := <-waiting; err == nil {
		t.Error("admitted with 3 of 3 runs")
	}
	<-counting
}

// A count that began in December says nothing about January.
func TestACountThatSpansTheEndOfAMonthIsDropped(t *testing.T) {
	month := newMonthFixture(100)
	month.store.runs["2026-12"] = 100
	december := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	january := december.Add(2 * time.Second)
	month.at = december
	known := month.months.of("acme", december)
	month.store.during = func(context.Context) {
		month.store.during = nil
		// Somebody else asks a moment later, in the new month.
		start, _ := execution.MonthOf(january)
		known.enough(start, january, 100)
	}
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %+v by a count of another month", refused)
	}
	month.at = january
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %+v in January, by the runs of December", refused)
	}
	if month.store.asked != 2 {
		t.Errorf("counted %d times, want each month once", month.store.asked)
	}
}

// Who waits for a count of somebody else's leaves with its own context, and a
// count that hangs is given up.
func TestNobodyIsHeldByACountThatHangs(t *testing.T) {
	month := newMonthFixture(1)
	month.store.runs["2026-12"] = 1
	begun := make(chan struct{})
	month.store.during = func(ctx context.Context) {
		if _, bounded := ctx.Deadline(); !bounded {
			t.Error("the count may take for ever")
		}
		close(begun)
		<-ctx.Done()
	}
	hanging, leave := context.WithCancel(context.Background())
	counted := make(chan error, 1)
	go func() { counted <- month.AdmitMonth(hanging, "acme") }()
	<-begun
	brief, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	waited := time.Now()
	if err := month.AdmitMonth(brief, "acme"); err != nil {
		t.Errorf("refused without a count: %v", err)
	}
	if took := time.Since(waited); took > time.Second {
		t.Errorf("waited %s for somebody else's count", took)
	}
	leave()
	if err := <-counted; err != nil {
		t.Errorf("refused by a count that was given up: %v", err)
	}
	month.store.during = nil
	if month.refused(t) == nil {
		t.Error("admitted with every run used")
	}
}

// A count that panics leaves the next one free to count.
func TestACountThatPanicsHoldsUpNobody(t *testing.T) {
	month := newMonthFixture(1)
	month.store.runs["2026-12"] = 1
	month.store.during = func(context.Context) { panic("a driver's") }
	func() {
		defer func() { _ = recover() }()
		_ = month.refused(t)
	}()
	month.store.during = nil
	if month.refused(t) == nil {
		t.Error("admitted with every run used")
	}
}

// A fast run has no row until some time after it answered, and counts all the same.
func TestRunsWithoutARowCount(t *testing.T) {
	month := newMonthFixture(10)
	month.store.runs["2026-12"] = 7
	for _, run := range []*FastRun{{ID: "a"}, {ID: "b"}} {
		month.unwritten.add(run, "acme")
	}
	month.unwritten.add(&FastRun{ID: "theirs"}, "globex")
	month.fast = &fastRuns{recorder: &fastRecorder{pending: []pendingRun{
		{run: repository.FinishedRun{Record: execution.Record{ID: "b", TenantID: "acme"}}},
		{run: repository.FinishedRun{Record: execution.Record{ID: "c", TenantID: "acme"}}},
		{run: repository.FinishedRun{Record: execution.Record{ID: "d", TenantID: "globex"}}},
		{run: repository.FinishedRun{Record: execution.Record{ID: "stored while it ran", TenantID: "acme", LeaseOwner: "me"}}},
		{run: repository.FinishedRun{Record: execution.Record{ID: "not taken", TenantID: "acme"}, Withdrawn: true}},
	}}}
	refused := month.refused(t)
	if refused == nil || refused.Used != 10 {
		t.Fatalf("refused = %+v, want 7 counted and a, b and c", refused)
	}
	// One of them turned out not to be taken, so it does not refuse for long.
	month.fast.recorder.pending = nil
	month.at = month.at.Add(fastFlushEvery)
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %+v with 9 runs", refused)
	}
}

// Nobody loses runs to a database that is away for a moment.
func TestRunsThatCannotBeCountedAreNotRefusedForIt(t *testing.T) {
	month := newMonthFixture(2)
	month.store.err = errors.New("away")
	if refused := month.refused(t); refused != nil {
		t.Fatalf("refused = %v without a count", refused)
	}
	_ = month.refused(t)
	if month.store.asked != 1 {
		t.Errorf("a database that is away was asked %d times at once, want once", month.store.asked)
	}
	month.store.err, month.store.runs["2026-12"], month.at = nil, 2, month.at.Add(monthCountedFor)
	if month.refused(t) == nil {
		t.Fatal("admitted with every run used")
	}
	month.store.err, month.store.runs["2026-12"], month.at = errors.New("away"), 0, month.at.Add(monthCountedFor)
	if month.refused(t) == nil {
		t.Fatal("the last count did not stand")
	}
}

// A count that hangs is tried once by one caller and holds up no queue of them,
// however many runs were started since the last one.
func TestACountThatHangsIsNotTriedByEveryCaller(t *testing.T) {
	month := newMonthFixture(4)
	if refused := month.refused(t); refused != nil {
		t.Fatal(refused)
	}
	for range 4 {
		month.months.started("acme")
	}
	month.store.err = errors.New("timed out")
	for range 5 {
		if refused := month.refused(t); refused != nil {
			t.Fatalf("refused = %v without a count", refused)
		}
	}
	if month.store.asked != 2 {
		t.Errorf("the database was asked %d times, want once more", month.store.asked)
	}
	month.store.err, month.store.runs["2026-12"], month.at = nil, 4, month.at.Add(monthCountedFor)
	if month.refused(t) == nil {
		t.Error("admitted with every run used, once they can be counted again")
	}
}

// A count is as old as its end: one that takes long is not old when it is there.
func TestASlowCountIsUsedOnceItIsThere(t *testing.T) {
	month := newMonthFixture(1)
	month.unwritten.add(&FastRun{ID: "a"}, "acme")
	month.store.during = func(context.Context) { month.at = month.at.Add(2 * fastFlushEvery) }
	for range 3 {
		if month.refused(t) == nil {
			t.Fatal("admitted past the limit")
		}
	}
	if month.store.asked != 1 {
		t.Errorf("counted %d times, want once", month.store.asked)
	}
}

// Of a batch that is written in parts, those that have their row by now are in the
// database's count and not in this process's.
func TestARunIsNotCountedTwiceWhileItsBatchIsWritten(t *testing.T) {
	recorder := &fastRecorder{log: slog.New(slog.DiscardHandler), healthy: func(context.Context) bool { return true }}
	for _, id := range []string{"a", "b", "bad", "d"} {
		recorder.pending = append(recorder.pending, pendingRun{run: repository.FinishedRun{Record: execution.Record{ID: id, TenantID: "acme"}}})
	}
	var seen [][]string
	recorder.store = finishedRuns(func(runs []repository.FinishedRun) error {
		if len(runs) == 1 {
			var left []string
			recorder.each("acme", func(id string) { left = append(left, id) })
			seen = append(seen, left)
		}
		for _, run := range runs {
			if run.Record.ID == "bad" {
				return errors.New("its workflow is gone")
			}
		}
		return nil
	})
	if done, reached := recorder.write(context.Background(), recorder.pending); done != 4 || !reached {
		t.Fatalf("write() = %d, %v", done, reached)
	}
	want := [][]string{{"bad", "d"}, {"bad", "d"}, {"d"}}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("without a row = %v, want %v", seen, want)
	}
}

type finishedRuns func([]repository.FinishedRun) error

func (record finishedRuns) RecordFinished(_ context.Context, runs []repository.FinishedRun) error {
	return record(runs)
}

// A caller that leaves while the runs are counted does not leave the next one
// with nothing.
func TestACallerThatLeftHasTheNextOneCount(t *testing.T) {
	month := newMonthFixture(1)
	month.store.err = context.Canceled
	gone, leave := context.WithCancel(context.Background())
	leave()
	if err := month.AdmitMonth(gone, "acme"); err != nil {
		t.Fatalf("AdmitMonth() = %v", err)
	}
	month.store.err, month.store.runs["2026-12"] = nil, 1
	if month.refused(t) == nil {
		t.Fatal("admitted without counting")
	}
}

func TestATenantWithoutALimitIsNeverCounted(t *testing.T) {
	month := newMonthFixture(0)
	month.store.runs["2026-12"] = 1_000_000
	if refused := month.refused(t); refused != nil || month.store.asked != 0 {
		t.Errorf("refused = %v, counted %d times; want neither", refused, month.store.asked)
	}
	if runs, err := month.MonthlyRuns(context.Background(), "acme"); runs != nil || err != nil {
		t.Errorf("MonthlyRuns() = %+v, %v; want none", runs, err)
	}
	month.runsPerMonth = nil
	if refused := month.refused(t); refused != nil {
		t.Errorf("refused = %v by a service without limits", refused)
	}
}

// The counts are kept apart, and those of tenants nobody asks about are let go.
func TestTheMonthsOfTenantsAreKeptApartAndForgotten(t *testing.T) {
	month := newMonthFixture(1)
	month.at = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	ctx := context.Background()
	if err := month.AdmitMonth(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	month.months.started("acme")
	if err := month.AdmitMonth(ctx, "globex"); err != nil {
		t.Errorf("another tenant's run counted: %v", err)
	}
	month.store.runs["2026-12"] = 1
	if month.AdmitMonth(ctx, "acme") == nil {
		t.Error("admitted past the limit")
	}
	month.at = month.at.Add(monthForgottenAfter + time.Second)
	_ = month.AdmitMonth(ctx, "globex")
	if len(month.months.tenants) != 1 {
		t.Errorf("%d tenants are known, want the one that asked", len(month.months.tenants))
	}
	month.months.started("nobody")
	if len(month.months.tenants) != 1 {
		t.Error("a run of a tenant without a limit was noted")
	}
}
