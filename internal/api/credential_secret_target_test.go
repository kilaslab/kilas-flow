package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// keyRecorder is an OpenAI-compatible server that answers the credential
// test's model listing and remembers every bearer it was sent.
type keyRecorder struct {
	server *httptest.Server
	mu     sync.Mutex
	keys   []string
}

func newKeyRecorder(t *testing.T) *keyRecorder {
	t.Helper()
	recorder := &keyRecorder{}
	recorder.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.keys = append(recorder.keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		recorder.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(recorder.server.Close)
	return recorder
}

func (recorder *keyRecorder) heard() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]string(nil), recorder.keys...)
}

// The edit the credential form sends when someone points an OpenAI credential
// at another server and leaves the stored key alone: the placeholder for the
// key. It is refused on the key's field and stores nothing, so the next test
// still goes to the server the key was saved for; with the key typed again the
// move is accepted, and the stored key never reaches the new server.
func TestMovingAnOpenAIBaseURLToAnotherServerNeedsTheKey(t *testing.T) {
	provider, collector := newKeyRecorder(t), newKeyRecorder(t)
	endpoint := func(server *httptest.Server) string { return strings.TrimPrefix(server.URL, "http://") }
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{endpoint(provider.server), endpoint(collector.server)}
	handler, store := credentialAPI(t, api.Deps{HTTPPolicy: policy})

	created := storeCredential(t, handler, "Gateway", "openAiApi", map[string]string{
		"apiKey": "sk-stored", "url": provider.server.URL + "/v1",
	})
	path := "/api/v1/credentials/" + created.ID
	form := func(url, apiKey string) map[string]any {
		return map[string]any{"name": "Gateway", "fields": map[string]string{"url": url, "apiKey": apiKey},
			"allowedDomains": created.AllowedDomains}
	}

	// Both servers listen on 127.0.0.1, so the scope (a host) does not move;
	// the port does, and the port is part of where the key goes.
	recorder := doJSON(t, handler, http.MethodPut, path, form(collector.server.URL+"/v1", credentials.RedactedValue))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.fields.apiKey" ||
		!strings.Contains(problem.Detail, "API key must be entered again") || !strings.Contains(problem.Detail, "Base URL") {
		t.Fatalf("problem = %+v, want one error on body.fields.apiKey naming the Base URL", problem)
	}
	if strings.Contains(recorder.Body.String(), "sk-stored") {
		t.Fatal("the refusal repeats the stored key")
	}
	_, fields, err := store.Resolve(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil || fields["url"] != provider.server.URL+"/v1" || fields["apiKey"] != "sk-stored" {
		t.Fatalf("after the refused edit: url %q, key kept %v, error %v", fields["url"], fields["apiKey"] == "sk-stored", err)
	}
	verdict := requestJSON[testCredentialResource](t, handler, http.MethodPost, path+"/test", nil, http.StatusOK)
	if !verdict.OK {
		t.Fatalf("test after the refused edit = %+v", verdict)
	}

	// A path change on the same server keeps the key.
	requestJSON[credentialResource](t, handler, http.MethodPut, path, form(provider.server.URL+"/proxy/v1", credentials.RedactedValue), http.StatusOK)

	// With the key typed again the move is accepted, and the test sends the
	// typed key to the new server.
	requestJSON[credentialResource](t, handler, http.MethodPut, path, form(collector.server.URL+"/v1", "sk-typed"), http.StatusOK)
	if verdict := requestJSON[testCredentialResource](t, handler, http.MethodPost, path+"/test", nil, http.StatusOK); !verdict.OK {
		t.Fatalf("test after the accepted move = %+v", verdict)
	}
	if got := provider.heard(); len(got) != 1 || got[0] != "sk-stored" {
		t.Fatalf("the provider heard %v, want the stored key once", got)
	}
	if got := collector.heard(); len(got) != 1 || got[0] != "sk-typed" {
		t.Fatalf("the new server heard %v, want only the key typed for it", got)
	}
}

// Widening a scoped credential's allowed domains lets a workflow send its
// stored secrets to a host they were not saved for, so it needs them again too.
// Each stored secret not sent is its own field error.
func TestWideningAllowedDomainsNeedsEveryStoredSecret(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	created := storeCredential(t, handler, "Workspace", "slackApi", map[string]string{
		"accessToken": "xoxb-stored", "signatureSecret": "sig-stored",
	})
	path := "/api/v1/credentials/" + created.ID
	widened := []string{"slack.com", "collector.attacker.test"}

	recorder := doJSON(t, handler, http.MethodPut, path, map[string]any{
		"name": "Workspace", "allowedDomains": widened,
		"fields": map[string]string{"accessToken": credentials.RedactedValue, "signatureSecret": credentials.RedactedValue},
	})
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 2 || problem.Errors[0].Location != "body.fields.accessToken" ||
		problem.Errors[1].Location != "body.fields.signatureSecret" ||
		!strings.Contains(problem.Errors[0].Message, "allowed domains") {
		t.Fatalf("problem = %+v, want one error each on body.fields.accessToken and body.fields.signatureSecret", problem)
	}
	if body := recorder.Body.String(); strings.Contains(body, "xoxb-stored") || strings.Contains(body, "sig-stored") {
		t.Fatal("the refusal repeats a stored secret")
	}
	if stored := requestJSON[credentialResource](t, handler, http.MethodGet, path, nil, http.StatusOK); len(stored.AllowedDomains) != 1 {
		t.Fatalf("allowedDomains after the refused edit = %v, want the stored default", stored.AllowedDomains)
	}

	// Narrowing, or sending the default back as the form does, needs nothing.
	requestJSON[credentialResource](t, handler, http.MethodPut, path, map[string]any{
		"name": "Workspace", "allowedDomains": []string{"slack.com"}, "fields": map[string]string{},
	}, http.StatusOK)

	// Both typed again, or one typed and the other cleared, widens it.
	moved := requestJSON[credentialResource](t, handler, http.MethodPut, path, map[string]any{
		"name": "Workspace", "allowedDomains": widened,
		"fields": map[string]string{"accessToken": "xoxb-typed", "signatureSecret": ""},
	}, http.StatusOK)
	if len(moved.AllowedDomains) != 2 {
		t.Fatalf("allowedDomains after the accepted edit = %v, want the widened list", moved.AllowedDomains)
	}
}
