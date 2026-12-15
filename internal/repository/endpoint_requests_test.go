package repository_test

import (
	"context"
	"fmt"
	"strings"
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

		summary, err := store.EndpointRequestStats(ctx, acme, now.Add(-time.Hour))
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

		other, err := store.EndpointRequestStats(ctx, globex, now.Add(-time.Hour))
		if err != nil || len(other.Items) != 1 || other.Items[0].Requests != 1 || other.Items[0].ServerErrors != 1 {
			t.Errorf("the other tenant's stats = %+v, %v; want only its own call", other, err)
		}
		empty, err := store.EndpointRequestStats(ctx, repository.TenantScope{ID: "drv-epr1-nobody"}, now.Add(-time.Hour))
		if err != nil || empty.Items == nil || len(empty.Items) != 0 {
			t.Errorf("an empty tenant = %+v, %v; want an empty list", empty, err)
		}
		if _, err := store.EndpointRequestStats(ctx, repository.TenantScope{}, now); err == nil {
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
		deleted, err := store.PruneEndpointRequests(ctx, old.Add(30*time.Minute), 3)
		if err != nil || deleted != 7 {
			t.Fatalf("PruneEndpointRequests() = %d, %v; want 7", deleted, err)
		}
		rows, err := store.EndpointRequests(ctx, acme, repository.EndpointRequestFilter{})
		if err != nil || len(rows) != 1 || rows[0].Pattern != "/v1/new" {
			t.Errorf("left = %+v, %v; want only the newer row", rows, err)
		}
	})
}
