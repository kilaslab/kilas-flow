package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// Variables are a tenant's own: created, listed, renamed and deleted under its
// key, invisible to and untouchable by another tenant, with a duplicate key a
// 409 and a key `$vars` cannot read a 422.
func TestVariablesAPI(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", "globex")
	acme, globex := keys["acme"], keys["globex"]

	created := server.callJSON(t, http.MethodPost, "/api/v1/variables", acme,
		map[string]any{"key": "API_BASE", "value": "https://acme.example"}, http.StatusCreated)
	id, _ := created["id"].(string)
	if id == "" || created["key"] != "API_BASE" || created["value"] != "https://acme.example" {
		t.Fatalf("created = %v", created)
	}

	// Both refusals are about the key, and say so where the settings form reads
	// it: errors[].location names the field. The conflict is the handler's own
	// sentence and starts with the field's label; the 422 is the schema
	// validator's, which the form's own check keeps a dashboard user from
	// meeting.
	for _, refused := range []struct {
		key    string
		status int
		starts string
	}{
		{"API_BASE", http.StatusConflict, "Key is already used"},
		{"API-BASE", http.StatusUnprocessableEntity, ""},
	} {
		recorder := server.call(t, http.MethodPost, "/api/v1/variables", acme, map[string]any{"key": refused.key, "value": "x"})
		if recorder.Code != refused.status {
			t.Fatalf("creating %q answered %d, want %d (body: %s)", refused.key, recorder.Code, refused.status, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.key" || !strings.HasPrefix(problem.Errors[0].Message, refused.starts) {
			t.Errorf("creating %q: errors = %+v, want one at body.key that starts with %q", refused.key, problem.Errors, refused.starts)
		}
	}

	if listed := server.callArray(t, "/api/v1/variables", acme); len(listed) != 1 {
		t.Fatalf("acme lists %v, want its one variable", listed)
	}
	if listed := server.callArray(t, "/api/v1/variables", globex); len(listed) != 0 {
		t.Fatalf("globex lists %v, want none of acme's", listed)
	}

	server.callJSON(t, http.MethodPut, "/api/v1/variables/"+id, globex,
		map[string]any{"key": "API_BASE", "value": "stolen"}, http.StatusNotFound)
	if recorder := server.call(t, http.MethodDelete, "/api/v1/variables/"+id, globex, nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("globex delete answered %d, want 404", recorder.Code)
	}

	updated := server.callJSON(t, http.MethodPut, "/api/v1/variables/"+id, acme,
		map[string]any{"key": "API_URL", "value": "https://acme.example/v2", "stagingValue": "https://test.acme.example"}, http.StatusOK)
	if updated["key"] != "API_URL" || updated["value"] != "https://acme.example/v2" || updated["stagingValue"] != "https://test.acme.example" {
		t.Fatalf("updated = %v", updated)
	}
	if recorder := server.call(t, http.MethodDelete, "/api/v1/variables/"+id, acme, nil); recorder.Code != http.StatusNoContent {
		t.Fatalf("delete answered %d, want 204", recorder.Code)
	}
	if listed := server.callArray(t, "/api/v1/variables", acme); len(listed) != 0 {
		t.Fatalf("after delete acme lists %v, want none", listed)
	}
}
