package nodes_test

import (
	"context"
	"fmt"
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

// runSheetsV1 imports a workflow of version 1 Google Sheets steps, each fed by
// the Manual trigger, and runs it against the fake with one input item. The
// steps are hand-written in the version 1 shape, not taken from a template.
func runSheetsV1(t *testing.T, fake *fakeSheets, input map[string]any, steps map[string]string) map[string]engine.NodeRun {
	t.Helper()
	nodesJSON := []string{`{"id":"m","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}`}
	targets := []string{}
	index := 0
	for name, parameters := range steps {
		index++
		nodesJSON = append(nodesJSON, fmt.Sprintf(
			`{"id":"s%d","name":%q,"type":"n8n-nodes-base.googleSheets","typeVersion":1,"position":[220,%d],"parameters":%s}`,
			index, name, index*100, parameters))
		targets = append(targets, fmt.Sprintf(`{"node":%q,"type":"main","index":0}`, name))
	}
	raw := fmt.Sprintf(`{"name":"Version 1","nodes":[%s],"connections":{"Manual":{"main":[[%s]]}}}`,
		strings.Join(nodesJSON, ","), strings.Join(targets, ","))

	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import([]byte(raw), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range imported.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Fatalf("blocking issue on %q: %s", issue.NodeName, issue.Reason)
		}
	}
	document := imported.Document
	document.ID = "wf_sheets_v1"
	for index := range document.Nodes {
		if document.Nodes[index].Type == nodes.GoogleSheetsNodeType {
			document.Nodes[index].Credentials = map[string]string{nodes.GoogleSheetsCredentialType: "cred"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, sheetsPolicy(t, fake.endpoint()), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input:       workflow.Item{JSON: input},
		Credentials: googleCreds{typ: nodes.GoogleSheetsCredentialType, host: httptestHost(fake.server.URL)},
	})
	if err != nil {
		t.Fatalf("Run() error = %v\ncalls:\n%s", err, fake.callLog())
	}
	byName := map[string]engine.NodeRun{}
	for _, run := range result.NodeRuns {
		for _, candidate := range document.Nodes {
			if candidate.ID == run.NodeID {
				byName[candidate.Name] = run
			}
		}
	}
	for name := range steps {
		run, found := byName[name]
		if !found || run.Error != nil || run.Skipped {
			t.Fatalf("step %s did not run cleanly: %+v\ncalls:\n%s", name, run, fake.callLog())
		}
	}
	return byName
}

func outputOf(run engine.NodeRun) []map[string]any {
	if len(run.Output) == 0 {
		return nil
	}
	rows := make([]map[string]any, 0, len(run.Output[0]))
	for _, item := range run.Output[0] {
		rows = append(rows, item.JSON)
	}
	return rows
}

// A version 1 read of A:B on the first tab reads those columns only, with the
// column names from the range's first row, and gives dates as serial numbers
// as Google gave them to version 1.
func TestAVersion1ReadRunsOnTheFirstTabsRange(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Orders", 20,
		sheetsRow("order", "placed", "note"),
		sheetsRow("A-1", fakeFormatted{Raw: 46000.0, Shown: "12/9/2025"}, "first"),
		sheetsRow("A-2", fakeFormatted{Raw: 46001.0, Shown: "12/10/2025"}, "second"),
	)
	fake.addTab(5, "Other", 20, sheetsRow("x"), sheetsRow("y"))
	byName := runSheetsV1(t, fake, map[string]any{}, map[string]string{
		"Read": `{"authentication":"oAuth2","sheetId":"1Doc","range":"A:B","options":{}}`,
	})
	rows := outputOf(byName["Read"])
	if len(rows) != 2 {
		t.Fatalf("the read gave %d rows, want 2: %v\ncalls:\n%s", len(rows), rows, fake.callLog())
	}
	if rows[0]["order"] != "A-1" || rows[0]["placed"] != 46000.0 || rows[1]["order"] != "A-2" {
		t.Errorf("rows = %v, want the orders with their dates as serial numbers", rows)
	}
	if _, present := rows[0]["note"]; present {
		t.Errorf("rows = %v, want column C left out, as range A:B did", rows)
	}
	if got := fake.callsMatching(`GET .*/values/'Orders'!A:B$`); len(got) != 1 {
		t.Errorf("reads of Orders!A:B = %d, want 1\n%s", len(got), fake.callLog())
	}
}

// A lookup finds the row whose column holds the item's value, and only the
// first such row.
func TestAVersion1LookupRunsAsAFilteredRead(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "People", 20,
		sheetsRow("email", "name"),
		sheetsRow("a@x.io", "Ana"),
		sheetsRow("b@x.io", "Budi"),
		sheetsRow("b@x.io", "Budi again"),
	)
	byName := runSheetsV1(t, fake, map[string]any{"email": "b@x.io"}, map[string]string{
		"Lookup": `{"authentication":"oAuth2","operation":"lookup","sheetId":"1Doc","range":"People!A:B",
		  "lookupColumn":"email","lookupValue":"={{ $json.email }}"}`,
	})
	rows := outputOf(byName["Lookup"])
	if len(rows) != 1 || rows[0]["name"] != "Budi" {
		t.Fatalf("the lookup gave %v, want only the first row for b@x.io", rows)
	}
}

// An append writes the item's fields under the columns of the same name on the
// range's tab, and leaves out a field with no column, as version 1 did.
func TestAVersion1AppendWritesUnderTheColumnNames(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Orders", 20, sheetsRow("order"))
	fake.addTab(3, "Log", 20, sheetsRow("when", "event"), sheetsRow("mon", "opened"))
	runSheetsV1(t, fake, map[string]any{"event": "=SUM(1,2)", "when": "tue", "extra": "not a column"}, map[string]string{
		"Append": `{"authentication":"oAuth2","operation":"append","sheetId":"1Doc","range":"Log!A:B","options":{}}`,
	})
	want := [][]any{sheetsRow("when", "event"), sheetsRow("mon", "opened"), sheetsRow("tue", "=SUM(1,2)")}
	if got := fake.snapshot("Log"); !equalGrid(got, want) {
		t.Errorf("Log holds\n got %v\nwant %v\ncalls:\n%s", got, want, fake.callLog())
	}
	appends := fake.callsMatching(`POST .*/values/'Log':append$`)
	if len(appends) != 1 || appends[0].Query.Get("valueInputOption") != "RAW" {
		t.Errorf("appends = %v, want one Google append that writes the text as it is (RAW, version 1's default)\n%s", appends, fake.callLog())
	}
	if got := fake.snapshot("Orders"); !equalGrid(got, [][]any{sheetsRow("order")}) {
		t.Errorf("Orders holds %v, want it untouched", got)
	}
}

// An upsert updates the row whose key matches, and appends an item whose key
// matches none.
func TestAVersion1UpsertUpdatesOrAppendsByItsKey(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "People", 20,
		sheetsRow("id", "name", "city"),
		sheetsRow("1", "Ana", "Bandung"),
		sheetsRow("2", "Budi", "Medan"),
	)
	runSheetsV1(t, fake, map[string]any{"id": "2", "city": "Jakarta"}, map[string]string{
		"Upsert": `{"authentication":"oAuth2","operation":"upsert","sheetId":"1Doc","range":"A:C"}`,
	})
	want := [][]any{sheetsRow("id", "name", "city"), sheetsRow("1", "Ana", "Bandung"), sheetsRow("2", "Budi", "Jakarta")}
	if got := fake.snapshot("People"); !equalGrid(got, want) {
		t.Errorf("People holds\n got %v\nwant %v\ncalls:\n%s", got, want, fake.callLog())
	}

	runSheetsV1(t, fake, map[string]any{"id": "3", "name": "Citra"}, map[string]string{
		"Upsert": `{"authentication":"oAuth2","operation":"upsert","sheetId":"1Doc","range":"A:C"}`,
	})
	// Google keeps no trailing empty cell, so the new row ends at the name.
	want = append(want, sheetsRow("3", "Citra"))
	if got := fake.snapshot("People"); !equalGrid(got, want) {
		t.Errorf("People holds\n got %v\nwant %v\ncalls:\n%s", got, want, fake.callLog())
	}
}

// An update sets the matching row's fields and leaves a row it cannot find
// alone, with the column names on the range's second row.
func TestAVersion1UpdateRunsWithItsHeaderFurtherDown(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Stock", 20,
		sheetsRow("Stock report"),
		sheetsRow("sku", "count"),
		sheetsRow("K-1", 4.0),
		sheetsRow("K-2", 9.0),
	)
	runSheetsV1(t, fake, map[string]any{"sku": "K-2", "count": 7.0}, map[string]string{
		"Update": `{"authentication":"oAuth2","operation":"update","sheetId":"1Doc","range":"Stock!A:B","key":"sku","keyRow":1,"dataStartRow":2}`,
	})
	want := [][]any{sheetsRow("Stock report"), sheetsRow("sku", "count"), sheetsRow("K-1", 4.0), sheetsRow("K-2", 7.0)}
	if got := fake.snapshot("Stock"); !equalGrid(got, want) {
		t.Errorf("Stock holds\n got %v\nwant %v\ncalls:\n%s", got, want, fake.callLog())
	}
	runSheetsV1(t, fake, map[string]any{"sku": "K-9", "count": 1.0}, map[string]string{
		"Update": `{"authentication":"oAuth2","operation":"update","sheetId":"1Doc","range":"Stock!A:B","key":"sku","keyRow":1,"dataStartRow":2}`,
	})
	if got := fake.snapshot("Stock"); !equalGrid(got, want) {
		t.Errorf("Stock holds\n got %v\nwant %v, untouched by a key no row has", got, want)
	}
}

// A read whose column names sit below a title row reads the rows under them,
// and a lookup that matches nothing passes nothing on.
func TestAVersion1ReadAndLookupWithATitleRow(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Stock", 20,
		sheetsRow("Stock report"),
		sheetsRow("sku", "count"),
		sheetsRow("K-1", 4.0),
	)
	byName := runSheetsV1(t, fake, map[string]any{"sku": "K-404"}, map[string]string{
		"Read":   `{"authentication":"oAuth2","sheetId":"1Doc","range":"Stock!A:B","keyRow":1,"dataStartRow":2}`,
		"Lookup": `{"authentication":"oAuth2","operation":"lookup","sheetId":"1Doc","range":"Stock!A:B","keyRow":1,"dataStartRow":2,"lookupColumn":"sku","lookupValue":"={{ $json.sku }}"}`,
	})
	rows := outputOf(byName["Read"])
	if len(rows) != 1 || rows[0]["sku"] != "K-1" || rows[0]["count"] != 4.0 {
		t.Errorf("the read gave %v, want the one row under the column names", rows)
	}
	if rows := outputOf(byName["Lookup"]); len(rows) != 0 {
		t.Errorf("the lookup gave %v, want nothing for a value no row has", rows)
	}
}

// Clear empties the range's cells and nothing else.
func TestAVersion1ClearEmptiesItsRange(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Log", 20, sheetsRow("when", "event"), sheetsRow("mon", "opened"), sheetsRow("tue", "closed"))
	runSheetsV1(t, fake, map[string]any{}, map[string]string{
		"Clear": `{"authentication":"oAuth2","operation":"clear","sheetId":"1Doc","range":"Log!A2:B"}`,
	})
	if got := fake.snapshot("Log"); !equalGrid(got, [][]any{sheetsRow("when", "event")}) {
		t.Errorf("Log holds %v, want only the column names left\ncalls:\n%s", got, fake.callLog())
	}
}

// A table that starts in column B gets its new row under its own columns.
func TestAVersion1AppendToATableFromColumnB(t *testing.T) {
	fake := newFakeSheets(t, "1Doc")
	fake.addTab(0, "Log", 20, sheetsRow("", "when", "event"), sheetsRow("", "mon", "opened"))
	runSheetsV1(t, fake, map[string]any{"when": "tue", "event": "closed"}, map[string]string{
		"Append": `{"authentication":"oAuth2","operation":"append","sheetId":"1Doc","range":"Log!B:C"}`,
	})
	want := [][]any{sheetsRow("", "when", "event"), sheetsRow("", "mon", "opened"), sheetsRow("", "tue", "closed")}
	if got := fake.snapshot("Log"); !equalGrid(got, want) {
		t.Errorf("Log holds\n got %v\nwant %v\ncalls:\n%s", got, want, fake.callLog())
	}
	if appends := fake.callsMatching(`:append$`); len(appends) != 0 {
		t.Errorf("appends = %v, want the row written at its place", appends)
	}
}
