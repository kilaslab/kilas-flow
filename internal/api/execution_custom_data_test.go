package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// runFor creates a workflow under key, queues one manual run of it, and
// returns the workflow and execution identifiers.
func runFor(t *testing.T, server *authenticatedAPI, key, name string) (string, string) {
	t.Helper()
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key,
		workflowDraft(crmWorkflow(name, sharedPingType)), http.StatusCreated)
	workflowID, _ := created["id"].(string)
	queued := server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", key, map[string]any{}, http.StatusAccepted)
	executionID, _ := queued["id"].(string)
	if workflowID == "" || executionID == "" {
		t.Fatalf("workflow %q, execution %q", workflowID, executionID)
	}
	return workflowID, executionID
}

func listedIDs(t *testing.T, body []byte) []string {
	t.Helper()
	var page struct {
		Items []struct {
			ID         string            `json:"id"`
			CustomData map[string]string `json:"customData"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	ids := []string{}
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	sort.Strings(ids)
	return ids
}

func sortedIDs(ids ...string) string {
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// The executions API returns what an Execution Data node saved, filters by it
// with repeatable customData=key=value or customData=key conditions, refuses a
// condition that could never match, and never shows another tenant's runs —
// to a key or to an embed session bound to one workflow.
func TestExecutionsAreFilteredByCustomData(t *testing.T) {
	server, keys := newVisibilityAPI(t)
	ctx := context.Background()
	acme, globex := repository.TenantScope{ID: "acme"}, repository.TenantScope{ID: "globex"}

	orders, first := runFor(t, server, keys["acme"], "Orders")
	_, second := runFor(t, server, keys["acme"], "Refunds")
	_, untagged := runFor(t, server, keys["acme"], "Quiet")
	_, foreign := runFor(t, server, keys["globex"], "Their orders")
	for _, tag := range []struct {
		tenant repository.TenantScope
		id     string
		data   map[string]string
	}{
		{acme, first, map[string]string{"orderId": "A-1", "customer": "c42"}},
		{acme, second, map[string]string{"orderId": "A-2", "customer": "c42"}},
		{globex, foreign, map[string]string{"orderId": "A-1", "customer": "c42"}},
	} {
		if _, err := server.executions.MergeCustomData(ctx, tag.tenant, tag.id, tag.data); err != nil {
			t.Fatalf("MergeCustomData(%s) error = %v", tag.id, err)
		}
	}

	read := server.callJSON(t, http.MethodGet, "/api/v1/executions/"+first, keys["acme"], nil, http.StatusOK)
	if data, _ := read["customData"].(map[string]any); data["orderId"] != "A-1" || data["customer"] != "c42" {
		t.Errorf("GET execution customData = %v, want the saved pairs", read["customData"])
	}
	plain := server.callJSON(t, http.MethodGet, "/api/v1/executions/"+untagged, keys["acme"], nil, http.StatusOK)
	if _, present := plain["customData"]; present {
		t.Errorf("an untagged execution carries customData %v, want it absent", plain["customData"])
	}

	for _, test := range []struct {
		query string
		want  string
	}{
		{"?customData=orderId=A-1", sortedIDs(first)},
		{"?customData=customer", sortedIDs(first, second)},
		{"?customData=customer=c42&customData=orderId=A-2", sortedIDs(second)},
		{"?customData=orderId=a-1", ""},
		{"?customData=" + url.QueryEscape("orderId=' OR 1=1 --"), ""},
		// What the framework would lose still filters.
		{"?customData=customer=c42&customData=orderId=A;2", ""},
		{"?customData=", sortedIDs(first, second, untagged)},
		{"", sortedIDs(first, second, untagged)},
	} {
		recorder := server.call(t, http.MethodGet, "/api/v1/executions"+test.query, keys["acme"], nil)
		if recorder.Code != http.StatusOK {
			t.Errorf("GET %s = %d (%s), want 200", test.query, recorder.Code, recorder.Body)
			continue
		}
		if got := strings.Join(listedIDs(t, recorder.Body.Bytes()), ","); got != test.want {
			t.Errorf("GET %s = [%s], want [%s]", test.query, got, test.want)
		}
	}
	listed := server.callJSON(t, http.MethodGet, "/api/v1/executions?customData=orderId=A-1", keys["acme"], nil, http.StatusOK)
	if items, _ := listed["items"].([]any); len(items) == 1 {
		if data, _ := items[0].(map[string]any)["customData"].(map[string]any); data["customer"] != "c42" {
			t.Errorf("listed customData = %v, want the saved pairs on the summary", data)
		}
	}

	// Conditions that could never match are refused, located on the query.
	for _, query := range []string{
		"?customData=" + url.QueryEscape("order id=1"),
		"?customData==A-1",
		"?customData=&customData=customer",
		"?customData=" + strings.Repeat("k", 51),
		"?customData=note=" + strings.Repeat("v", 256),
	} {
		recorder := server.call(t, http.MethodGet, "/api/v1/executions"+query, keys["acme"], nil)
		if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "query.customData[0]") {
			t.Errorf("GET %s = %d (%s), want 422 located at query.customData[0]", query[:min(len(query), 40)], recorder.Code, recorder.Body)
		}
	}
	for _, query := range []string{
		"?" + strings.TrimSuffix(strings.Repeat("customData=k&", 11), "&"),
		"?" + strings.TrimSuffix(strings.Repeat("customData=k=;&", 11), "&"),
		"?customData=customer&customData=orderId=%zz",
	} {
		recorder := server.call(t, http.MethodGet, "/api/v1/executions"+query, keys["acme"], nil)
		if recorder.Code != http.StatusUnprocessableEntity || strings.Count(recorder.Body.String(), `"query.customData"`) != 1 {
			t.Errorf("GET %s = %d (%s), want 422 with one problem at query.customData", query, recorder.Code, recorder.Body)
		}
	}

	// Another tenant's key sees only its own run, however the filter reads.
	recorder := server.call(t, http.MethodGet, "/api/v1/executions?customData=orderId=A-1", keys["globex"], nil)
	if got := strings.Join(listedIDs(t, recorder.Body.Bytes()), ","); got != foreign {
		t.Errorf("globex filter = [%s], want only its own run %s", got, foreign)
	}

	// An embed session bound to one workflow filters within that workflow.
	token := mintEmbedSessionForActor(t, server, keys["acme"], orders, nil, "workflow:read")
	bound := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/executions?workflowId="+orders+"&customData=customer=c42", nil)
	if bound.Code != http.StatusOK {
		t.Fatalf("bound session filter = %d (%s), want 200", bound.Code, bound.Body)
	}
	if got := strings.Join(listedIDs(t, bound.Body.Bytes()), ","); got != first {
		t.Errorf("bound session filter = [%s], want only %s from its own workflow", got, first)
	}
	if unbound := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/executions?customData=customer=c42", nil); unbound.Code == http.StatusOK {
		t.Errorf("bound session without workflowId = 200 (%s), want a refusal", unbound.Body)
	}
}

// A caller that waits for a run asks again and again, and one with little room
// wants its steps: neither needs the data.
func TestAnExecutionIsReadWithoutItsData(t *testing.T) {
	server, keys := newVisibilityAPI(t)
	ctx, acme := context.Background(), repository.TenantScope{ID: "acme"}
	_, id := runFor(t, server, keys["acme"], "Orders")
	now := time.Now()
	record, _, claimed, err := server.executions.ClaimNext(ctx, "worker", now.Add(time.Minute))
	if err != nil || !claimed || record.ID != id {
		t.Fatalf("claimed %q (%v, %v), want %q", record.ID, claimed, err, id)
	}
	record.Status, record.FinishedAt = execution.StatusFailed, &now
	record.Output, record.Error = json.RawMessage(`{"big":"run output"}`), json.RawMessage(`{"message":"the run failed"}`)
	if _, err := server.executions.CreateNodeRuns(ctx, acme, []execution.NodeRun{{
		ExecutionID: id, NodeID: "ping", Sequence: 1, Attempt: 1, Status: execution.StatusFailed, StartedAt: now, FinishedAt: &now, LeaseOwner: record.LeaseOwner,
		Input: json.RawMessage(`{"big":"step input"}`), Output: json.RawMessage(`{"big":"step output"}`),
		Error: json.RawMessage(`{"message":"the step failed"}`), Console: json.RawMessage(`[{"text":"console"}]`),
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.executions.UpdateRuntime(ctx, acme, record); err != nil {
		t.Fatal(err)
	}

	path := "/api/v1/executions/" + id
	data := []string{"run output", "step input", "step output", "console"}
	whole := server.call(t, http.MethodGet, path, keys["acme"], nil).Body.String()
	outline := server.call(t, http.MethodGet, path+"?data=false", keys["acme"], nil).Body.String()
	for _, part := range data {
		if !strings.Contains(whole, part) {
			t.Errorf("the run lacks %q: %s", part, whole)
		}
		if strings.Contains(outline, part) {
			t.Errorf("without its data the run still has %q", part)
		}
	}
	for _, part := range []string{`"failed"`, `"ping"`, "the run failed", "the step failed"} {
		if !strings.Contains(outline, part) {
			t.Errorf("without its data the run lacks %q: %s", part, outline)
		}
	}
	if got := server.call(t, http.MethodGet, path+"?data=false", keys["globex"], nil); got.Code != http.StatusNotFound {
		t.Errorf("another tenant = %d, want 404", got.Code)
	}
}
