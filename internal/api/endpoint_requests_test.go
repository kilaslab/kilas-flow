package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The request log is a workspace's own: its stats and listing show only the
// asking workspace's requests, the listing pages by id, and the window and
// filters are checked.
func TestEndpointRequestLogAPI(t *testing.T) {
	var store *repository.GORMEndpointRequestStore
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		store = deps.EndpointRequests.(*repository.GORMEndpointRequestStore)
	}, "acme", "globex")
	acme, globex := keys["acme"], keys["globex"]

	now := time.Now().UTC()
	// Rows are listed in the order they were recorded, newest first.
	// Two days ago: in the week, not in the day.
	rows := []repository.EndpointRequest{{TenantID: "acme", Method: "POST", Pattern: "/v1/users", Status: 201, At: now.Add(-48 * time.Hour)}}
	for i := range 5 {
		rows = append(rows, repository.EndpointRequest{
			TenantID: "acme", WorkflowID: "wf1", NodeID: "trigger", Method: "GET", Pattern: "/v1/users/:id",
			Status: []int{200, 200, 404, 500, 200}[i], DurationMS: int64(10 * (i + 1)), KeyPrefix: "abcd1234",
			ExecutionID: fmt.Sprintf("exec-%d", i), WorkflowVersionID: "v1", At: now.Add(time.Duration(i-10) * time.Minute),
		})
	}
	rows = append(rows, repository.EndpointRequest{TenantID: "globex", Method: "GET", Pattern: "/v1/secret", Status: 200, At: now})
	if err := store.RecordEndpointRequests(context.Background(), rows); err != nil {
		t.Fatalf("seed: %v", err)
	}

	decode := func(recorder interface{ Bytes() []byte }) map[string]any {
		t.Helper()
		var body map[string]any
		if err := json.Unmarshal(recorder.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return body
	}

	recorder := server.call(t, http.MethodGet, "/api/v1/endpoints/stats", acme, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("stats answered %d (%s)", recorder.Code, recorder.Body)
	}
	stats := decode(recorder.Body)
	items, _ := stats["items"].([]any)
	if stats["window"] != "24h" || len(items) != 1 {
		t.Fatalf("stats = %v, want the default day with one route", stats)
	}
	route, _ := items[0].(map[string]any)
	if route["pattern"] != "/v1/users/:id" || route["requests"] != float64(5) || route["clientErrors"] != float64(1) ||
		route["serverErrors"] != float64(1) || route["p50Ms"] != float64(30) || route["p95Ms"] != float64(50) {
		t.Errorf("route = %v", route)
	}
	week := decode(server.call(t, http.MethodGet, "/api/v1/endpoints/stats?window=7d", acme, nil).Body)
	if items, _ := week["items"].([]any); len(items) != 2 {
		t.Errorf("the week = %v, want both routes", week)
	}
	if recorder := server.call(t, http.MethodGet, "/api/v1/endpoints/stats?window=30d", acme, nil); recorder.Code != http.StatusUnprocessableEntity {
		t.Errorf("a window of 30d answered %d, want 422", recorder.Code)
	}

	other := decode(server.call(t, http.MethodGet, "/api/v1/endpoints/stats?window=7d", globex, nil).Body)
	if items, _ := other["items"].([]any); len(items) != 1 || items[0].(map[string]any)["pattern"] != "/v1/secret" {
		t.Errorf("globex's stats = %v, want only its own route", other)
	}

	// Pages of two: 2, 2, 2, then the last.
	var seen []string
	path := "/api/v1/endpoints/requests?limit=2"
	for page := 0; page < 5; page++ {
		recorder := server.call(t, http.MethodGet, path, acme, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("list answered %d (%s)", recorder.Code, recorder.Body)
		}
		body := decode(recorder.Body)
		for _, item := range body["items"].([]any) {
			row := item.(map[string]any)
			if row["pattern"] == "/v1/secret" {
				t.Fatal("acme's list shows globex's request")
			}
			seen = append(seen, fmt.Sprint(row["status"]))
		}
		next, ok := body["next"].(string)
		if !ok {
			break
		}
		path = fmt.Sprintf("/api/v1/endpoints/requests?limit=2&before=%s", next)
	}
	if got := fmt.Sprint(seen); got != "[200 500 404 200 200 201]" {
		t.Errorf("paged statuses = %s, want newest first, each once", got)
	}

	errors := decode(server.call(t, http.MethodGet, "/api/v1/endpoints/requests?outcome=serverError", acme, nil).Body)
	if items := errors["items"].([]any); len(items) != 1 || items[0].(map[string]any)["executionId"] != "exec-3" || errors["next"] != nil {
		t.Errorf("server errors = %v", errors)
	}
	for _, refused := range []string{"?outcome=teapot", "?limit=0", "?limit=101", "?before=-1", "?before=5", "?before=0-5", "?before=5-x"} {
		if recorder := server.call(t, http.MethodGet, "/api/v1/endpoints/requests"+refused, acme, nil); recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s answered %d, want 422", refused, recorder.Code)
		}
	}
}

// An instance without the log answers 503, not an empty list that reads as
// "no traffic".
func TestEndpointRequestLogAPIWithoutAStore(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) { deps.EndpointRequests = nil }, "acme")
	for _, path := range []string{"/api/v1/endpoints/stats", "/api/v1/endpoints/requests"} {
		if recorder := server.call(t, http.MethodGet, path, keys["acme"], nil); recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s answered %d, want 503", path, recorder.Code)
		}
	}
}

// Requests that could not be logged are told of: in the figures as a number,
// and in the list at the place they are missing from, each on one page, to the
// workspace they are missing for and nobody else.
func TestEndpointRequestLogSaysWhatIsMissing(t *testing.T) {
	var store *repository.GORMEndpointRequestStore
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		store = deps.EndpointRequests.(*repository.GORMEndpointRequestStore)
	}, "acme", "globex")
	base := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	var rows []repository.EndpointRequest
	for _, minute := range []int{10, 20, 30, 40} {
		rows = append(rows, repository.EndpointRequest{TenantID: "acme", Method: "GET", Pattern: "/v1/a", Status: 200, At: at(minute).Add(30 * time.Second)})
	}
	if err := store.RecordEndpointRequests(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	var gaps []repository.EndpointRequestGap
	for minute, count := range map[int]int64{5: 1, 20: 10, 25: 100, 26: 200, 30: 1000, 45: 5000} {
		gaps = append(gaps, repository.EndpointRequestGap{TenantID: "acme", At: at(minute), Requests: count})
	}
	if err := store.RecordEndpointRequestGaps(context.Background(), gaps); err != nil {
		t.Fatal(err)
	}

	type page struct {
		Missing *int64  `json:"missing"`
		Next    *string `json:"next"`
		Items   []struct {
			At time.Time `json:"at"`
		} `json:"items"`
		Gaps []struct {
			From, To time.Time
			Requests int64
		} `json:"gaps"`
	}
	read := func(path, key string) (body page) {
		t.Helper()
		recorder := server.call(t, http.MethodGet, "/api/v1/endpoints"+path, key, nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s answered %d (%s)", path, recorder.Code, recorder.Body)
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	said := func(body page) string {
		out := []string{}
		for _, gap := range body.Gaps {
			out = append(out, fmt.Sprintf("%v-%v:%d", gap.From.Sub(base).Minutes(), gap.To.Sub(base).Minutes(), gap.Requests))
		}
		return fmt.Sprint(out)
	}

	if missing := read("/stats", keys["acme"]).Missing; missing == nil || *missing != 6311 {
		t.Errorf("missing = %v, want 6311", missing)
	}
	if missing := read("/stats", keys["globex"]).Missing; missing == nil || *missing != 0 {
		t.Errorf("another workspace's missing = %v, want 0", missing)
	}
	if got := read("/requests", keys["globex"]); len(got.Gaps) != 0 || got.Gaps == nil {
		t.Errorf("another workspace's gaps = %+v, want an empty list", got.Gaps)
	}
	// One page: a gap for each place, minutes with no request between them as one.
	if got := said(read("/requests", keys["acme"])); got != "[45-46:5000 25-31:1300 20-21:10 5-6:1]" {
		t.Errorf("gaps = %s", got)
	}
	// Pages of one cover the same, each gap once.
	path, pages := "/requests?limit=1", []string{}
	for {
		body := read(path, keys["acme"])
		pages = append(pages, said(body))
		if body.Next == nil {
			break
		}
		path = "/requests?limit=1&before=" + *body.Next
	}
	if got := fmt.Sprint(pages); got != "[[45-46:5000] [] [25-31:1300] [20-21:10 5-6:1]]" {
		t.Errorf("gaps by page = %s", got)
	}
	// With nothing to list the gaps are still told of.
	if got := said(read("/requests?outcome=serverError", keys["acme"])); got != "[5-46:6311]" {
		t.Errorf("gaps of an empty list = %s", got)
	}
}

// The list goes by the order of the answers, so a request that took long stands
// above some that arrived after it. A gap between them is still on one page,
// wherever the pages are cut, also when the requests below are gone by then.
func TestEndpointRequestGapsAreOnOnePageBesideASlowRequest(t *testing.T) {
	var store *repository.GORMEndpointRequestStore
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		store = deps.EndpointRequests.(*repository.GORMEndpointRequestStore)
	}, "acme")
	base := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	var rows []repository.EndpointRequest
	// In the order they were answered: the one of minute 10 took ten more.
	for _, minute := range []int{8, 20, 10, 30} {
		rows = append(rows, repository.EndpointRequest{TenantID: "acme", Method: "GET", Pattern: "/v1/a", Status: 200, At: at(minute).Add(30 * time.Second)})
	}
	if err := store.RecordEndpointRequests(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	var gaps []repository.EndpointRequestGap
	for _, minute := range []int{5, 9, 15, 25, 35} {
		gaps = append(gaps, repository.EndpointRequestGap{TenantID: "acme", At: at(minute), Requests: 1})
	}
	if err := store.RecordEndpointRequestGaps(context.Background(), gaps); err != nil {
		t.Fatal(err)
	}
	type page struct {
		Next  *string
		Items []struct{ At time.Time }
		Gaps  []struct {
			From     time.Time
			Requests int64
		}
	}
	read := func(query string) (body page) {
		t.Helper()
		recorder := server.call(t, http.MethodGet, "/api/v1/endpoints/requests"+query, keys["acme"], nil)
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK {
			t.Fatalf("%s answered %d (%s)", query, recorder.Code, recorder.Body)
		}
		return body
	}
	for limit := 1; limit <= 5; limit++ {
		var told, items int64
		seen := map[time.Time]bool{}
		for query := fmt.Sprintf("?limit=%d", limit); ; {
			body := read(query)
			items += int64(len(body.Items))
			for _, gap := range body.Gaps {
				if told += gap.Requests; seen[gap.From] {
					t.Errorf("with pages of %d the gap from %v is on two of them", limit, gap.From.Sub(base))
				}
				seen[gap.From] = true
			}
			if body.Next == nil {
				break
			}
			query = fmt.Sprintf("?limit=%d&before=%s", limit, *body.Next)
		}
		if told != 5 || items != 4 {
			t.Errorf("pages of %d told of %d missing requests beside %d, want 5 and 4", limit, told, items)
		}
	}

	next := *read("?limit=2").Next
	if _, err := store.PruneEndpointRequests(context.Background(), at(28), 100); err != nil {
		t.Fatal(err)
	}
	if body := read("?limit=2&before=" + next); len(body.Items) != 0 || len(body.Gaps) != 0 {
		t.Errorf("a page past what is kept = %+v, want nothing", body)
	}
}
