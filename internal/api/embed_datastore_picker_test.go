package api_test

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/nodes"
)

// These tests pin what an embedded editor's data-table pickers may show: the
// tables its session's document may address, and nothing else. The pickers used
// to refuse every embed session, so a person who was granted a table could save
// a node that used it and could not choose it.

// pickerAnswer is a load-options or load-schema answer, whichever was asked.
type pickerAnswer struct {
	Options []struct {
		Label string `json:"label"`
		Value string `json:"value"`
	} `json:"options"`
	Fields []struct {
		ID string `json:"id"`
	} `json:"fields"`
	Reason string `json:"reason"`
}

func (answer pickerAnswer) labels() string {
	labels := make([]string, 0, len(answer.Options))
	for _, option := range answer.Options {
		labels = append(labels, option.Label)
	}
	sort.Strings(labels)
	return strings.Join(labels, ",")
}

func (answer pickerAnswer) columns() string {
	columns := make([]string, 0, len(answer.Fields))
	for _, field := range answer.Fields {
		columns = append(columns, field.ID)
	}
	sort.Strings(columns)
	return strings.Join(columns, ",")
}

// tables asks the data-table picker for its list as an embedded editor does.
func (server allowAPI) tables(t *testing.T, token string) pickerAnswer {
	t.Helper()
	return server.picker(t, token, "load-options", map[string]any{"property": "dataTableId", "mode": "list", "workflowId": server.workflow})
}

// columnsOf asks the column mapper for one table's columns.
func (server allowAPI) columnsOf(t *testing.T, token, mode, reference string) pickerAnswer {
	t.Helper()
	return server.picker(t, token, "load-schema", map[string]any{
		"property": "columns", "workflowId": server.workflow,
		"parameters": map[string]any{"dataTableId": map[string]any{"__rl": true, "mode": mode, "value": reference}},
	})
}

func (server allowAPI) picker(t *testing.T, token, endpoint string, body map[string]any) pickerAnswer {
	t.Helper()
	got := embedRequest(t, server.a, token, http.MethodPost, "/api/v1/node-types/"+nodes.DatastoreNodeType+"/"+endpoint, body)
	if got.Code != http.StatusOK {
		t.Fatalf("%s = %d, want 200 (body: %s)", endpoint, got.Code, got.Body)
	}
	var answer pickerAnswer
	if err := json.Unmarshal(got.Body.Bytes(), &answer); err != nil {
		t.Fatalf("decode %s: %v (body: %s)", endpoint, err, got.Body)
	}
	return answer
}

func (server allowAPI) mustMint(t *testing.T, allow any, scopes ...string) string {
	t.Helper()
	minted := server.mintWithAllow(t, allow, scopes...)
	if minted.Code != http.StatusCreated {
		t.Fatalf("mint = %d, want 201 (body: %s)", minted.Code, minted.Body)
	}
	return minted.Token
}

func TestTheDataTablePickersShowAnEmbedSessionWhatItWasGranted(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"}, [2]string{"score", "number"})
	payroll := createDatastoreWithColumns(t, server.a, "Payroll", [2]string{"salary", "number"})
	foreign := createDatastoreWithColumns(t, server.b, "Foreign", [2]string{"secret", "string"})

	for _, session := range []struct {
		name   string
		allow  any
		scopes []string
		tables string
		leads  string
		other  string
	}{
		{"granted the tenant's tables", map[string]any{"datastores": "tenant"},
			[]string{"workflow:read", "workflow:write"}, "Leads,Payroll", "email,score", "salary"},
		{"granted one table", map[string]any{"datastores": []string{leads.ID}},
			[]string{"workflow:read", "workflow:write"}, "Leads", "email,score", ""},
		{"granted none", nil, []string{"workflow:read", "workflow:write"}, "", "", ""},
		{"granted another kind only", map[string]any{"workflows": "tenant"},
			[]string{"workflow:read", "workflow:write"}, "", "", ""},
		// A read-only editor picks nothing, so its grants are not a directory.
		{"read only", map[string]any{"datastores": "tenant"}, []string{"workflow:read"}, "", "", ""},
		{"run but not write", map[string]any{"datastores": "tenant"}, []string{"workflow:read", "workflow:run"}, "", "", ""},
	} {
		t.Run(session.name, func(t *testing.T) {
			token := server.mustMint(t, session.allow, session.scopes...)
			// Twice, because the second answer is the cached one.
			for range 2 {
				listed := server.tables(t, token)
				if listed.labels() != session.tables {
					t.Errorf("tables = %q, want %q", listed.labels(), session.tables)
				}
				if (session.tables == "") != (listed.Reason != "") {
					t.Errorf("tables %q with reason %q: an empty list says why, and only an empty one", listed.labels(), listed.Reason)
				}
			}
			for _, column := range []struct {
				mode, reference, want string
			}{
				{"id", leads.ID, session.leads},
				{"list", leads.ID, session.leads},
				{"name", "Leads", session.leads},
				{"name", "leads", session.leads},
				{"id", payroll.ID, session.other},
				{"name", "Payroll", session.other},
			} {
				got := server.columnsOf(t, token, column.mode, column.reference)
				if got.columns() != column.want {
					t.Errorf("columns of %s %q = %q, want %q", column.mode, column.reference, got.columns(), column.want)
				}
				if column.want == "" && got.Reason == "" {
					t.Errorf("columns of %s %q were withheld without a reason", column.mode, column.reference)
				}
			}
		})
	}

	// Another tenant's table is unknown even to a session granted every table
	// of its own tenant, by id and by name alike.
	token := server.mustMint(t, map[string]any{"datastores": "tenant"}, "workflow:read", "workflow:write")
	for mode, reference := range map[string]string{"id": foreign.ID, "name": "Foreign"} {
		got := embedRequest(t, server.a, token, http.MethodPost, "/api/v1/node-types/"+nodes.DatastoreNodeType+"/load-schema", map[string]any{
			"property": "columns", "parameters": map[string]any{"dataTableId": map[string]any{"__rl": true, "mode": mode, "value": reference}},
		})
		if got.Code != http.StatusBadGateway || strings.Contains(got.Body.String(), "secret") {
			t.Errorf("another tenant's table by %s = %d %s, want a refusal naming no column", mode, got.Code, got.Body)
		}
	}
}

// Two sessions for one workflow can be granted different tables, and the option
// list is cached per workflow: the wider session's list must not be the
// narrower one's answer.
func TestTheDataTablePickerIsNotCachedAcrossGrants(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"})
	createDatastoreWithColumns(t, server.a, "Payroll", [2]string{"salary", "number"})

	wide := server.mustMint(t, map[string]any{"datastores": "tenant"}, "workflow:read", "workflow:write")
	narrow := server.mustMint(t, map[string]any{"datastores": []string{leads.ID}}, "workflow:read", "workflow:write")
	none := server.mustMint(t, nil, "workflow:read", "workflow:write")
	if got := server.tables(t, wide).labels(); got != "Leads,Payroll" {
		t.Fatalf("the wide session's tables = %q, want both", got)
	}
	if got := server.tables(t, narrow).labels(); got != "Leads" {
		t.Errorf("the narrow session's tables = %q, want Leads alone", got)
	}
	if got := server.tables(t, none).labels(); got != "" {
		t.Errorf("the ungranted session's tables = %q, want none", got)
	}
}

// What the picker offers is what the save accepts, table by table.
func TestEveryTableThePickerOffersCanBeSaved(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"})
	createDatastoreWithColumns(t, server.a, "Payroll", [2]string{"salary", "number"})
	for name, allow := range map[string]any{
		"tenant": map[string]any{"datastores": "tenant"},
		"listed": map[string]any{"datastores": []string{leads.ID}},
	} {
		token := server.mustMint(t, allow, "workflow:read", "workflow:write")
		offered := server.tables(t, token)
		if len(offered.Options) == 0 {
			t.Fatalf("%s: the picker offers nothing", name)
		}
		for _, option := range offered.Options {
			got := embedRequest(t, server.a, token, http.MethodPut, "/api/v1/workflows/"+server.workflow,
				workflowDraft(documentReferencing("Embeddable", embedDatastoreNode("picked", "get", "list", option.Value))))
			if got.Code != http.StatusOK {
				t.Errorf("%s: saving %s = %d, want 200 (body: %s)", name, option.Label, got.Code, got.Body)
			}
		}
	}
}

// A session bound to a data table or a folder carries no workflow, which every
// loader reads as "unrestricted": it must not reach one.
func TestAnEmbedSessionWithoutAWorkflowLoadsNoOptions(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"})
	createDatastoreWithColumns(t, server.a, "Payroll", [2]string{"salary", "number"})
	for name, body := range map[string]map[string]any{
		"data table": {"datastoreId": leads.ID, "scopes": []string{"datastore:read", "datastore:write"}, "origin": hostOrigin},
		"folder": {"workspace": map[string]any{"key": "team", "value": "one"}, "scopes": []string{"workflow:read", "workflow:write"},
			"origin": hostOrigin, "allow": map[string]any{"datastores": "tenant"}},
	} {
		minted := doJSON(t, server.a, http.MethodPost, "/api/v1/embed-sessions", body)
		if minted.Code != http.StatusCreated {
			t.Fatalf("%s: mint = %d (body: %s)", name, minted.Code, minted.Body)
		}
		var created struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(minted.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		got := embedRequest(t, server.a, created.Token, http.MethodPost, "/api/v1/node-types/"+nodes.DatastoreNodeType+"/load-options",
			map[string]any{"property": "dataTableId", "mode": "list"})
		if got.Code != http.StatusForbidden || strings.Contains(got.Body.String(), "Payroll") {
			t.Errorf("%s session load-options = %d %s, want 403", name, got.Code, got.Body)
		}
	}
}

// A grant made by id carries the name its table had at mint. A table renamed
// since leaves the name to another one, which nobody granted.
func TestAReusedTableNameDoesNotCarryTheGrant(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"})
	token := server.mustMint(t, map[string]any{"datastores": []string{leads.ID}}, "workflow:read", "workflow:write")

	if renamed := doJSON(t, server.a, http.MethodPut, "/api/v1/datastores/"+leads.ID, map[string]any{"name": "Old leads"}); renamed.Code != http.StatusOK {
		t.Fatalf("rename = %d (body: %s)", renamed.Code, renamed.Body)
	}
	createDatastoreWithColumns(t, server.a, "Leads", [2]string{"salary", "number"})
	if got := server.columnsOf(t, token, "name", "Leads"); got.columns() != "" || got.Reason == "" {
		t.Errorf("columns of the new table under the old name = %q, want none and a reason", got.columns())
	}
	// The table itself is still granted, by its id and by the name it has now.
	for mode, reference := range map[string]string{"id": leads.ID, "name": "Old leads"} {
		if got := server.columnsOf(t, token, mode, reference).columns(); got != "email" {
			t.Errorf("columns of the granted table by %s = %q, want email", mode, got)
		}
	}
	// A table that does not exist reads the same as one that was not granted.
	if unknown, withheld := server.columnsOf(t, token, "name", "Nothing"), server.columnsOf(t, token, "name", "Leads"); unknown.Reason != withheld.Reason {
		t.Errorf("an unknown table answers %q and an ungranted one %q: they must not be told apart", unknown.Reason, withheld.Reason)
	}
}

// The owner's own document may name a table By Name. The next session is then
// granted that name and no id: its columns are shown by that name, the list,
// which stores ids, leaves it out, and a name spelled like an id grants no id.
func TestANameTheOwnersDocumentUsesGrantsItsColumns(t *testing.T) {
	server := newAllowAPI(t)
	leads := createDatastoreWithColumns(t, server.a, "Leads", [2]string{"email", "string"})
	payroll := createDatastoreWithColumns(t, server.a, "Payroll", [2]string{"salary", "number"})
	saved := doJSON(t, server.a, http.MethodPut, "/api/v1/workflows/"+server.workflow, workflowDraft(documentReferencing("Embeddable",
		embedDatastoreNode("byName", "get", "name", "Leads"), embedDatastoreNode("odd", "get", "name", payroll.ID))))
	if saved.Code != http.StatusOK {
		t.Fatalf("the owner's save = %d (body: %s)", saved.Code, saved.Body)
	}
	token := server.mustMint(t, nil, "workflow:read", "workflow:write")
	if got := server.columnsOf(t, token, "name", "leads").columns(); got != "email" {
		t.Errorf("columns by the granted name = %q, want email", got)
	}
	if got := server.tables(t, token).labels(); got != "" {
		t.Errorf("tables = %q, want none", got)
	}
	for _, reference := range []string{leads.ID, payroll.ID, "Payroll"} {
		if got := server.columnsOf(t, token, "id", reference); got.columns() != "" {
			t.Errorf("columns of %s = %q, want none", reference, got.columns())
		}
	}
}
