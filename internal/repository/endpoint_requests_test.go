package repository_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func newEndpointRequestStore(t *testing.T, db *database.DB, tenants ...string) *repository.GORMEndpointRequestStore {
	t.Helper()
	t.Cleanup(func() {
		for _, tenant := range tenants {
			db.DB.Exec("DELETE FROM endpoint_requests WHERE tenant_id = ?", tenant)
			db.DB.Exec("DELETE FROM endpoint_request_gaps WHERE tenant_id = ?", tenant)
		}
	})
	return repository.NewEndpointRequestStore(db.DB)
}

func endpointCall(tenant, method, pattern string, status int, ms int64, at time.Time) repository.EndpointRequest {
	return repository.EndpointRequest{
		TenantID: tenant, WorkflowID: "wf-" + pattern, NodeID: "trigger", Method: method, Pattern: pattern,
		Status: status, DurationMS: ms, At: at,
	}
}

// Stats count each route's outcomes in the window, in the asking tenant only,
// with nearest-rank percentiles and the route's last call.
func TestEndpointRequestStatsCountEachRouteInItsTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme, globex := repository.TenantScope{ID: "drv-epr1-acme"}, repository.TenantScope{ID: "drv-epr1-globex"}
		store := newEndpointRequestStore(t, db, acme.ID, globex.ID)
		now := time.Now().UTC().Truncate(time.Second)

		var calls []repository.EndpointRequest
		// GET /v1/users: durations 1..20 ms, two 404s and one 500.
		for i := int64(1); i <= 20; i++ {
			status := 200
			switch i {
			case 3, 4:
				status = 404
			case 5:
				status = 500
			}
			calls = append(calls, endpointCall(acme.ID, "GET", "/v1/users", status, i, now.Add(time.Duration(i-30)*time.Minute)))
		}
		calls = append(calls,
			endpointCall(acme.ID, "POST", "/v1/users", 201, 7, now.Add(-5*time.Minute)),
			// Outside the window.
			endpointCall(acme.ID, "DELETE", "/v1/users/:id", 204, 1, now.Add(-3*time.Hour)),
			// Another tenant's traffic on the same route.
			endpointCall(globex.ID, "GET", "/v1/users", 500, 999, now.Add(-time.Minute)),
		)
		if err := store.RecordEndpointRequests(ctx, calls); err != nil {
			t.Fatalf("RecordEndpointRequests() error = %v", err)
		}

		summary, err := store.EndpointRequestStats(ctx, acme, now.Add(-time.Hour), false)
		if err != nil {
			t.Fatalf("EndpointRequestStats() error = %v", err)
		}
		if summary.Sampled || len(summary.Items) != 2 {
			t.Fatalf("summary = %+v, want two routes, not sampled", summary)
		}
		get, post := summary.Items[0], summary.Items[1]
		if get.Method != "GET" || get.Requests != 20 || get.ClientErrors != 2 || get.ServerErrors != 1 ||
			get.P50MS != 10 || get.P95MS != 19 || get.WorkflowID != "wf-/v1/users" || !get.LastAt.Equal(now.Add(-10*time.Minute)) {
			t.Errorf("GET /v1/users = %+v", get)
		}
		if post.Method != "POST" || post.Requests != 1 || post.P50MS != 7 || post.P95MS != 7 || post.ClientErrors != 0 {
			t.Errorf("POST /v1/users = %+v", post)
		}

		other, err := store.EndpointRequestStats(ctx, globex, now.Add(-time.Hour), false)
		if err != nil || len(other.Items) != 1 || other.Items[0].Requests != 1 || other.Items[0].ServerErrors != 1 {
			t.Errorf("the other tenant's stats = %+v, %v; want only its own call", other, err)
		}
		empty, err := store.EndpointRequestStats(ctx, repository.TenantScope{ID: "drv-epr1-nobody"}, now.Add(-time.Hour), false)
		if err != nil || empty.Items == nil || len(empty.Items) != 0 {
			t.Errorf("an empty tenant = %+v, %v; want an empty list", empty, err)
		}
		if _, err := store.EndpointRequestStats(ctx, repository.TenantScope{}, now, false); err == nil {
			t.Error("stats without a tenant did not fail")
		}
	})
}

// The list is newest first, filters by route and outcome, pages by id and
// never shows another tenant's rows.
func TestEndpointRequestsListFiltersAndPages(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme, globex := repository.TenantScope{ID: "drv-epr2-acme"}, repository.TenantScope{ID: "drv-epr2-globex"}
		store := newEndpointRequestStore(t, db, acme.ID, globex.ID)
		now := time.Now().UTC()
		statuses := []int{200, 201, 400, 401, 429, 500, 502, 499}
		var calls []repository.EndpointRequest
		for i, status := range statuses {
			calls = append(calls, endpointCall(acme.ID, "GET", "/v1/a", status, int64(i), now.Add(time.Duration(i)*time.Second)))
		}
		calls = append(calls,
			endpointCall(acme.ID, "POST", "/v1/a", 200, 1, now),
			endpointCall(globex.ID, "GET", "/v1/a", 200, 1, now),
		)
		if err := store.RecordEndpointRequests(ctx, calls); err != nil {
			t.Fatalf("RecordEndpointRequests() error = %v", err)
		}

		statusesOf := func(filter repository.EndpointRequestFilter) []int {
			t.Helper()
			rows, err := store.EndpointRequests(ctx, acme, filter)
			if err != nil {
				t.Fatalf("EndpointRequests(%+v) error = %v", filter, err)
			}
			out := []int{}
			for _, row := range rows {
				if row.TenantID != acme.ID {
					t.Fatalf("listed another tenant's row %+v", row)
				}
				out = append(out, row.Status)
			}
			return out
		}
		get := repository.EndpointRequestFilter{Method: "GET", Pattern: "/v1/a"}
		if got := fmt.Sprint(statusesOf(get)); got != "[499 502 500 429 401 400 201 200]" {
			t.Errorf("newest first = %s", got)
		}
		for outcome, want := range map[repository.EndpointRequestOutcome]string{
			repository.EndpointOutcomeSuccess:     "[201 200]",
			repository.EndpointOutcomeClientError: "[499 429 401 400]",
			repository.EndpointOutcomeServerError: "[502 500]",
		} {
			filter := get
			filter.Outcome = outcome
			if got := fmt.Sprint(statusesOf(filter)); got != want {
				t.Errorf("outcome %s = %s, want %s", outcome, got, want)
			}
		}
		if got := len(statusesOf(repository.EndpointRequestFilter{})); got != 9 {
			t.Errorf("every route = %d rows, want 9", got)
		}
		if _, err := store.EndpointRequests(ctx, acme, repository.EndpointRequestFilter{Outcome: "teapot"}); err == nil {
			t.Error("an unknown outcome was accepted")
		}

		// Pages of three, following the last id, cover every row once.
		var seen []string
		filter := get
		filter.Limit = 3
		for page := 0; page < 5; page++ {
			rows, err := store.EndpointRequests(ctx, acme, filter)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				seen = append(seen, fmt.Sprint(row.Status))
			}
			if len(rows) < 3 {
				break
			}
			filter.Before = rows[len(rows)-1].ID
		}
		if got := strings.Join(seen, " "); got != "499 502 500 429 401 400 201 200" {
			t.Errorf("paged = %s", got)
		}
	})
}

// Long values are clipped to their columns rather than failing the batch, and
// a negative duration is stored as zero.
func TestEndpointRequestsKeepAnOddRow(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-epr3-acme"}
		store := newEndpointRequestStore(t, db, acme.ID)
		long := "/v1/" + strings.Repeat("é", 400)
		call := endpointCall(acme.ID, "GET", long, 200, -5, time.Now())
		call.KeyPrefix = strings.Repeat("k", 80)
		call.NodeID = strings.Repeat("n", 90)
		call.Method = strings.Repeat("M", 40)
		if err := store.RecordEndpointRequests(ctx, []repository.EndpointRequest{call}); err != nil {
			t.Fatalf("RecordEndpointRequests() error = %v", err)
		}
		rows, err := store.EndpointRequests(ctx, acme, repository.EndpointRequestFilter{})
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows = %+v, %v", rows, err)
		}
		if n := len([]rune(rows[0].Pattern)); n != 255 || len(rows[0].KeyPrefix) != 32 || rows[0].DurationMS != 0 ||
			len([]rune(rows[0].WorkflowID)) != 64 || len(rows[0].NodeID) != 64 || len(rows[0].Method) != 16 {
			t.Errorf("stored pattern %d runes, key %d, node %d, method %d, duration %d",
				n, len(rows[0].KeyPrefix), len(rows[0].NodeID), len(rows[0].Method), rows[0].DurationMS)
		}
	})
}

// Prune deletes only rows older than the cutoff, across batches.
func TestEndpointRequestsArePrunedPastTheCutoff(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-epr4-acme"}
		store := newEndpointRequestStore(t, db, acme.ID)
		// Far in the past, so no other test's rows are older than the cutoff.
		old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
		var calls []repository.EndpointRequest
		for i := range 7 {
			calls = append(calls, endpointCall(acme.ID, "GET", "/v1/old", 200, 1, old.Add(time.Duration(i)*time.Minute)))
		}
		calls = append(calls, endpointCall(acme.ID, "GET", "/v1/new", 200, 1, old.Add(time.Hour)))
		if err := store.RecordEndpointRequests(ctx, calls); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordEndpointRequestGaps(ctx, []repository.EndpointRequestGap{
			{TenantID: acme.ID, At: old, Requests: 1}, {TenantID: acme.ID, At: old.Add(time.Hour), Requests: 2},
		}); err != nil {
			t.Fatal(err)
		}
		deleted, err := store.PruneEndpointRequests(ctx, old.Add(30*time.Minute), 3)
		if err != nil || deleted != 7 {
			t.Fatalf("PruneEndpointRequests() = %d, %v; want 7", deleted, err)
		}
		rows, err := store.EndpointRequests(ctx, acme, repository.EndpointRequestFilter{})
		if err != nil || len(rows) != 1 || rows[0].Pattern != "/v1/new" {
			t.Errorf("left = %+v, %v; want only the newer row", rows, err)
		}
		if gaps, err := store.EndpointRequestGaps(ctx, acme, repository.EndpointRequestSpan{}); err != nil || len(gaps) != 1 || gaps[0].Requests != 2 {
			t.Errorf("gaps left = %+v, %v; want only the newer one", gaps, err)
		}
	})
}

// A batch larger than one statement is stored whole or not at all, and a row in
// it is found again by what it holds.
func TestEndpointRequestsAreStoredTogetherAndFoundAgain(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-epr5-acme"}
		store := newEndpointRequestStore(t, db, acme.ID)
		// A write on SQLite keeps every other one waiting, 30 milliseconds for
		// this many rows.
		if most := store.EndpointRequestsPerWrite(); most <= 0 || db.DB.Name() == "sqlite" && most > 1000 {
			t.Errorf("EndpointRequestsPerWrite() = %d", most)
		}
		// More digits than PostgreSQL keeps.
		at := time.Date(2026, 12, 23, 10, 0, 0, 123456789, time.UTC)
		calls := make([]repository.EndpointRequest, 450)
		for i := range calls {
			calls[i] = endpointCall(acme.ID, "GET", "/v1/a", 200, int64(i), at)
			calls[i].ExecutionID = fmt.Sprint("exec-", i)
		}
		count := func() (rows int64) {
			t.Helper()
			if err := db.DB.Raw("SELECT COUNT(*) FROM endpoint_requests WHERE tenant_id = ?", acme.ID).Scan(&rows).Error; err != nil {
				t.Fatal(err)
			}
			return rows
		}
		// The last row is refused, by a rule only this test has.
		refuse := []string{"CREATE TRIGGER drv_epr5 BEFORE INSERT ON endpoint_requests WHEN NEW.execution_id = 'exec-449' AND NEW.tenant_id = 'drv-epr5-acme' BEGIN SELECT RAISE(ABORT, 'refused'); END"}
		accept := []string{"DROP TRIGGER drv_epr5"}
		if db.DB.Name() == "postgres" {
			refuse = []string{"ALTER TABLE endpoint_requests ADD CONSTRAINT drv_epr5 CHECK (execution_id <> 'exec-449' OR tenant_id <> 'drv-epr5-acme') NOT VALID"}
			accept = []string{"ALTER TABLE endpoint_requests DROP CONSTRAINT IF EXISTS drv_epr5"}
		}
		run := func(statements []string) {
			t.Helper()
			for _, statement := range statements {
				if err := db.DB.Exec(statement).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		run(refuse)
		err := store.RecordEndpointRequests(ctx, calls)
		run(accept)
		if err == nil || !database.RowRefused(err) || count() != 0 {
			t.Fatalf("a batch with a refused row: %v, with %d rows stored; want it refused whole", err, count())
		}

		if err := store.RecordEndpointRequests(ctx, calls); err != nil || count() != 450 {
			t.Fatalf("RecordEndpointRequests() = %v with %d rows", err, count())
		}
		if db.DB.Name() == "postgres" {
			// As after a write whose answer was lost.
			more := append(calls[:len(calls):len(calls)], endpointCall(acme.ID, "GET", "/v1/a", 200, 1, at))
			if err := store.RecordEndpointRequests(ctx, more); err != nil || count() != 451 {
				t.Errorf("the same requests and a new one = %v with %d rows, want 451", err, count())
			}
		}
	})
}

// PostgreSQL may go on with a statement whose caller stopped waiting, when the
// network kept back the word that it did. The requests are given again
// meanwhile, and are stored once.
func TestAnEndpointRequestStoredLateIsStoredOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		if db.DB.Name() != "postgres" {
			t.Skip("SQLite is in this process and stores nothing late")
		}
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-epr7-acme"}
		store := newEndpointRequestStore(t, db, acme.ID)
		calls := make([]repository.EndpointRequest, 300)
		for i := range calls {
			calls[i] = endpointCall(acme.ID, "GET", "/v1/a", 200, int64(i), time.Now())
		}

		locked := db.DB.Begin()
		defer locked.Rollback()
		if err := locked.Exec("LOCK TABLE endpoint_requests IN EXCLUSIVE MODE").Error; err != nil {
			t.Fatal(err)
		}
		limited, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		if err := store.RecordEndpointRequests(limited, calls); err == nil {
			t.Fatal("the write ended while the table was locked")
		}
		// The statement that was given up on, still in the database, and the
		// next one.
		both := make(chan error, 2)
		for range 2 {
			rows := slices.Clone(calls)
			go func() { both <- store.RecordEndpointRequests(ctx, rows) }()
		}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			var waiting int
			err := db.DB.Raw("SELECT COUNT(*) FROM pg_locks WHERE NOT granted AND relation = 'endpoint_requests'::regclass").Scan(&waiting).Error
			if err != nil {
				t.Fatal(err)
			}
			if waiting == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d statements wait for the table, want both", waiting)
			}
		}
		locked.Rollback()
		for range 2 {
			if err := <-both; err != nil {
				t.Errorf("RecordEndpointRequests() error = %v", err)
			}
		}
		var rows int64
		if err := db.DB.Raw("SELECT COUNT(*) FROM endpoint_requests WHERE tenant_id = ?", acme.ID).Scan(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if rows != 300 {
			t.Errorf("%d rows stored, want each of the 300 once", rows)
		}
	})
}

// Counts that could not all be stored are stored none, because they are given
// again whole.
func TestEndpointRequestGapsAreCountedOnceAfterAFailure(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-epr8-acme"}
		store := newEndpointRequestStore(t, db, acme.ID)
		// More than one statement of them, the last one refused.
		midnight := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
		var gaps []repository.EndpointRequestGap
		for minute := range 300 {
			gaps = append(gaps, repository.EndpointRequestGap{TenantID: acme.ID, At: midnight.Add(time.Duration(minute) * time.Minute), Requests: 1})
		}
		refuse := "CREATE TRIGGER drv_epr8 BEFORE INSERT ON endpoint_request_gaps WHEN NEW.tenant_id = 'drv-epr8-acme' AND NEW.minute >= '2026-12-23 04:59' BEGIN SELECT RAISE(ABORT, 'refused'); END"
		accept := "DROP TRIGGER drv_epr8"
		if db.DB.Name() == "postgres" {
			refuse = "ALTER TABLE endpoint_request_gaps ADD CONSTRAINT drv_epr8 CHECK (minute < '2026-12-23 04:59Z' OR tenant_id <> 'drv-epr8-acme') NOT VALID"
			accept = "ALTER TABLE endpoint_request_gaps DROP CONSTRAINT IF EXISTS drv_epr8"
		}
		if err := db.DB.Exec(refuse).Error; err != nil {
			t.Fatal(err)
		}
		var failed []error
		for range 3 {
			failed = append(failed, store.RecordEndpointRequestGaps(ctx, gaps))
		}
		if err := db.DB.Exec(accept).Error; err != nil {
			t.Fatal(err)
		}
		for _, err := range failed {
			if err == nil {
				t.Fatal("the refused minute was taken")
			}
		}
		if err := store.RecordEndpointRequestGaps(ctx, gaps); err != nil {
			t.Fatal(err)
		}
		if summary, err := store.EndpointRequestStats(ctx, acme, midnight, false); err != nil || summary.Missing != 300 {
			t.Errorf("missing = %d, %v; want each of the 300 once", summary.Missing, err)
		}
	})
}

// What several processes left out of a minute adds up, is the tenant's own, is
// in the figures of the window and goes with the requests of its time.
func TestEndpointRequestGapsAddUpInTheirTenant(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme, globex := repository.TenantScope{ID: "drv-epr6-acme"}, repository.TenantScope{ID: "drv-epr6-globex"}
		store := newEndpointRequestStore(t, db, acme.ID, globex.ID)
		now := time.Now().UTC().Truncate(time.Minute)
		var processes sync.WaitGroup
		for range 4 {
			processes.Go(func() {
				for range 5 {
					if err := store.RecordEndpointRequestGaps(ctx, []repository.EndpointRequestGap{
						{TenantID: globex.ID, At: now, Requests: 1000},
						{TenantID: acme.ID, At: now.Add(20 * time.Second), Requests: 2},
						{TenantID: acme.ID, At: now.Add(-2 * time.Hour), Requests: 1},
					}); err != nil {
						t.Errorf("RecordEndpointRequestGaps() error = %v", err)
					}
				}
			})
		}
		processes.Wait()

		gapsOf := func(span repository.EndpointRequestSpan) string {
			t.Helper()
			gaps, err := store.EndpointRequestGaps(ctx, acme, span)
			if err != nil {
				t.Fatal(err)
			}
			said := []string{}
			for _, gap := range gaps {
				said = append(said, fmt.Sprint(gap.At.Sub(now), " ", gap.Requests))
			}
			return strings.Join(said, ", ")
		}
		for _, test := range []struct {
			span repository.EndpointRequestSpan
			want string
		}{
			{repository.EndpointRequestSpan{}, "0s 40, -2h0m0s 20"},
			{repository.EndpointRequestSpan{From: now.Add(-2 * time.Hour)}, "0s 40"},
			{repository.EndpointRequestSpan{To: now.Add(-2 * time.Hour)}, "-2h0m0s 20"},
			{repository.EndpointRequestSpan{To: now}, "0s 40, -2h0m0s 20"},
		} {
			if got := gapsOf(test.span); got != test.want {
				t.Errorf("gaps of %+v = %s, want %s", test.span, got, test.want)
			}
		}
		for window, want := range map[time.Duration]int64{time.Hour: 40, 24 * time.Hour: 60} {
			summary, err := store.EndpointRequestStats(ctx, acme, now.Add(-window), false)
			if err != nil || summary.Missing != want {
				t.Errorf("missing in %v = %d, %v; want %d", window, summary.Missing, err, want)
			}
		}
		if _, err := store.EndpointRequestGaps(ctx, repository.TenantScope{}, repository.EndpointRequestSpan{}); err == nil {
			t.Error("gaps without a tenant did not fail")
		}
	})
}
