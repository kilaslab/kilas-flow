package nodes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A step that finds nothing ends its branch. A step from before 0.2.0 has the
// setting that keeps the one empty item it put out.
func TestAStepThatFindsNothingPutsOutNoItem(t *testing.T) {
	answers := map[string]string{
		"/list": `[]`, "/rows": `[{"id":1}]`, "/object": `{}`, "/null": `null`, "/nothing": ``,
		"/users/me/messages": `{"messages":[]}`, "/users/me/threads": `{}`, "/users/me/drafts": `{"drafts":[]}`, "/users/me/labels": `{"labels":[]}`,
		"/users/me/threads/t1": `{"id":"t1","messages":[]}`,
		"/drive/v3/files":      `{"files":[]}`, "/drive/v3/drives": `{"drives":[]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		answer, known := answers[r.URL.Path]
		if !known {
			http.NotFound(w, r)
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	gmail := newFakeGmail(t, map[string]string{
		"GET /users/me/messages": answers["/users/me/messages"], "GET /users/me/threads": answers["/users/me/threads"],
		"GET /users/me/drafts": answers["/users/me/drafts"], "GET /users/me/labels": answers["/users/me/labels"],
		"GET /users/me/threads/t1": answers["/users/me/threads/t1"],
	})
	drive := newFakeDrive(t, map[string]string{"GET /drive/v3/files": answers["/drive/v3/files"], "GET /drive/v3/drives": answers["/drive/v3/drives"]})

	get := func(path string) map[string]any { return map[string]any{"method": "GET", "url": server.URL + path} }
	for name, test := range map[string]struct {
		nodeType   string
		parameters map[string]any
		want       int // items without the setting
	}{
		"HTTP Request, an empty list":   {"kilasflow.httpRequest", get("/list"), 0},
		"HTTP Request, a list of one":   {"kilasflow.httpRequest", get("/rows"), 1},
		"HTTP Request, an empty object": {"kilasflow.httpRequest", get("/object"), 1},
		"HTTP Request, null":            {"kilasflow.httpRequest", get("/null"), 1},
		"HTTP Request, an empty body":   {"kilasflow.httpRequest", get("/nothing"), 1},
		"Gmail, messages":               {nodes.GmailNodeType, map[string]any{"operation": "getAll"}, 0},
		"Gmail, threads":                {nodes.GmailNodeType, map[string]any{"resource": "thread", "operation": "getAll"}, 0},
		"Gmail, the messages of one thread": {nodes.GmailNodeType, map[string]any{"resource": "thread", "operation": "get", "threadId": "t1",
			"options": map[string]any{"returnOnlyMessages": true}}, 0},
		"Gmail, drafts":        {nodes.GmailNodeType, map[string]any{"resource": "draft", "operation": "getAll"}, 0},
		"Gmail, labels":        {nodes.GmailNodeType, map[string]any{"resource": "label", "operation": "getAll"}, 0},
		"Drive, files":         {nodes.GoogleDriveNodeType, map[string]any{"resource": "fileFolder", "operation": "search"}, 0},
		"Drive, shared drives": {nodes.GoogleDriveNodeType, map[string]any{"resource": "drive", "operation": "list"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(settings map[string]any) []workflow.Item {
				t.Helper()
				ir := workflow.IRNode{ID: "find", Name: "Find", Type: test.nodeType, TypeVersion: workflow.V(1), Parameters: test.parameters, Settings: settings}
				var executor engine.Executor
				var request engine.Request
				switch test.nodeType {
				case nodes.GmailNodeType:
					executor, request = nodes.NewGmailExecutor(allowing(gmail.server)), secretRequest(gmail.server, nodes.GmailCredentialType)
					ir.Credentials = map[string]string{nodes.GmailCredentialType: "cred"}
				case nodes.GoogleDriveNodeType:
					executor, request = nodes.NewGoogleDriveExecutor(allowing(drive.server)), secretRequest(drive.server, nodes.GoogleDriveCredentialType)
					ir.Credentials = map[string]string{nodes.GoogleDriveCredentialType: "cred"}
				default:
					executor = nodes.NewHTTPExecutor(localPolicy())
				}
				output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"from": "before"}}}}, request)
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				return output[0]
			}
			if items := run(nil); len(items) != test.want {
				t.Errorf("put out %v, want %d items", items, test.want)
			}
			kept := workflow.Document{Nodes: []workflow.Node{{Type: test.nodeType, Parameters: test.parameters}}}
			workflow.KeepOldResults(&kept)
			if items := run(kept.Nodes[0].Settings); len(items) != 1 {
				t.Errorf("a step from before put out %v, want the one item it always did", items)
			}
		})
	}
}

// A Select without a row ends the branch. Every other operation did something
// and says how many rows it was.
func TestASelectWithoutARowPutsOutNoItem(t *testing.T) {
	for name, live := range liveV2 {
		t.Run(name, func(t *testing.T) {
			request := engine.Request{Credentials: liveCredential(t, live.env, live.credential)}
			executor := newV2Executor(t, live.credential)
			table := "kf_nothing_found"
			run := func(parameters, settings map[string]any, ids ...any) []any {
				t.Helper()
				ir := v2Node(t, live.nodeType, live.credential, parameters)
				ir.Settings = settings
				var items []workflow.Item
				for _, id := range ids {
					items = append(items, workflow.Item{JSON: map[string]any{"id": id}})
				}
				output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": items}, request)
				if err != nil {
					t.Fatalf("Execute(%v) error = %v", parameters, err)
				}
				found := []any{}
				for _, item := range output[0] {
					if id, read := item.JSON["id"]; read {
						found = append(found, id)
					} else {
						found = append(found, item.JSON)
					}
				}
				return found
			}
			query := func(sql string) []any {
				return run(map[string]any{"operation": "executeQuery", "query": sql}, nil, 0)
			}
			query("DROP TABLE IF EXISTS " + table)
			query("CREATE TABLE " + table + " (id INT)")
			t.Cleanup(func() { query("DROP TABLE IF EXISTS " + table) })
			query("INSERT INTO " + table + " VALUES (1), (3)")

			byID := map[string]any{"operation": "select", "schema": defaultSchema(live.dialect), "table": table, "returnAll": true,
				"where": []any{map[string]any{"field": "id", "operator": "equals",
					"value": map[string]any{"mode": "expression", "value": "{{ $json.id }}"}}}}
			nothing := map[string]any{"rowsAffected": float64(0)}
			for _, batching := range []string{"single", "independently", "transaction"} {
				byID["options"] = map[string]any{"queryBatching": batching}
				if got := run(byID, nil, 1, 2, 3); len(got) != 2 {
					t.Errorf("%s: three Selects, one without a row, gave %v, want the two rows", batching, got)
				}
				if got := run(byID, nil, 2); len(got) != 0 {
					t.Errorf("%s: a Select without a row gave %v, want no item", batching, got)
				}
				if got := run(byID, map[string]any{workflow.OldResultsSetting: true}, 2); !reflect.DeepEqual(got, []any{nothing}) {
					t.Errorf("%s: a Select from before gave %v, want %v", batching, got, nothing)
				}
			}
			if got := query("DELETE FROM " + table + " WHERE id = 9"); !reflect.DeepEqual(got, []any{nothing}) {
				t.Errorf("a query that changed no row gave %v, want %v", got, nothing)
			}
		})
	}
}

// The repository can't name the constants of this package.
func TestTheStepsThatKeepTheirResultsAreRegistered(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	marked := map[string]bool{}
	computed := map[string]any{"mode": "expression", "value": "{{ $json.do }}"}
	for _, definition := range registry.List() {
		document := workflow.Document{Nodes: []workflow.Node{{Type: definition.Type,
			// The HTTP Request Tool keeps its results where a switch holds a text.
			Parameters: map[string]any{"operation": computed, "mode": computed, "include": computed, "includeFields": computed, "sendBody": "true", "jsCode": "return $('Step').all()",
				"rules": []any{map[string]any{"operator": map[string]any{"type": "dateTime"}}}}}}}
		workflow.KeepOldResults(&document)
		shows := false
		for _, setting := range definition.SharedSettings {
			shows = shows || setting.Key == workflow.OldResultsSetting
		}
		keeps := workflow.KeepsOldResults(document.Nodes[0].Settings)
		if keeps {
			marked[definition.Type] = true
		}
		// Version 1 of the SQL steps has no Select, and its query never put one out.
		firstSQL := definition.Version == workflow.V(1) && (definition.Type == nodes.PostgresNodeType || definition.Type == nodes.MySQLNodeType)
		if keeps != shows && !firstSQL {
			t.Errorf("%s %v: keeps its results = %v, has the setting to switch it off = %v", definition.Type, definition.Version, keeps, shows)
		}
	}
	if len(marked) != 26 {
		t.Errorf("%v keep their results, want the 26 steps that changed", marked)
	}
}

// An empty list is an answer, and the model has to hear it as one.
func TestAnAgentsHTTPRequestHearsAnEmptyList(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(service.Close)
	heard := ""
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.Header().Set("Content-Type", "application/json")
		if last := asked.Messages[len(asked.Messages)-1]; last.Role == "tool" {
			heard = last.Content
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"none"},"finish_reason":"stop"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"orders","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`))
	}))
	t.Cleanup(provider.Close)
	input := agentModelInput(provider.URL)
	input["tools"] = []workflow.Item{{JSON: map[string]any{"$ai": map[string]any{
		"kind": "tool", "name": "orders", "description": "Orders", "nodeName": "Orders",
		"parameters": map[string]any{"method": "GET", "url": service.URL}, "credentials": map[string]any{},
	}}}}
	if _, err := runAgentNode(t, map[string]any{"prompt": "Any orders?", "maxIterations": 3}, input, bearerResolver(), nil); err != nil {
		t.Fatal(err)
	}
	if heard != "[]" {
		t.Errorf("the model heard %q, want []", heard)
	}
}
