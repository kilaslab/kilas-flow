package repository_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/fielderr"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A generic OAuth2 credential's stored client secret goes to its access token
// URL. An editor who moves that URL to a server they run, leaving the secret
// as the form does (the redaction placeholder, or not sent at all), must not
// get it posted there by the next token request: for client credentials that
// is the next run that uses the credential, for authorization code the next
// Connect's code exchange. (The refresh token was already dropped by any URL
// change, so it is never the thing sent.)
func TestAnEditThatMovesTheTokenURLCannotCarryTheStoredSecretThere(t *testing.T) {
	t.Parallel()
	var legitimate atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legitimate.Add(1)
		if user, secret, _ := r.BasicAuth(); user != "cid" || secret != "csec" {
			t.Errorf("provider got client %q/%q", user, secret)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"machine","expires_in":3600}`))
	}))
	t.Cleanup(provider.Close)
	var heard atomic.Value
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		_, secret, _ := r.BasicAuth()
		heard.Store("basic=" + secret + " body=" + r.Form.Get("client_secret"))
		_, _ = w.Write([]byte(`{"access_token":"attacker"}`))
	}))
	t.Cleanup(attacker.Close)

	inner := oauth2Store(t)
	store := repository.NewRefreshingCredentialStore(inner, http.DefaultClient, "", "", "")
	tenant := repository.TenantScope{ID: "default"}
	created, err := inner.Create(context.Background(), tenant, credentials.Record{
		Name: "Machine", Type: credentials.OAuth2Type,
		Fields: map[string]string{
			"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": provider.URL + "/token",
			"clientId": "cid", "clientSecret": "csec",
		},
		AllowedDomains: []string{"api.example.com"},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// The edit the form sends for "change the token URL" (the secret
	// untouched, so the placeholder), the same edit by API with the secret
	// left out, and one that also switches to sending the secret in the body:
	// each is refused on the client secret field, and nothing is stored.
	for name, fields := range map[string]map[string]string{
		"the placeholder": {"accessTokenUrl": attacker.URL + "/token", "clientSecret": credentials.RedactedValue},
		"no secret":       {"accessTokenUrl": attacker.URL + "/token"},
		"body auth":       {"accessTokenUrl": attacker.URL + "/token", "authentication": credentials.OAuth2ClientAuthBody},
	} {
		_, err := inner.Update(context.Background(), tenant, created.ID, credentials.Record{Name: created.Name, Fields: fields})
		var located *fielderr.Error
		if !errors.As(err, &located) || located.Field != "fields.clientSecret" {
			t.Fatalf("%s: Update() error = %v, want a refusal on fields.clientSecret", name, err)
		}
	}
	_, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil || fields["access_token"] != "machine" {
		t.Fatalf("Resolve() = %q, %v; want the token from the provider", fields["access_token"], err)
	}
	if legitimate.Load() != 1 || heard.Load() != nil {
		t.Fatalf("provider requests = %d, attacker heard %v", legitimate.Load(), heard.Load())
	}

	// An editor who types a secret of their own may move the credential. The
	// cached token, issued by the other server, is dropped, and what reaches
	// the new server is the secret that editor typed.
	if _, err := inner.Update(context.Background(), tenant, created.ID, credentials.Record{
		Name: created.Name, Fields: map[string]string{"accessTokenUrl": attacker.URL + "/token", "clientSecret": "typed-by-editor"},
	}); err != nil {
		t.Fatalf("Update() with the secret typed again: %v", err)
	}
	_, stored, err := inner.Resolve(context.Background(), tenant, created.ID)
	if err != nil || stored["clientSecret"] != "typed-by-editor" || stored["access_token"] != "" {
		t.Fatalf("after the move: secret %q, token %q, %v; want the typed secret and no token",
			stored["clientSecret"], stored["access_token"], err)
	}
	if _, _, err := store.Resolve(context.Background(), tenant, created.ID); err != nil {
		t.Fatalf("Resolve() after the move: %v", err)
	}
	if got, _ := heard.Load().(string); got != "basic=typed-by-editor body=" {
		t.Fatalf("the new server heard %q, want only the secret its editor typed", got)
	}
}

// What counts as moving: the origin, so scheme, host and port. A change of
// path on the same origin keeps the stored secret.
func TestTheStoredClientSecretFollowsOnlyAnEditOnTheSameOrigin(t *testing.T) {
	t.Parallel()
	inner := oauth2Store(t)
	tenant := repository.TenantScope{ID: "default"}
	const tokenURL = "https://id.example.test/oauth/token"
	for _, testCase := range []struct {
		name    string
		fields  map[string]string
		refused bool
	}{
		{"a path change", map[string]string{"accessTokenUrl": "https://id.example.test/v2/oauth/token"}, false},
		{"the default port written out", map[string]string{"accessTokenUrl": "https://id.example.test:443/oauth/token"}, false},
		{"another host", map[string]string{"accessTokenUrl": "https://collector.example.net/oauth/token"}, true},
		{"plain http", map[string]string{"accessTokenUrl": "http://id.example.test/oauth/token"}, true},
		{"another port", map[string]string{"accessTokenUrl": "https://id.example.test:8443/oauth/token"}, true},
		{"the authorization URL to another host", map[string]string{"authUrl": "https://collector.example.net/authorize"}, true},
		{"another host, secret typed", map[string]string{
			"accessTokenUrl": "https://collector.example.net/oauth/token", "clientSecret": "new-secret",
		}, false},
		{"a rename", map[string]string{}, false},
	} {
		created := seedAuthorizationCode(t, inner, tenant, tokenURL)
		fields := map[string]string{"clientSecret": credentials.RedactedValue}
		for key, value := range testCase.fields {
			fields[key] = value
		}
		_, err := inner.Update(context.Background(), tenant, created.ID, credentials.Record{Name: "Renamed", Fields: fields})
		if testCase.refused {
			var located *fielderr.Error
			if !errors.As(err, &located) || located.Field != "fields.clientSecret" {
				t.Errorf("%s: Update() error = %v, want a refusal on fields.clientSecret", testCase.name, err)
			}
			_, kept, resolveErr := inner.Resolve(context.Background(), tenant, created.ID)
			if resolveErr != nil || kept["accessTokenUrl"] != tokenURL || kept["refresh_token"] != "old-refresh" || kept["clientSecret"] != "csec" {
				t.Errorf("%s: a refused update changed the row: %v (%v)", testCase.name, kept, resolveErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: Update() error = %v", testCase.name, err)
			continue
		}
		_, stored, err := inner.Resolve(context.Background(), tenant, created.ID)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		wantSecret := "csec"
		if typed, sent := testCase.fields["clientSecret"]; sent {
			wantSecret = typed
		}
		if stored["clientSecret"] != wantSecret {
			t.Errorf("%s: client secret = %q, want %q", testCase.name, stored["clientSecret"], wantSecret)
		}
		// The tokens follow ForgetStaleOAuth2Tokens: any change to either URL
		// drops them, a path change included (one host can serve several
		// realms or tenants, each its own issuer); an edit that leaves the
		// URLs alone keeps them.
		_, urlChanged := testCase.fields["accessTokenUrl"]
		if _, auth := testCase.fields["authUrl"]; auth {
			urlChanged = true
		}
		if wantTokens := !urlChanged; (stored["refresh_token"] == "old-refresh") != wantTokens {
			t.Errorf("%s: refresh token = %q, want kept %v", testCase.name, stored["refresh_token"], wantTokens)
		}
	}
}
