package nodes_test

import (
	"context"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// "2026-02-01 08:00" in a workflow of Jakarta is eight o'clock there, in what a step
// writes and in what it looks for.
func TestADataTableStepReadsADateInTheWorkflowsZone(t *testing.T) {
	t.Parallel()
	store := datastoreEngine(t)
	ctx := context.Background()
	table, err := store.Create(ctx, "tenant-a", "visits", []datastore.ColumnInput{
		{Name: "at", Type: "date"}, {Name: "day", Type: "dateOnly"}, {Name: "note", Type: "string"},
	})
	if err != nil {
		t.Fatal(err)
	}
	execute := func(settings, more, item map[string]any, operation string) []workflow.Item {
		t.Helper()
		request := datastoreRequest()
		request.Workflow.Timezone = "Asia/Jakarta"
		output, err := nodes.NewDatastoreExecutor(store).Execute(ctx, datastoreNode(t, datastoreRowParams(table.ID, operation, more), settings),
			workflow.NodeInput{"main": {{JSON: item}}}, request)
		if err != nil {
			t.Fatal(err)
		}
		return output[0]
	}
	before := map[string]any{workflow.OldResultsSetting: true}

	for _, test := range []struct {
		settings  map[string]any
		at, saved string
	}{
		{nil, "2026-02-01", "2026-01-31T17:00:00Z"},
		{nil, "2026-02-01 08:00", "2026-02-01T01:00:00Z"},
		{nil, "2026-02-01T08:00:30", "2026-02-01T01:00:30Z"},
		{nil, "2026-02-01T08:00:00Z", "2026-02-01T08:00:00Z"},
		{nil, "2026-02-01T08:00:00+09:00", "2026-01-31T23:00:00Z"},
		{before, "2026-02-01", "2026-02-01T00:00:00Z"},
		{before, "2026-02-01 08:00:00", "2026-02-01T08:00:00Z"},
	} {
		row := execute(test.settings, nil, map[string]any{"at": test.at, "day": "2026-02-01", "note": test.at}, "insert")[0].JSON
		if got := row["at"].(time.Time).UTC().Format(time.RFC3339); got != test.saved || row["day"] != "2026-02-01" || row["note"] != test.at {
			t.Errorf("%s with %v is saved as %v, %v and %v, want %s and the other two as they came", test.at, test.settings, got, row["day"], row["note"], test.saved)
		}
	}
	if _, err := store.Clear(ctx, "tenant-a", table.ID); err != nil {
		t.Fatal(err)
	}

	// Half past midnight in Jakarta is still the day before in UTC.
	execute(nil, nil, map[string]any{"at": "2026-02-01T00:30:00+07:00"}, "insert")
	from := func(column, value string) map[string]any {
		condition := datastoreConditions(map[string]any{"keyName": column, "condition": "gte", "keyValue": value})
		return map[string]any{"match": "all", "filterGroups": map[string]any{"groups": []any{map[string]any{"match": "all", "filters": condition}}}}
	}
	for name, test := range map[string]struct {
		settings, filter map[string]any
		found            int
	}{
		"new":               {nil, from("at", "2026-02-01"), 1},
		"new, one hour on":  {nil, from("at", "2026-02-01 01:30"), 0},
		"saved before":      {before, from("at", "2026-02-01"), 0},
		"new, its creation": {nil, from("createdAt", "2001-01-01"), 1},
	} {
		if got := execute(test.settings, test.filter, map[string]any{}, "get"); len(got) != test.found {
			t.Errorf("%s: %d rows, want %d", name, len(got), test.found)
		}
	}
}
