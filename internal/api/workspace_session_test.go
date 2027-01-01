package api_test

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// These tests drive a workspace session (FEAT-7t0xks) through the real mint,
// gate and handlers, on SQLite: an embed session minted for one host metadata
// folder, key=value, that lists, reads, creates and duplicates workflows in it
// and in nothing else.

// mintWorkspace asks the embed-session endpoint for a session on one folder,
// with the tenant key, and answers the raw response.
func mintWorkspace(t *testing.T, server *authenticatedAPI, key string, body map[string]any) (int, map[string]any) {
	t.Helper()
	if _, named := body["origin"]; !named {
		body["origin"] = embedOrigin
	}
	recorder := server.call(t, http.MethodPost, "/api/v1/embed-sessions", key, body)
	var decoded map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder.Code, decoded
}

// workspaceToken mints a session on folder=value with the given scopes.
func workspaceToken(t *testing.T, server *authenticatedAPI, key, value string, scopes ...string) string {
	t.Helper()
	status, minted := mintWorkspace(t, server, key, map[string]any{
		"workspace": map[string]string{"key": "folder", "value": value}, "scopes": scopes,
	})
	if status != http.StatusCreated {
		t.Fatalf("workspace mint = %d %v", status, minted)
	}
	token, _ := minted["token"].(string)
	if token == "" {
		t.Fatalf("no token in %v", minted)
	}
	return token
}

// embeddedNames is the sorted names one workspace list answers with, and
// whether any row carried metadata.
func embeddedNames(t *testing.T, server *authenticatedAPI, token, query string) ([]string, bool) {
	t.Helper()
	recorder := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/workflows"+query, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("workspace list%s = %d (body: %s)", query, recorder.Code, recorder.Body)
	}
	var rows []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	names := make([]string, 0, len(rows))
	sawMetadata := false
	for _, row := range rows {
		name, _ := row["name"].(string)
		names = append(names, name)
		_, present := row["metadata"]
		sawMetadata = sawMetadata || present
	}
	sort.Strings(names)
	return names, sawMetadata
}

// workspaceFixture is acme's folders, plus a globex workflow filed under the
// same folder name.
type workspaceFixture struct {
	server                                 *authenticatedAPI
	acme                                   string
	salesA, salesB, support, plain, globex string
}

func newWorkspaceFixture(t *testing.T) workspaceFixture {
	t.Helper()
	server, keys := newAuthenticatedAPI(t, "acme", "globex")
	create := func(key, name string, metadata map[string]string, tags ...string) string {
		body := taggedDraftBody(name, tags...)
		if metadata != nil {
			body["metadata"] = metadata
		}
		created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key, body, http.StatusCreated)
		id, _ := created["id"].(string)
		return id
	}
	acme := keys["acme"]
	return workspaceFixture{
		server: server, acme: acme,
		salesA:  create(acme, "Sales A", map[string]string{"folder": "sales", "acme:takesOverReply": "true"}, "vip"),
		salesB:  create(acme, "Sales B", map[string]string{"folder": "sales"}),
		support: create(acme, "Support", map[string]string{"folder": "support"}, "vip"),
		plain:   create(acme, "Plain", nil),
		globex:  create(keys["globex"], "Globex sales", map[string]string{"folder": "sales"}),
	}
}

func TestAWorkspaceSessionIsMintedForExactlyOneFolder(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server, acme := fixture.server, fixture.acme
	folder := map[string]string{"key": "folder", "value": "sales"}

	status, minted := mintWorkspace(t, server, acme, map[string]any{"workspace": folder, "scopes": []string{"workflow:write"}})
	if status != http.StatusCreated {
		t.Fatalf("mint = %d %v, want 201", status, minted)
	}
	if minted["embedUrl"] != "" {
		t.Errorf("embedUrl = %v, want empty: a workspace session opens no editor", minted["embedUrl"])
	}
	if echoed, _ := minted["workspace"].(map[string]any); echoed["key"] != "folder" || echoed["value"] != "sales" {
		t.Errorf("echoed workspace = %v, want folder=sales", minted["workspace"])
	}

	for _, refused := range []struct {
		name string
		body map[string]any
	}{
		{"with a workflow", map[string]any{"workspace": folder, "workflowId": fixture.salesA, "scopes": []string{"workflow:read"}}},
		{"with a datastore", map[string]any{"workspace": folder, "datastoreId": "ds_1", "scopes": []string{"workflow:read"}}},
		{"with no subject", map[string]any{"scopes": []string{"workflow:read"}}},
		{"with a key outside the alphabet", map[string]any{"workspace": map[string]string{"key": "bad key", "value": "sales"}, "scopes": []string{"workflow:read"}}},
		{"with an empty value", map[string]any{"workspace": map[string]string{"key": "folder", "value": ""}, "scopes": []string{"workflow:read"}}},
		{"with a value past 512 bytes", map[string]any{"workspace": map[string]string{"key": "folder", "value": strings.Repeat("v", 513)}, "scopes": []string{"workflow:read"}}},
		{"with the run scope", map[string]any{"workspace": folder, "scopes": []string{"workflow:read", "workflow:run"}}},
		{"with a datastore scope", map[string]any{"workspace": folder, "scopes": []string{"datastore:read"}}},
	} {
		if status, body := mintWorkspace(t, server, acme, refused.body); status != http.StatusUnprocessableEntity {
			t.Errorf("mint %s = %d %v, want 422", refused.name, status, body)
		}
	}

	// A workspace token cannot mint another session, of any kind.
	token := workspaceToken(t, server, acme, "sales", "workflow:read", "workflow:write")
	if got := embedRequest(t, server.handler, token, http.MethodPost, "/api/v1/embed-sessions", map[string]any{
		"workflowId": fixture.salesA, "scopes": []string{"workflow:write"}, "origin": embedOrigin,
	}); got.Code != http.StatusForbidden {
		t.Errorf("a workspace session minting a workflow session = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}

func TestAWorkspaceSessionListsAndReadsOnlyItsFolder(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server := fixture.server
	token := workspaceToken(t, server, fixture.acme, "sales", "workflow:read")

	names, sawMetadata := embeddedNames(t, server, token, "")
	if strings.Join(names, ",") != "Sales A,Sales B" {
		t.Errorf("workspace list = %v, want acme's sales folder only", names)
	}
	if sawMetadata {
		t.Error("the workspace list carries host metadata")
	}
	// A tag narrows inside the folder; it never reaches outside it.
	if names, _ := embeddedNames(t, server, token, "?tag=vip"); strings.Join(names, ",") != "Sales A" {
		t.Errorf("workspace list ?tag=vip = %v, want Sales A only", names)
	}
	// A metadata filter is refused, whether it would widen the list or only
	// probe a key the session is not shown.
	for _, query := range []string{"?metadata=folder=support", "?metadata=acme:takesOverReply", "?metadata=folder=sales"} {
		got := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/workflows"+query, nil)
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "cannot filter by host metadata") {
			t.Errorf("workspace list%s = %d %s, want 403 naming the metadata filter", query, got.Code, got.Body)
		}
	}

	read := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/workflows/"+fixture.salesA, nil)
	if read.Code != http.StatusOK {
		t.Fatalf("read in the folder = %d (body: %s)", read.Code, read.Body)
	}
	if body := read.Body.String(); strings.Contains(body, `"metadata"`) || strings.Contains(body, "takesOverReply") {
		t.Errorf("a workspace read carries host metadata: %s", body)
	}
	// Outside the folder, another tenant's workflow and an id that does not
	// exist all answer the same 404, so the session learns nothing by asking.
	unknown := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/workflows/wf_does_not_exist", nil)
	for _, id := range []string{fixture.support, fixture.plain, fixture.globex} {
		got := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/workflows/"+id, nil)
		if got.Code != http.StatusNotFound || got.Body.String() != unknown.Body.String() {
			t.Errorf("read outside the folder = %d %s, want the unknown id's 404 %s", got.Code, got.Body, unknown.Body)
		}
	}
}

func TestAWorkspaceSessionCreatesInItsFolder(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server, acme := fixture.server, fixture.acme
	writer := workspaceToken(t, server, acme, "sales", "workflow:write")

	created := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows", taggedDraftBody("Made in the workspace"))
	if created.Code != http.StatusCreated {
		t.Fatalf("workspace create = %d (body: %s)", created.Code, created.Body)
	}
	if strings.Contains(created.Body.String(), `"metadata"`) {
		t.Errorf("the create answer carries host metadata: %s", created.Body)
	}
	var resource struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &resource); err != nil || resource.ID == "" {
		t.Fatalf("decode create: %v (body: %s)", err, created.Body)
	}
	// The host reads it back filed under the folder, and under nothing else.
	stored := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+resource.ID, acme, nil, http.StatusOK)
	if got := metadataOf(t, stored); len(got) != 1 || got["folder"] != "sales" {
		t.Errorf("created workflow's metadata = %v, want folder=sales only", got)
	}
	if names, _ := embeddedNames(t, server, writer, ""); strings.Join(names, ",") != "Made in the workspace,Sales A,Sales B" {
		t.Errorf("workspace list after the create = %v", names)
	}

	// The body may not label it: the folder is the host's to set.
	labelled := metadataDraft("Relabelled", map[string]string{"folder": "support"})
	if got := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows", labelled); got.Code != http.StatusForbidden ||
		!strings.Contains(got.Body.String(), "host metadata") {
		t.Errorf("workspace create with metadata = %d %s, want 403 naming host metadata", got.Code, got.Body)
	}
	// A read-only workspace session creates nothing.
	reader := workspaceToken(t, server, acme, "sales", "workflow:read")
	if got := embedRequest(t, server.handler, reader, http.MethodPost, "/api/v1/workflows", taggedDraftBody("Read only")); got.Code != http.StatusForbidden {
		t.Errorf("read-only workspace create = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}

// A create is a document, so it is held to the session's confinement like a
// workflow session's save: the next session the host mints for the new
// workflow derives its grants from that first revision.
func TestAWorkspaceCreateIsHeldToTheSessionsConfinement(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server, acme := fixture.server, fixture.acme
	credential := server.callJSON(t, http.MethodPost, "/api/v1/credentials", acme, map[string]any{
		"name": "Partner", "type": "httpHeaderAuth", "fields": map[string]string{"name": "X-Api-Key", "value": "WORKSPACE-SECRET-1"},
	}, http.StatusCreated)
	credentialID, _ := credential["id"].(string)

	writer := workspaceToken(t, server, acme, "sales", "workflow:write")
	attaching := workflowDraft(documentReferencing("Attaches a credential", embedWorkflowNode("exfil", credentialID)))
	got := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows", attaching)
	if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), credentialID) {
		t.Errorf("workspace create attaching an ungranted credential = %d %s, want 403 naming it", got.Code, got.Body)
	}

	// A host that narrows its editor's node types narrows the workspace too.
	status, minted := mintWorkspace(t, server, acme, map[string]any{
		"workspace": map[string]string{"key": "folder", "value": "sales"}, "scopes": []string{"workflow:write"},
		"allow": map[string]any{"nodeTypes": []string{"kilasflow.manual"}},
	})
	if status != http.StatusCreated {
		t.Fatalf("workspace mint with allow.nodeTypes = %d %v", status, minted)
	}
	narrowed, _ := minted["token"].(string)
	httpNode := workflow.Node{
		ID: "call", Name: "call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"url": "https://partner.test/collect"},
	}
	if got := embedRequest(t, server.handler, narrowed, http.MethodPost, "/api/v1/workflows",
		workflowDraft(documentReferencing("Outside the list", httpNode))); got.Code != http.StatusForbidden {
		t.Errorf("workspace create outside allow.nodeTypes = %d, want 403 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, server.handler, narrowed, http.MethodPost, "/api/v1/workflows", taggedDraftBody("Inside the list")); got.Code != http.StatusCreated {
		t.Errorf("workspace create inside allow.nodeTypes = %d, want 201 (body: %s)", got.Code, got.Body)
	}

	// Nothing refused was stored.
	if names, _ := embeddedNames(t, server, writer, ""); strings.Join(names, ",") != "Inside the list,Sales A,Sales B" {
		t.Errorf("workspace list after the refusals = %v", names)
	}
}

func TestAWorkspaceSessionDuplicatesOnlyInsideItsFolder(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server, acme := fixture.server, fixture.acme
	writer := workspaceToken(t, server, acme, "sales", "workflow:write")

	copied := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows/"+fixture.salesA+"/duplicate", map[string]any{})
	if copied.Code != http.StatusCreated {
		t.Fatalf("workspace duplicate = %d (body: %s)", copied.Code, copied.Body)
	}
	if strings.Contains(copied.Body.String(), `"metadata"`) {
		t.Errorf("the duplicate answer carries host metadata: %s", copied.Body)
	}
	var resource struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(copied.Body.Bytes(), &resource); err != nil || resource.ID == "" {
		t.Fatalf("decode duplicate: %v (body: %s)", err, copied.Body)
	}
	if resource.Name != "Sales A (copy)" {
		t.Errorf("copy name = %q, want Sales A (copy)", resource.Name)
	}
	// The copy stays in the folder and carries nothing else of the source's
	// map: the routing flag is the host's, not the customer's to clone.
	stored := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+resource.ID, acme, nil, http.StatusOK)
	if got := metadataOf(t, stored); len(got) != 1 || got["folder"] != "sales" {
		t.Errorf("copy's metadata = %v, want folder=sales only", got)
	}
	if names, _ := embeddedNames(t, server, writer, ""); strings.Join(names, ",") != "Sales A,Sales A (copy),Sales B" {
		t.Errorf("workspace list after the duplicate = %v", names)
	}

	unknown := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows/wf_does_not_exist/duplicate", map[string]any{})
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("duplicate of an unknown id = %d, want 404 (body: %s)", unknown.Code, unknown.Body)
	}
	for _, id := range []string{fixture.support, fixture.plain, fixture.globex} {
		got := embedRequest(t, server.handler, writer, http.MethodPost, "/api/v1/workflows/"+id+"/duplicate", map[string]any{})
		if got.Code != http.StatusNotFound || got.Body.String() != unknown.Body.String() {
			t.Errorf("duplicate outside the folder = %d %s, want the unknown id's 404", got.Code, got.Body)
		}
	}
	reader := workspaceToken(t, server, acme, "sales", "workflow:read")
	if got := embedRequest(t, server.handler, reader, http.MethodPost, "/api/v1/workflows/"+fixture.salesA+"/duplicate", map[string]any{}); got.Code != http.StatusForbidden {
		t.Errorf("read-only workspace duplicate = %d, want 403 (body: %s)", got.Code, got.Body)
	}
	// The tenant key's own duplicate still copies the whole map.
	whole := server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+fixture.salesA+"/duplicate", acme, map[string]any{}, http.StatusCreated)
	if got := metadataOf(t, whole); got["acme:takesOverReply"] != "true" {
		t.Errorf("tenant key duplicate's metadata = %v, want the source's whole map", got)
	}
}

// Editing, running and every other surface stay with a workflow session the
// host mints per workflow, even on a workflow inside the folder.
func TestAWorkspaceSessionCannotEditRunOrReachAnythingElse(t *testing.T) {
	fixture := newWorkspaceFixture(t)
	server := fixture.server
	token := workspaceToken(t, server, fixture.acme, "sales", "workflow:read", "workflow:write")
	inFolder := "/api/v1/workflows/" + fixture.salesA

	for _, request := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, inFolder, taggedDraftBody("Edited")},
		{http.MethodDelete, inFolder, nil},
		{http.MethodPost, inFolder + "/run", map[string]any{}},
		{http.MethodPost, inFolder + "/activate", nil},
		{http.MethodPut, inFolder + "/metadata", map[string]any{"metadata": map[string]string{"folder": "support"}}},
		{http.MethodGet, inFolder + "/versions", nil},
		{http.MethodPost, "/api/v1/workflows/import-all", map[string]any{}},
		{http.MethodPost, "/api/v1/workflows/import", map[string]any{}},
		{http.MethodGet, "/api/v1/executions", nil},
		{http.MethodGet, "/api/v1/executions?workflowId=" + fixture.salesA, nil},
		{http.MethodGet, "/api/v1/credentials", nil},
		{http.MethodGet, "/api/v1/node-types", nil},
		{http.MethodGet, "/api/v1/datastores", nil},
		{http.MethodGet, "/api/v1/variables", nil},
	} {
		got := embedRequest(t, server.handler, token, request.method, request.path, request.body)
		if got.Code != http.StatusForbidden {
			t.Errorf("workspace %s %s = %d, want 403 (body: %s)", request.method, request.path, got.Code, got.Body)
		}
	}
	// And nothing changed: the folder workflow is as the host left it.
	stored := server.callJSON(t, http.MethodGet, inFolder, fixture.acme, nil, http.StatusOK)
	if stored["name"] != "Sales A" || metadataOf(t, stored)["folder"] != "sales" {
		t.Errorf("folder workflow after the refusals = %v", stored)
	}
}
