package nodes_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The template-shaped Supabase fixture, imported, bound to a key, compiled
// and run by the real runner against the in-process PostgREST: a lead is
// stored, copied to an archive schema, looked up by a node reference, the
// hot leads are listed and each marked contacted through a string filter's
// parameter, the stale ones are deleted by any of two conditions, and what
// is left is listed by a string filter and by no filter at all.
func TestAnImportedSupabaseWorkflowRunsAgainstTheFake(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "internal", "interop", "n8n", "testdata", "n8n_supabase_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import(raw, catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	document := imported.Document
	document.ID = "wf_supabase_run"
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.SupabaseNodeType {
			document.Nodes[index].Credentials = map[string]string{nodes.SupabaseCredentialType: "supa"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	fake := newFakePostgREST(t)
	fake.table("public", "leads",
		map[string]any{"id": 1.0, "name": "Grace Hopper", "email": "grace@example.com", "status": "new", "score": 80.0, "note": "met at a conference"},
		map[string]any{"id": 2.0, "name": "Bob", "email": "bob@example.com", "status": "new", "score": 10.0, "note": nil},
		map[string]any{"id": 3.0, "name": "Old Lead", "email": "old@example.com", "status": "stale", "score": 5.0, "note": "email bounced twice"},
		map[string]any{"id": 4.0, "name": "Gone", "email": "gone@example.com", "status": "stale", "score": 1.0, "note": nil},
	)
	fake.table("archive", "leads_archive")

	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, fake.policy(t), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Credentials: pgCredentials(fake.URL, pgKey),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, run := range result.NodeRuns {
		if run.Error != nil {
			t.Errorf("node %s failed: %v", run.NodeID, run.Error)
		}
	}

	type sent struct{ method, path, query, profile string }
	var got []sent
	for _, call := range fake.received() {
		if call.Header.Get("apikey") != pgKey {
			t.Errorf("%s %s went without the key", call.Method, call.Path)
		}
		profile := call.Header.Get("Accept-Profile") + call.Header.Get("Content-Profile")
		got = append(got, sent{call.Method, call.Path, call.RawQuery, profile})
	}
	want := []sent{
		{http.MethodPost, "/rest/v1/leads", "", ""},
		{http.MethodPost, "/rest/v1/leads_archive", "", "archive"},
		{http.MethodGet, "/rest/v1/leads", "and=%28email.eq.%22ada%40example.com%22%29", ""},
		{http.MethodGet, "/rest/v1/leads", "and=%28status.eq.new%2Cscore.gte.40%2Cname.ilike.%2Aa%2A%29&limit=1000&order=id.desc", ""},
		{http.MethodGet, "/rest/v1/leads", "and=%28status.eq.new%2Cscore.gte.40%2Cname.ilike.%2Aa%2A%29&limit=1000&offset=2&order=id.desc", ""},
		{http.MethodPatch, "/rest/v1/leads", "id=eq.100", ""},
		{http.MethodPatch, "/rest/v1/leads", "id=eq.1", ""},
		{http.MethodDelete, "/rest/v1/leads", "or=%28status.eq.stale%2Cnote.plfts.bounced%29", ""},
		{http.MethodGet, "/rest/v1/leads", "status=neq.stale&select=id%2Cname%2Cstatus&limit=10", ""},
		{http.MethodGet, "/rest/v1/leads", "status=neq.stale&select=id%2Cname%2Cstatus&limit=7&offset=3", ""},
		{http.MethodGet, "/rest/v1/leads", "limit=5", ""},
		{http.MethodGet, "/rest/v1/leads", "limit=2&offset=3", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requests:\n got %v\nwant %v", got, want)
	}

	stored := fake.received()[0].Body
	if !reflect.DeepEqual(stored, map[string]any{"name": "Ada Lovelace", "email": "ada@example.com", "status": "new", "score": 42.0}) {
		t.Errorf("stored lead = %#v", stored)
	}
	if archived := fake.rows("archive", "leads_archive"); len(archived) != 1 || archived[0]["email"] != "ada@example.com" || archived[0]["score"] != nil || archived[0]["id"] == 100.0 {
		t.Errorf("archive = %v, want the lead without its id and score", archived)
	}
	byID := map[float64]map[string]any{}
	for _, row := range fake.rows("public", "leads") {
		byID[row["id"].(float64)] = row
	}
	if len(byID) != 3 || byID[3] != nil || byID[4] != nil {
		t.Errorf("leads left = %v, want the two stale ones deleted", byID)
	}
	if byID[100]["status"] != "contacted" || byID[100]["note"] != "Called by Ada Lovelace's owner" ||
		byID[1]["status"] != "contacted" || byID[1]["note"] != "Called by Grace Hopper's owner" || byID[2]["status"] != "new" {
		t.Errorf("after the update: %v", byID)
	}
}
