package nodes_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The template-shaped Airtable fixture, imported, bound to a token, compiled
// and run by the real runner against the fake Airtable: a 2.1 search whose
// flattened records feed an update by id and an upsert on Email, and a create
// that reads the update's nested record. The upsert continues on fail, and
// one lead's value is one Airtable refuses.
func TestAnImportedAirtableWorkflowRunsAgainstTheFake(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "internal", "interop", "n8n", "testdata", "n8n_airtable_template.json"))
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
	document.ID = "wf_airtable_run"
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.AirtableNodeType {
			document.Nodes[index].Credentials = map[string]string{nodes.AirtableCredentialType: "cred"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	fake := newFakeAirtable(t)
	contacts := fake.table()
	activity := &fakeTable{id: "tblACTIVITY000001", name: "Activity"}
	summary := &fakeTable{id: "tblSUMMARY0000001", name: "Summary"}
	fake.tables = append(fake.tables, activity, summary)
	ids := fake.add(contacts,
		map[string]any{"Name": "Ada", "Email": "ada@example.com", "Company": "Analytical", "Status": "open", "Touches": 1.0},
		map[string]any{"Name": "Bea", "Email": "bea@example.com", "Company": "BAD", "Status": "open", "Touches": 2.0},
		map[string]any{"Name": "Cy", "Email": "cy@example.com", "Company": "Cyclic", "Status": "done", "Touches": 9.0},
	)
	fake.add(summary, map[string]any{"Email": "ada@example.com", "Company": "old"})

	// The engine's own executors, with the Airtable one aimed at the fake.
	full := engine.NewRegistry()
	if err := nodes.RegisterExecutors(full, fake.policy(t), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range full.Registered() {
		executor, _ := full.Lookup(id)
		if id == nodes.AirtableExecutorID {
			executor, _ = nodes.NewAirtableExecutorAt(fake.policy(t), fake.server.URL+"/v0")
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatal(err)
		}
	}

	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Credentials: fake.credentials(),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	byName := map[string]engine.NodeRun{}
	for _, run := range result.NodeRuns {
		for _, candidate := range document.Nodes {
			if candidate.ID == run.NodeID {
				byName[candidate.Name] = run
			}
		}
	}
	for name, run := range byName {
		if name == "Sync summary" {
			// Continued past one item: recorded as a partial failure.
			if run.ErrorCode != "node.partial" {
				t.Errorf("the upsert's run is %q (%v), want a partial failure", run.ErrorCode, run.Error)
			}
			continue
		}
		if run.Error != nil {
			t.Errorf("node %s failed: %v", name, run.Error)
		}
	}

	if found := byName["Find open leads"].Output[0]; len(found) != 2 || found[0].JSON["Name"] != "Ada" {
		t.Fatalf("the search produced %#v, want the two open leads with their fields beside id", found)
	}
	for index, id := range ids[:2] {
		record := fake.find(contacts, id)
		if record.fields["Status"] != "contacted" || record.fields["Touches"] != float64(index+2) {
			t.Errorf("lead %d is %#v, want contacted with one more touch", index, record.fields)
		}
	}
	if status := fake.find(contacts, ids[2]).fields["Status"]; status != "done" {
		t.Errorf("the closed lead's status became %v", status)
	}
	if len(activity.records) != 2 || activity.records[1].fields["Note"] != "Marked contacted after 3 touches" ||
		activity.records[0].fields["Lead"] != "Ada" {
		t.Errorf("activity = %#v, want one entry per lead from the update's nested record", activity.records)
	}

	// Ada merged into her row; Bea's refused value is an error item in her
	// place, and the run went on.
	synced := byName["Sync summary"].Output[0]
	if len(synced) != 2 {
		t.Fatalf("the upsert produced %d items, want 2", len(synced))
	}
	if fields := mapOf(synced[0].JSON["fields"]); fields["Company"] != "Analytical" || fields["Name"] != "Ada" {
		t.Errorf("Ada's summary = %#v", synced[0].JSON)
	}
	failure := mapOf(synced[1].JSON["error"])
	if message, _ := failure["message"].(string); !strings.Contains(message, "422 INVALID_VALUE_FOR_COLUMN") || failure["httpCode"] != "422" {
		t.Errorf("Bea's item = %#v, want Airtable's refusal as an error item", synced[1].JSON)
	}
	if len(summary.records) != 1 || summary.records[0].fields["Company"] != "Analytical" {
		t.Errorf("summary = %#v, want Ada's row updated and nothing for Bea", summary.records)
	}
	for _, call := range fake.received() {
		if call.Body["performUpsert"] != nil {
			if records := call.records(); len(records) > 0 {
				if _, sent := fieldsOf(records[0])["createdTime"]; sent {
					t.Errorf("the upsert sent an ignored field: %#v", records[0])
				}
				if _, sent := fieldsOf(records[0])["id"]; sent {
					t.Errorf("the upsert sent the record id as a field: %#v", records[0])
				}
			}
		}
	}
}
