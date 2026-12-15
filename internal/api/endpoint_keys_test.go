package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Endpoint keys are a workspace's own: minted with the token shown once,
// listed without it, invisible to and unrevocable by another workspace, and
// refused field by field where the form can show it. They are keys for the
// workspace's own API's callers, never for the management API.
func TestEndpointKeysAPI(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", "globex")
	acme, globex := keys["acme"], keys["globex"]

	recorder := server.call(t, http.MethodPost, "/api/v1/endpoint-keys", acme, map[string]any{
		"name": "  partner  ", "endpoints": []any{"get /v1/users/:userId", "GET /v1/users/:id"}, "rateLimitPerMinute": 60,
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create answered %d (body: %s)", recorder.Code, recorder.Body)
	}
	var created map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id, _ := created["id"].(string)
	token, _ := created["token"].(string)
	prefix, _ := created["prefix"].(string)
	if id == "" || !strings.HasPrefix(token, "kfk1_"+prefix+"_") || created["name"] != "partner" {
		t.Fatalf("created = %v", created)
	}
	if location := recorder.Header().Get("Location"); location != "/api/v1/endpoint-keys/"+id {
		t.Errorf("Location = %q, want the key's address", location)
	}
	// The two spellings of one route are one scope entry, in the editor's form.
	if scope, _ := created["endpoints"].([]any); len(scope) != 1 || scope[0] != "GET /v1/users/:userId" {
		t.Errorf("endpoints = %v, want the one normalised entry", created["endpoints"])
	}

	listed := server.callArray(t, "/api/v1/endpoint-keys", acme)
	if len(listed) != 1 {
		t.Fatalf("acme lists %v, want its one key", listed)
	}
	row, _ := listed[0].(map[string]any)
	if _, has := row["token"]; has || row["id"] != id || row["rateLimitPerMinute"] != float64(60) {
		t.Errorf("listed row = %v, want the key without its token", row)
	}
	if body := server.call(t, http.MethodGet, "/api/v1/endpoint-keys", acme, nil).Body.String(); strings.Contains(body, token) {
		t.Errorf("the list carries the secret: %s", body)
	}

	if listed := server.callArray(t, "/api/v1/endpoint-keys", globex); len(listed) != 0 {
		t.Fatalf("globex lists %v, want none of acme's", listed)
	}
	if recorder := server.call(t, http.MethodDelete, "/api/v1/endpoint-keys/"+id, globex, nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("globex revoking acme's key answered %d, want 404", recorder.Code)
	}

	// A caller's key opens the workspace's endpoints, not its management API.
	if recorder := server.call(t, http.MethodGet, "/api/v1/workflows", token, nil); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("an endpoint key on the management API answered %d, want 401", recorder.Code)
	}

	for _, refused := range []struct {
		name     string
		body     map[string]any
		location string
	}{
		{"blank name", map[string]any{"name": "   "}, "body.name"},
		{"unknown method", map[string]any{"name": "x", "endpoints": []any{"TRACE /v1/users"}}, "body.endpoints"},
		{"unversioned path", map[string]any{"name": "x", "endpoints": []any{"GET users"}}, "body.endpoints"},
	} {
		recorder := server.call(t, http.MethodPost, "/api/v1/endpoint-keys", acme, refused.body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: answered %d, want 422 (body: %s)", refused.name, recorder.Code, recorder.Body)
			continue
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) == 0 || !strings.HasPrefix(problem.Errors[0].Location, refused.location) {
			t.Errorf("%s: errors = %+v, want one at %s", refused.name, problem.Errors, refused.location)
		}
	}

	// The schema refuses a negative limit before the store sees it.
	if recorder := server.call(t, http.MethodPost, "/api/v1/endpoint-keys", acme,
		map[string]any{"name": "x", "rateLimitPerMinute": -1}); recorder.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(recorder.Body.String(), `"location":"body.rateLimitPerMinute"`) {
		t.Errorf("negative limit answered %d (body: %s), want 422 at body.rateLimitPerMinute", recorder.Code, recorder.Body)
	}

	if recorder := server.call(t, http.MethodDelete, "/api/v1/endpoint-keys/"+id, acme, nil); recorder.Code != http.StatusNoContent {
		t.Fatalf("revoke answered %d, want 204", recorder.Code)
	}
	if recorder := server.call(t, http.MethodDelete, "/api/v1/endpoint-keys/"+id, acme, nil); recorder.Code != http.StatusNotFound {
		t.Fatalf("revoking twice answered %d, want 404", recorder.Code)
	}
	if listed := server.callArray(t, "/api/v1/endpoint-keys", acme); len(listed) != 0 {
		t.Fatalf("after revoke acme lists %v, want none", listed)
	}
}
