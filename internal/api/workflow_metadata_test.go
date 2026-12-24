package api_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// These tests read host metadata (FEAT-7t0xks) off the real surface: the
// tenant key sets it, the list filters by it, a confined credential is refused
// it, an embed session never sees it, and the /events fan-out hands it back.

// metadataDraft is a create body carrying host metadata beside the document.
func metadataDraft(name string, metadata map[string]string) map[string]any {
	body := taggedDraftBody(name)
	if metadata != nil {
		body["metadata"] = metadata
	}
	return body
}

// metadataOf reads a decoded workflow resource's metadata, nil when absent.
func metadataOf(t *testing.T, resource map[string]any) map[string]string {
	t.Helper()
	raw, present := resource["metadata"]
	if !present {
		return nil
	}
	entries, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("metadata = %#v, want an object", raw)
	}
	metadata := make(map[string]string, len(entries))
	for key, value := range entries {
		text, ok := value.(string)
		if !ok {
			t.Fatalf("metadata[%q] = %#v, want a string", key, value)
		}
		metadata[key] = text
	}
	return metadata
}

// listedNames is the sorted names one GET /workflows answers with.
func listedNames(t *testing.T, server *authenticatedAPI, key, query string) []string {
	t.Helper()
	rows := server.callArray(t, "/api/v1/workflows"+query, key)
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		summary, _ := row.(map[string]any)
		name, _ := summary["name"].(string)
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// problemErrors decodes a problem document's errors[] locations and messages.
func problemErrors(t *testing.T, recorder interface{ Bytes() []byte }) (string, []struct{ Location, Message string }) {
	t.Helper()
	var problem struct {
		Detail string `json:"detail"`
		Errors []struct {
			Location string `json:"location"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(recorder.Bytes(), &problem); err != nil {
		t.Fatalf("decode problem: %v (body: %s)", err, recorder.Bytes())
	}
	issues := make([]struct{ Location, Message string }, 0, len(problem.Errors))
	for _, issue := range problem.Errors {
		issues = append(issues, struct{ Location, Message string }{issue.Location, issue.Message})
	}
	return problem.Detail, issues
}

func TestTheTenantKeySetsHostMetadataAndTheListFiltersByIt(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", "globex")
	acme := keys["acme"]

	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme,
		metadataDraft("Sales reply", map[string]string{"folder": "sales", "acme:takesOverReply": "true", "externalRef": "rule=1,2"}), http.StatusCreated)
	id, _ := created["id"].(string)
	if got := metadataOf(t, created); got["folder"] != "sales" || got["externalRef"] != "rule=1,2" || len(got) != 3 {
		t.Fatalf("created metadata = %v, want the three keys it was created with", got)
	}
	server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, metadataDraft("Sales digest", map[string]string{"folder": "sales"}), http.StatusCreated)
	server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, metadataDraft("Support", map[string]string{"folder": "support", "acme:takesOverReply": "true"}), http.StatusCreated)
	plain := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, metadataDraft("Plain", nil), http.StatusCreated)
	if _, present := plain["metadata"]; present {
		t.Errorf("a workflow created without metadata answers %v, want the field absent", plain["metadata"])
	}
	// Another tenant's identical label is never listed under acme.
	server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["globex"], metadataDraft("Globex sales", map[string]string{"folder": "sales"}), http.StatusCreated)

	for _, test := range []struct {
		query string
		want  string
	}{
		{"?metadata=folder=sales", "Sales digest,Sales reply"},
		{"?metadata=acme:takesOverReply", "Sales reply,Support"},
		{"?metadata=folder=sales&metadata=acme:takesOverReply=true", "Sales reply"},
		// A value may hold "=" and ","; the key ends at the first "=".
		{"?metadata=" + url.QueryEscape("externalRef=rule=1,2"), "Sales reply"},
		{"?metadata=folder=Sales", ""},
		// What the framework would lose still filters.
		{"?metadata=folder=sales&metadata=externalRef=rule;2", ""},
		{"?metadata=", "Plain,Sales digest,Sales reply,Support"},
		{"", "Plain,Sales digest,Sales reply,Support"},
	} {
		if got := strings.Join(listedNames(t, server, acme, test.query), ","); got != test.want {
			t.Errorf("GET /workflows%s listed %q, want %q", test.query, got, test.want)
		}
	}

	for _, query := range []string{"?metadata=folder=%zz", "?metadata=&metadata=folder=sales", "?metadata[]=folder=sales"} {
		if recorder := server.call(t, http.MethodGet, "/api/v1/workflows"+query, acme, nil); recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("GET /workflows%s = %d (%s), want 422", query, recorder.Code, recorder.Body)
		}
	}

	// The summary carries the metadata, so a host renders its folders from
	// one list call.
	rows := server.callArray(t, "/api/v1/workflows?metadata=externalRef", acme)
	if len(rows) != 1 {
		t.Fatalf("rows = %v, want one", rows)
	}
	if got := metadataOf(t, rows[0].(map[string]any)); got["folder"] != "sales" {
		t.Errorf("summary metadata = %v, want the workflow's whole map", got)
	}

	// PUT /metadata replaces the map and appends no revision.
	replaced := server.callJSON(t, http.MethodPut, "/api/v1/workflows/"+id+"/metadata", acme,
		map[string]any{"metadata": map[string]string{"folder": "archive"}}, http.StatusOK)
	if got := metadataOf(t, replaced); len(got) != 1 || got["folder"] != "archive" {
		t.Errorf("replaced metadata = %v, want folder=archive only", got)
	}
	latest, _ := replaced["latestVersion"].(map[string]any)
	if revision, _ := latest["revision"].(float64); revision != 1 {
		t.Errorf("revision after a metadata write = %v, want 1", latest["revision"])
	}
	if got := strings.Join(listedNames(t, server, acme, "?metadata=folder=sales"), ","); got != "Sales digest" {
		t.Errorf("sales folder after the move = %q, want only Sales digest", got)
	}
	// A document save neither carries nor drops it.
	server.callJSON(t, http.MethodPut, "/api/v1/workflows/"+id, acme, taggedDraftBody("Sales reply renamed"), http.StatusOK)
	read := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+id, acme, nil, http.StatusOK)
	if got := metadataOf(t, read); got["folder"] != "archive" {
		t.Errorf("metadata after a document save = %v, want it kept", got)
	}

	// An empty object clears it.
	cleared := server.callJSON(t, http.MethodPut, "/api/v1/workflows/"+id+"/metadata", acme,
		map[string]any{"metadata": map[string]string{}}, http.StatusOK)
	if _, present := cleared["metadata"]; present {
		t.Errorf("cleared metadata = %v, want the field absent", cleared["metadata"])
	}

	// Another tenant's key cannot reach the workflow at all.
	if recorder := server.call(t, http.MethodPut, "/api/v1/workflows/"+id+"/metadata", keys["globex"],
		map[string]any{"metadata": map[string]string{"folder": "stolen"}}); recorder.Code != http.StatusNotFound {
		t.Errorf("another tenant's metadata write = %d, want 404 (body: %s)", recorder.Code, recorder.Body)
	}
}

func TestInvalidHostMetadataIsRefusedWithFieldPaths(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	acme := keys["acme"]
	id := server.createWorkflowAs(t, acme, "Target")

	tooMany := map[string]string{}
	for index := 0; index <= workflow.MaxMetadataKeys; index++ {
		tooMany["k"+strings.Repeat("x", index%5)+string(rune('a'+index%26))+string(rune('a'+index/26))] = "v"
	}
	big := map[string]string{}
	for index := 0; index < 20; index++ {
		big["key"+string(rune('a'+index))] = strings.Repeat("v", 500)
	}

	for _, test := range []struct {
		name     string
		method   string
		path     string
		body     map[string]any
		location string
	}{
		{"a key with a space", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": map[string]string{"bad key": "x"}}, "body.metadata.bad key"},
		{"a key with an equals sign", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": map[string]string{"a=b": "x"}}, "body.metadata.a=b"},
		{"an empty key", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": map[string]string{"": "x"}}, "body.metadata."},
		{"a key that is too long", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": map[string]string{strings.Repeat("k", workflow.MaxMetadataKeyLength+1): "x"}},
			"body.metadata." + strings.Repeat("k", workflow.MaxMetadataKeyLength+1)},
		{"a value that is too long", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": map[string]string{"folder": strings.Repeat("v", workflow.MaxMetadataValueBytes+1)}}, "body.metadata.folder"},
		{"too many keys", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": tooMany}, "body.metadata"},
		{"too large in all", http.MethodPut, "/api/v1/workflows/" + id + "/metadata",
			map[string]any{"metadata": big}, "body.metadata"},
		{"an invalid key on create", http.MethodPost, "/api/v1/workflows",
			metadataDraft("Refused", map[string]string{"bad/key": "x"}), "body.metadata.bad/key"},
	} {
		recorder := server.call(t, test.method, test.path, acme, test.body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422 (body: %s)", test.name, recorder.Code, recorder.Body)
			continue
		}
		detail, issues := problemErrors(t, recorder.Body)
		if !strings.Contains(detail, "metadata") {
			t.Errorf("%s: detail = %q, want it to name the metadata", test.name, detail)
		}
		found := false
		for _, issue := range issues {
			found = found || issue.Location == test.location
		}
		if !found {
			t.Errorf("%s: errors = %+v, want one located at %q", test.name, issues, test.location)
		}
	}

	// A refused create stored nothing, and a refused write changed nothing.
	if names := listedNames(t, server, acme, ""); strings.Join(names, ",") != "Target" {
		t.Errorf("workflows after the refusals = %v, want only Target", names)
	}

	// A malformed filter is refused at its own position, not answered empty.
	recorder := server.call(t, http.MethodGet, "/api/v1/workflows?metadata=folder=sales&metadata="+url.QueryEscape("bad key=x"), acme, nil)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad filter status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	if _, issues := problemErrors(t, recorder.Body); len(issues) != 1 || issues[0].Location != "query.metadata[1]" {
		t.Errorf("bad filter errors = %+v, want one at query.metadata[1]", issues)
	}
}

func TestAConfinedCredentialCannotSetHostMetadata(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	acme := keys["acme"]
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme,
		metadataDraft("Labelled", map[string]string{"folder": "sales"}), http.StatusCreated)
	id, _ := created["id"].(string)

	writer := mintScopedKey(t, server, acme, "agent", map[string]any{
		"scopes": []string{"workflow:read", "workflow:write", "workflow:run"},
	})

	// The agent token reads the metadata and filters by it: it acts for the
	// tenant in what it reads.
	read := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+id, writer, nil, http.StatusOK)
	if got := metadataOf(t, read); got["folder"] != "sales" {
		t.Errorf("agent token's read = %v, want the metadata", got)
	}
	if got := listedNames(t, server, writer, "?metadata=folder=sales"); strings.Join(got, ",") != "Labelled" {
		t.Errorf("agent token's filtered list = %v, want Labelled", got)
	}

	// It may not write it, on the metadata route or in a create body.
	for _, refused := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/api/v1/workflows/" + id + "/metadata", map[string]any{"metadata": map[string]string{"folder": "x"}}},
		{http.MethodPost, "/api/v1/workflows", metadataDraft("Agent made", map[string]string{"folder": "x"})},
	} {
		recorder := server.call(t, refused.method, refused.path, writer, refused.body)
		if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "host metadata") {
			t.Errorf("agent token %s %s = %d %s, want 403 naming host metadata", refused.method, refused.path, recorder.Code, recorder.Body)
		}
	}
	// Creating without metadata is still its to do.
	server.callJSON(t, http.MethodPost, "/api/v1/workflows", writer, metadataDraft("Agent made", nil), http.StatusCreated)
	// Duplicating copies the host's labels; copying is not setting.
	copied := server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+id+"/duplicate", writer, map[string]any{}, http.StatusCreated)
	if got := metadataOf(t, copied); got["folder"] != "sales" {
		t.Errorf("duplicate's metadata = %v, want the source's folder", got)
	}

	// An embed session is refused the write and never sees the map.
	session := mintEmbedSessionAs(t, server, acme, id, "workflow:read", "workflow:write", "workflow:run", "workflow:activate", "workflow:publish")
	refused := embedRequest(t, server.handler, session, http.MethodPut, "/api/v1/workflows/"+id+"/metadata",
		map[string]any{"metadata": map[string]string{"folder": "x"}})
	if refused.Code != http.StatusForbidden || !strings.Contains(refused.Body.String(), "This embed session cannot set host metadata.") {
		t.Errorf("embed metadata write = %d %s, want 403 naming host metadata", refused.Code, refused.Body)
	}
	embedded := embedRequest(t, server.handler, session, http.MethodGet, "/api/v1/workflows/"+id, nil)
	if embedded.Code != http.StatusOK {
		t.Fatalf("embed read = %d, want 200 (body: %s)", embedded.Code, embedded.Body)
	}
	if strings.Contains(embedded.Body.String(), `"metadata"`) || strings.Contains(embedded.Body.String(), "sales") {
		t.Errorf("embed read carries the host's metadata: %s", embedded.Body)
	}
	// Nor does a save from the editor touch it.
	saved := embedRequest(t, server.handler, session, http.MethodPut, "/api/v1/workflows/"+id, taggedDraftBody("Edited in the embed"))
	if saved.Code != http.StatusOK || strings.Contains(saved.Body.String(), `"metadata"`) {
		t.Errorf("embed save = %d %s, want 200 without metadata", saved.Code, saved.Body)
	}

	after := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+id, acme, nil, http.StatusOK)
	if got := metadataOf(t, after); len(got) != 1 || got["folder"] != "sales" {
		t.Errorf("metadata after every refused write = %v, want folder=sales unchanged", got)
	}
}

// The /events fan-out (FEAT-mccadj) answers each workflow it reached, and each
// it filtered, with that workflow's host metadata, end to end through the real
// store, subscription listing and engine queue.
func TestTheEventsFanOutReturnsEachWorkflowsMetadata(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		store, ok := deps.Workflows.(*repository.GORMWorkflowStore)
		if !ok {
			t.Fatalf("deps.Workflows is %T, want the GORM store", deps.Workflows)
		}
		store.WithHostEvents(hostevents.Extract(deps.NodeRegistry))
		runtime, ok := deps.ExecutionController.(*engine.Service)
		if !ok {
			t.Fatalf("deps.ExecutionController is %T, want the engine service", deps.ExecutionController)
		}
		deps.HostEvents = hostevents.NewService(store, store, runtime, 0)
	}, "acme")
	acme := keys["acme"]

	listener := func(name string) map[string]any {
		body := taggedDraftBody(name)
		body["nodes"] = []workflow.Node{{
			ID: "listener", Name: "Host Event", Type: "kilasflow.hostEvent", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"events": []any{"message.received"}},
		}}
		body["connections"] = []workflow.Connection{}
		return body
	}
	labelledBody := listener("Labelled listener")
	labelledBody["metadata"] = map[string]string{"externalRef": "rule-7", "acme:takesOverReply": "true"}
	labelled := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, labelledBody, http.StatusCreated)
	plain := server.callJSON(t, http.MethodPost, "/api/v1/workflows", acme, listener("Plain listener"), http.StatusCreated)
	labelledID, _ := labelled["id"].(string)
	plainID, _ := plain["id"].(string)
	for _, id := range []string{labelledID, plainID} {
		server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+id+"/activate", acme, nil, http.StatusOK)
	}

	answer := server.callJSON(t, http.MethodPost, "/api/v1/events", acme, map[string]any{
		"type": "message.received", "payload": map[string]any{"text": "hi"},
	}, http.StatusAccepted)
	matched, _ := answer["matched"].([]any)
	if len(matched) != 2 {
		t.Fatalf("matched = %v, want both listeners", answer["matched"])
	}
	byWorkflow := map[string]map[string]any{}
	for _, entry := range matched {
		row, _ := entry.(map[string]any)
		id, _ := row["workflowId"].(string)
		byWorkflow[id] = row
	}
	if got := metadataOf(t, byWorkflow[labelledID]); got["externalRef"] != "rule-7" || got["acme:takesOverReply"] != "true" {
		t.Errorf("labelled match metadata = %v, want externalRef and the flag", got)
	}
	if _, present := byWorkflow[plainID]["metadata"]; present {
		t.Errorf("plain match = %v, want no metadata field", byWorkflow[plainID])
	}
}
