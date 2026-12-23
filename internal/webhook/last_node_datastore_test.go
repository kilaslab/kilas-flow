package webhook_test

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A data table node's run is stored as counts and row ids, not rows. An
// endpoint that ended on one used to pass it over as unreadable and answer
// with the node before it: its caller's own request, proxy headers and all.
// The same went for a read that found no row.
func TestAnEndpointThatEndsOnADataTableAnswersWithItsRows(t *testing.T) {
	keepNothing := workflow.Node{
		ID: "filter", Name: "Filter", Type: nodes.FilterNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"conditions": []any{map[string]any{"field": "absent", "operator": "equals", "value": "yes"}}},
	}
	sayReady := workflow.Node{
		ID: "say", Name: "Say", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"status": "ready"}, "include": "none"},
	}
	const nothing = `{"message":"No item to return was found"}`
	for name, test := range map[string]struct {
		before     []workflow.Node
		operation  string
		parameters map[string]any
		after      []workflow.Node
		answer     string // responseData
		status     int
		body       string // without the row's timestamps
	}{
		"an insert": {
			operation: nodes.DatastoreOperationInsert,
			parameters: map[string]any{"columns": map[string]any{
				"mappingMode": "defineBelow", "matchingColumns": []any{}, "schema": []any{}, "value": map[string]any{"title": "new"},
			}},
			status: http.StatusOK, body: `{"id":3,"title":"new"}`,
		},
		"a read": {
			operation: nodes.DatastoreOperationGet, parameters: titled("b"),
			status: http.StatusOK, body: `{"id":2,"title":"b"}`,
		},
		"a list": {
			operation: nodes.DatastoreOperationGet, answer: nodes.ResponseDataAllEntries,
			status: http.StatusOK, body: `[{"id":1,"title":"a"},{"id":2,"title":"b"}]`,
		},
		"a list without rows": {
			operation: nodes.DatastoreOperationGet, parameters: titled("z"), answer: nodes.ResponseDataAllEntries,
			status: http.StatusOK, body: `[]`,
		},
		"a read without a row": {
			operation: nodes.DatastoreOperationGet, parameters: titled("z"),
			status: http.StatusInternalServerError, body: nothing,
		},
		// The rows of a node in the middle are not kept, and the request is
		// still not the answer. What a node before it said is, as ever.
		"a filter that keeps none of the rows": {
			operation: nodes.DatastoreOperationGet, after: []workflow.Node{keepNothing},
			status: http.StatusInternalServerError, body: nothing,
		},
		"a filter that keeps none of the rows after a node that said something": {
			before:    []workflow.Node{sayReady},
			operation: nodes.DatastoreOperationGet, after: []workflow.Node{keepNothing},
			status: http.StatusOK, body: `{"status":"ready"}`,
		},
	} {
		for _, execution := range []string{"durable", "fast", "automatic"} {
			t.Run(name+" "+execution, func(t *testing.T) {
				h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
				ctx := context.Background()
				table, err := h.tables.Create(ctx, h.tenant.ID, "Notes", []datastore.ColumnInput{{Name: "title", Type: "string"}})
				if err != nil {
					t.Fatalf("Create() error = %v", err)
				}
				for _, title := range []string{"a", "b"} {
					if _, err := h.tables.Insert(ctx, h.tenant.ID, table.ID, map[string]any{"title": title}); err != nil {
						t.Fatalf("Insert() error = %v", err)
					}
				}
				parameters := map[string]any{
					"resource": "row", "operation": test.operation,
					"dataTableId": map[string]any{"__rl": true, "mode": "id", "value": table.ID},
				}
				for key, value := range test.parameters {
					parameters[key] = value
				}
				trigger := map[string]any{"authentication": "none", "responseMode": nodes.ResponseModeLastNode}
				if test.answer != "" {
					trigger["responseData"] = test.answer
				}
				trigger = withExecution(fastEndpoint("/notes", trigger), execution)
				h.activate(t, endpointDocument("Notes", trigger, slices.Concat(test.before, []workflow.Node{{
					ID: "table", Name: "Table", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
				}}, test.after)...))

				router, base := h.endpointServer(t)
				answer := call(router, base+"/v1/notes")
				body := strings.TrimSpace(timestamps.ReplaceAllString(answer.Body.String(), ""))
				if answer.Code != test.status || body != test.body {
					t.Errorf("answer = %d %s, want %d %s", answer.Code, answer.Body, test.status, test.body)
				}
			})
		}
	}
}

// timestamps are the two columns whose values are the moment of the test.
var timestamps = regexp.MustCompile(`"createdAt":"[^"]*",|,"updatedAt":"[^"]*"`)

func titled(title string) map[string]any {
	return map[string]any{"filters": map[string]any{"conditions": []any{
		map[string]any{"keyName": "title", "condition": "eq", "keyValue": title},
	}}}
}
