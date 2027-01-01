package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/embed"
)

// A workspace session (FEAT-7t0xks) holds workflow scopes and no bound
// workflow. The shared table reads an empty bound workflow as "any workflow of
// the tenant", so these tests pin that the session never reaches it: the four
// routes of its own table open with the scope each needs, and everything else
// — every route a workflow session or an unbound key may use included — is
// refused.

func workspaceSession(scopes ...embed.Scope) embed.Session {
	return embed.Session{
		ID: "es_3", TenantID: "tenant-a", Workspace: &embed.Workspace{Key: "folder", Value: "sales"},
		Scopes: scopes, Origin: "https://host.example",
	}
}

func TestAWorkspaceSessionReachesItsFourRoutesWithTheirScopes(t *testing.T) {
	t.Parallel()
	read := workspaceSession(embed.ScopeRead)
	write := workspaceSession(embed.ScopeWrite)
	for _, test := range []struct {
		session embed.Session
		method  string
		path    string
		want    int
		detail  string
	}{
		{read, http.MethodGet, "/api/v1/workflows", 0, ""},
		{read, http.MethodGet, "/api/v1/workflows?metadata=folder=sales&tag=x", 0, ""},
		{read, http.MethodGet, "/api/v1/workflows/wf_any", 0, ""},
		{read, http.MethodPost, "/api/v1/workflows", http.StatusForbidden, "This embed session is read-only."},
		{read, http.MethodPost, "/api/v1/workflows/wf_any/duplicate", http.StatusForbidden, "This embed session is read-only."},
		// Write carries read, as it does on every embed session.
		{write, http.MethodGet, "/api/v1/workflows", 0, ""},
		{write, http.MethodGet, "/api/v1/workflows/wf_any", 0, ""},
		{write, http.MethodPost, "/api/v1/workflows", 0, ""},
		{write, http.MethodPost, "/api/v1/workflows/wf_any/duplicate", 0, ""},
	} {
		status, detail := EmbedPermit(test.session, httptest.NewRequest(test.method, test.path, nil))
		if status != test.want || detail != test.detail {
			t.Errorf("%v %s %s = %d %q, want %d %q", test.session.Scopes, test.method, test.path, status, detail, test.want, test.detail)
		}
	}
}

func TestAWorkspaceSessionIsRefusedEverythingElse(t *testing.T) {
	t.Parallel()
	session := workspaceSession(embed.ScopeRead, embed.ScopeWrite)
	const outside = "This embed session is a workspace session: it may list, read, create and duplicate the workflows in its folder, and nothing else."
	for _, test := range []struct {
		method, path, want string
	}{
		// The folder's workflows are read and copied here, never changed.
		{http.MethodPut, "/api/v1/workflows/wf_any", outside},
		{http.MethodDelete, "/api/v1/workflows/wf_any", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/run", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/run-draft", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/activate", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/deactivate", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/versions/ver_1/publish", outside},
		{http.MethodPost, "/api/v1/workflows/wf_any/versions/ver_1/restore", outside},
		{http.MethodGet, "/api/v1/workflows/wf_any/versions", outside},
		{http.MethodGet, "/api/v1/workflows/wf_any/webhooks", outside},
		{http.MethodGet, "/api/v1/workflows/wf_any/contract", outside},
		{http.MethodGet, "/api/v1/workflows/wf_any/duplicate", outside},
		{http.MethodPost, "/api/v1/workflows/validate", outside},
		{http.MethodPost, "/api/v1/workflows/convert", outside},
		{http.MethodDelete, "/api/v1/workflows", outside},
		{http.MethodGet, "/api/v1/workflows/", outside},
		{http.MethodPost, "/api/v1/workflows/import-all", "This embed session cannot import workflows."},
		{http.MethodPost, "/api/v1/workflows/import", "This embed session cannot import workflows."},
		{http.MethodPut, "/api/v1/workflows/wf_any/metadata", "This embed session cannot set host metadata."},
		// The routes a workflow session or an unbound key may use, and an
		// empty bound workflow would otherwise have opened.
		{http.MethodGet, "/api/v1/executions", outside},
		{http.MethodGet, "/api/v1/executions?workflowId=wf_any", outside},
		{http.MethodGet, "/api/v1/executions/ex_1", outside},
		{http.MethodGet, "/api/v1/node-types", outside},
		{http.MethodGet, "/api/v1/credential-types", outside},
		{http.MethodGet, "/api/v1/credentials", outside},
		{http.MethodGet, "/api/v1/datastores", outside},
		{http.MethodGet, "/api/v1/datastores/ds_1/rows", outside},
		{http.MethodGet, "/api/v1/schedules", outside},
		{http.MethodGet, "/api/v1/variables", outside},
		{http.MethodGet, "/api/v1/overview", outside},
		{http.MethodGet, "/api/v1/usage", outside},
		{http.MethodGet, "/api/v1/endpoints", outside},
		{http.MethodGet, "/api/v1/endpoints/openapi.json", outside},
		{http.MethodGet, "/api/v1/endpoints/stats", outside},
		{http.MethodGet, "/api/v1/endpoints/requests", outside},
		{http.MethodGet, "/api/v1/endpoint-keys", outside},
		{http.MethodDelete, "/api/v1/endpoint-keys/epk_1", outside},
		{http.MethodGet, "/api/v1/notifications/deliveries", outside},
		{http.MethodPost, "/api/v1/resume/tok_1", outside},
		{http.MethodPost, "/api/v1/embed-sessions", outside},
		{http.MethodPost, "/api/v1/events", outside},
		{http.MethodGet, "/api/v1/auth/me", outside},
	} {
		status, detail := EmbedPermit(session, httptest.NewRequest(test.method, test.path, nil))
		if status != http.StatusForbidden || detail != test.want {
			t.Errorf("%s %s = %d %q, want 403 %q", test.method, test.path, status, detail, test.want)
		}
	}
}

// The new table must not have moved the other subjects: a workflow session is
// still refused the list and the create, and an unbound scoped key still lists.
func TestTheWorkspaceTableLeavesOtherSubjectsAlone(t *testing.T) {
	t.Parallel()
	session := workflowSession(embed.ScopeRead, embed.ScopeWrite)
	for _, test := range []struct{ method, path, want string }{
		{http.MethodGet, "/api/v1/workflows", "This embed session cannot list workflows."},
		{http.MethodPost, "/api/v1/workflows", "This embed session cannot list workflows."},
		{http.MethodPost, "/api/v1/workflows/wf_1/duplicate", "This embed session cannot duplicate workflows."},
	} {
		status, detail := EmbedPermit(session, httptest.NewRequest(test.method, test.path, nil))
		if status != http.StatusForbidden || detail != test.want {
			t.Errorf("workflow session %s %s = %d %q, want 403 %q", test.method, test.path, status, detail, test.want)
		}
	}
	if _, workspace := (keySubject{}).BoundWorkspace(); workspace {
		t.Error("a scoped key reports a workspace")
	}
	if _, workspace := (sessionSubject{session: workflowSession(embed.ScopeRead)}).BoundWorkspace(); workspace {
		t.Error("a workflow session reports a workspace")
	}
}

// EmbedAuth enforces the workspace table's answer, sentence and all.
func TestEmbedAuthEnforcesTheWorkspaceTable(t *testing.T) {
	t.Parallel()
	session := workspaceSession(embed.ScopeRead)
	for _, test := range []struct {
		method, path string
		reach        bool
	}{
		{http.MethodGet, "/api/v1/workflows", true},
		{http.MethodPost, "/api/v1/workflows", false},
		{http.MethodGet, "/api/v1/executions", false},
	} {
		request := httptest.NewRequest(test.method, test.path, nil)
		request.Header.Set("X-KilasFlow-Embed", "kfe1.token")
		request.Header.Set("Origin", "https://host.example")
		reached := false
		var seen embed.Session
		handler := EmbedAuth(fixedVerifier{session: session}, "")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached = true
			seen, _ = EmbedSessionFrom(r.Context())
		}))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if reached != test.reach {
			t.Errorf("%s %s reached the handler = %t, want %t (status %d)", test.method, test.path, reached, test.reach, recorder.Code)
		}
		if reached && (seen.Workspace == nil || seen.Workspace.Value != "sales") {
			t.Errorf("%s %s handler saw session %+v, want the workspace session", test.method, test.path, seen)
		}
		if !reached && (recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "This embed session")) {
			t.Errorf("%s %s = %d %s, want a 403 in the session's words", test.method, test.path, recorder.Code, recorder.Body)
		}
	}
}
