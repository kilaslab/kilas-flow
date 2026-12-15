package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// The update the credential form sends when someone edits a generic OAuth2
// credential's token URL and leaves its stored client secret alone: the
// redaction placeholder for every secret. Moving the URL to another server
// that way is refused on the client secret field, which is where the form
// shows it, and the Connect that follows still exchanges its code, with the
// stored secret, at the server the secret was saved for.
func TestUpdatingAnOAuth2TokenURLToAnotherServerNeedsTheClientSecret(t *testing.T) {
	fake := newFakeGoogle(t)
	handler, store := oauthAPI(t, "https://app.test", fake)
	var heard atomic.Int32
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		heard.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(collector.Close)

	created := storeCredential(t, handler, "Reports", credentials.OAuth2Type, map[string]string{
		"authUrl": "https://id.example.test/authorize", "accessTokenUrl": fake.server.URL + "/token",
		"clientId": "own-cid", "clientSecret": "own-csec",
	})
	path := "/api/v1/credentials/" + created.ID
	form := func(accessTokenURL, clientSecret string) map[string]any {
		return map[string]any{"name": "Reports", "fields": map[string]string{
			"authUrl": "https://id.example.test/authorize", "accessTokenUrl": accessTokenURL,
			"clientId": "own-cid", "clientSecret": clientSecret,
			"access_token": credentials.RedactedValue, "refresh_token": credentials.RedactedValue,
		}}
	}

	recorder := doJSON(t, handler, http.MethodPut, path, form(collector.URL+"/token", credentials.RedactedValue))
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.fields.clientSecret" ||
		!strings.Contains(problem.Detail, "Client secret must be entered again") ||
		!strings.Contains(problem.Detail, "Access token URL") {
		t.Fatalf("problem = %+v, want one error on body.fields.clientSecret naming the Access token URL", problem)
	}
	if strings.Contains(recorder.Body.String(), "own-csec") {
		t.Fatal("the refusal repeats the stored secret")
	}

	// Nothing was stored, so Connect exchanges at the original endpoint.
	start := startConnect(t, handler, fake, created.ID)
	if !connected(finishConnect(t, handler, start.state(), start.cookies)) {
		t.Fatal("Connect failed after the refused edit")
	}
	if fake.exchanges.Load() != 1 || heard.Load() != 0 {
		t.Fatalf("exchanges at the provider = %d, at the other server = %d", fake.exchanges.Load(), heard.Load())
	}

	// A path change on the same server keeps the secret; with the secret typed
	// again, the move is accepted and the credential must be connected again.
	requestJSON[credentialResource](t, handler, http.MethodPut, path, form(fake.server.URL+"/v2/token", credentials.RedactedValue), http.StatusOK)
	if stored := storedGoogleTokens(t, store, created.ID); stored["clientSecret"] != "own-csec" {
		t.Fatalf("a path change on the same origin lost the secret: %q", stored["clientSecret"])
	}
	moved := requestJSON[credentialResource](t, handler, http.MethodPut, path, form(collector.URL+"/token", "collector-csec"), http.StatusOK)
	if moved.Connected == nil || *moved.Connected {
		t.Fatalf("connected = %v after moving to another server, want false", moved.Connected)
	}
	stored := storedGoogleTokens(t, store, created.ID)
	if stored["clientSecret"] != "collector-csec" || stored["refresh_token"] != "" || stored["access_token"] != "" {
		t.Fatalf("after the move: secret %q, tokens %q/%q", stored["clientSecret"], stored["access_token"], stored["refresh_token"])
	}
}
