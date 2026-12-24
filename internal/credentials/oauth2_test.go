package credentials_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
)

// The generic OAuth2 credential (FEAT-c81kp3). Every token endpoint here is an
// httptest server: nothing calls a real provider.

func oauth2TokenServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(answer))
	t.Cleanup(server.Close)
	return server
}

func TestOAuth2ClientCredentialsSendsTheClientAsBasicAuthByDefault(t *testing.T) {
	t.Parallel()
	var gotAuth string
	var gotForm url.Values
	server := oauth2TokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = r.ParseForm()
		gotForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","token_type":"Bearer","expires_in":3600}`))
	})
	client, err := credentials.OAuth2ClientFrom(map[string]string{
		"grantType": "clientCredentials", "accessTokenUrl": server.URL, "clientId": "id:1", "clientSecret": "s&cret",
	})
	if err != nil {
		t.Fatalf("OAuth2ClientFrom() error = %v", err)
	}
	fields, err := credentials.ClientCredentialsToken(context.Background(), server.Client(), nil, client, "read write")
	if err != nil {
		t.Fatalf("ClientCredentialsToken() error = %v", err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape("id:1")+":"+url.QueryEscape("s&cret")))
	if gotAuth != want {
		t.Fatalf("Authorization = %q, want %q", gotAuth, want)
	}
	if gotForm.Get("grant_type") != "client_credentials" || gotForm.Get("scope") != "read write" {
		t.Fatalf("form = %v", gotForm)
	}
	if gotForm.Has("client_secret") || gotForm.Has("client_id") {
		t.Fatalf("header auth also put the client in the body: %v", gotForm)
	}
	if fields["access_token"] != "at-1" || fields["expiry"] == "" {
		t.Fatalf("fields = %v", fields)
	}
	if _, wroteScope := fields["scope"]; wroteScope {
		t.Fatal("a generic credential's scope is its owner's, and a token answer must not rewrite it")
	}
}

func TestOAuth2BodyClientAuthPutsTheClientInTheForm(t *testing.T) {
	t.Parallel()
	server := oauth2TokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Header.Get("Authorization") != "" || r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "csec" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		// GitHub's form-encoded answer.
		w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
		_, _ = w.Write([]byte("access_token=at-2&token_type=bearer&refresh_token=rt-2"))
	})
	client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid", ClientSecret: "csec", ClientAuth: credentials.OAuth2ClientAuthBody}
	fields, err := credentials.RefreshOAuth2Token(context.Background(), server.Client(), nil, client, "rt-1")
	if err != nil {
		t.Fatalf("RefreshOAuth2Token() error = %v", err)
	}
	if fields["access_token"] != "at-2" || fields["refresh_token"] != "rt-2" {
		t.Fatalf("fields = %v", fields)
	}
	if fields["expiry"] != "" {
		t.Fatalf("a token with no lifetime must clear the expiry, got %q", fields["expiry"])
	}
}

func TestOAuth2TokenErrorsNeverCarryTheAnswerOrTheSecret(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(http.ResponseWriter){
		"refused with a code": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"leaked csec-value rt-value"}`))
		},
		"refused with prose": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"csec-value said no"}`))
		},
		"200 carrying an error": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"error":"bad_verification_code","error_description":"rt-value"}`))
		},
		"not a token": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`<html>csec-value rt-value</html>`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := oauth2TokenServer(t, func(w http.ResponseWriter, _ *http.Request) { answer(w) })
			client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid", ClientSecret: "csec-value"}
			_, err := credentials.RefreshOAuth2Token(context.Background(), server.Client(), nil, client, "rt-value")
			if err == nil {
				t.Fatal("want an error")
			}
			for _, secret := range []string{"csec-value", "rt-value", "leaked", "said no", "html"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error %q repeats %q", err, secret)
				}
			}
		})
	}
}

func TestOAuth2TokenRequestRefusesANonBearerToken(t *testing.T) {
	t.Parallel()
	server := oauth2TokenServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","token_type":"mac"}`))
	})
	client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid", ClientSecret: "s"}
	if _, err := credentials.ClientCredentialsToken(context.Background(), server.Client(), nil, client, ""); err == nil {
		t.Fatal("want a mac token refused")
	}
}

func TestOAuth2TokenURLGoesThroughTheEgressCheck(t *testing.T) {
	t.Parallel()
	called := false
	server := oauth2TokenServer(t, func(http.ResponseWriter, *http.Request) { called = true })
	refused := errors.New("host not allowed")
	client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid", ClientSecret: "s"}
	_, err := credentials.ClientCredentialsToken(context.Background(), server.Client(), func(*url.URL) error { return refused }, client, "")
	if !errors.Is(err, refused) || called {
		t.Fatalf("error = %v, called = %v; want the check to refuse before anything is sent", err, called)
	}
	client.TokenURL = "file:///etc/passwd"
	if _, err := credentials.ClientCredentialsToken(context.Background(), server.Client(), nil, client, ""); err == nil {
		t.Fatal("want a non-http token URL refused")
	}
}

func TestOAuth2AuthorizeURLBindsTheSignInAndKeepsExtraParameters(t *testing.T) {
	t.Parallel()
	fields := map[string]string{
		"authUrl": "https://id.example.com/authorize?tenant=a", "clientId": "cid", "scope": "openid email",
		"authQueryParameters": "prompt=consent&access_type=offline",
	}
	var checked string
	raw, err := credentials.OAuth2AuthorizeURL(fields, "https://app.test/oauth/callback", "state-1", "challenge-1", func(target *url.URL) error {
		checked = target.Host
		return nil
	})
	if err != nil {
		t.Fatalf("OAuth2AuthorizeURL() error = %v", err)
	}
	if checked != "id.example.com" {
		t.Fatalf("check saw %q", checked)
	}
	parsed, _ := url.Parse(raw)
	query := parsed.Query()
	for key, want := range map[string]string{
		"tenant": "a", "prompt": "consent", "access_type": "offline", "client_id": "cid", "response_type": "code",
		"redirect_uri": "https://app.test/oauth/callback", "scope": "openid email", "state": "state-1",
		"code_challenge": "challenge-1", "code_challenge_method": "S256",
	} {
		if got := query.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	for _, reserved := range []string{"state=mine", "redirect_uri=https://evil.example", "code_challenge=x", "Client_ID=x"} {
		fields["authQueryParameters"] = reserved
		if _, err := credentials.OAuth2AuthorizeURL(fields, "https://app.test/cb", "s", "c", nil); err == nil {
			t.Errorf("authQueryParameters %q was allowed to replace a parameter that binds the sign-in", reserved)
		}
	}
	fields["authQueryParameters"] = ""
	for _, scheme := range []string{"javascript:alert(1)//x", "data:text/html,x", "ftp://id.example.com/"} {
		fields["authUrl"] = scheme
		if _, err := credentials.OAuth2AuthorizeURL(fields, "https://app.test/cb", "s", "c", nil); err == nil {
			t.Errorf("authUrl %q was accepted", scheme)
		}
	}
}

func TestOAuth2ClientNeedsASecretExceptForPKCE(t *testing.T) {
	t.Parallel()
	base := map[string]string{"accessTokenUrl": "https://id.example.com/token", "clientId": "cid"}
	if _, err := credentials.OAuth2ClientFrom(base); err == nil {
		t.Fatal("an authorization-code client with no secret must be refused")
	}
	base["grantType"] = credentials.OAuth2GrantPKCE
	if _, err := credentials.OAuth2ClientFrom(base); err != nil {
		t.Fatalf("a PKCE client is public: %v", err)
	}
}

func TestOAuth2PublicClientIdentifiesItselfInTheBody(t *testing.T) {
	t.Parallel()
	server := oauth2TokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Header.Get("Authorization") != "" || r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("code_verifier") != "v" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprint(w, `{"access_token":"at","refresh_token":"rt","expires_in":"60"}`)
	})
	client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid"}
	fields, err := credentials.ExchangeOAuth2Code(context.Background(), server.Client(), nil, client, "https://app.test/cb", "code", "v")
	if err != nil || fields["refresh_token"] != "rt" {
		t.Fatalf("ExchangeOAuth2Code() = %v, %v", fields, err)
	}
	if _, err := credentials.ExchangeOAuth2Code(context.Background(), server.Client(), nil, client, "https://app.test/cb", "code", ""); err == nil {
		t.Fatal("an exchange with no verifier must be refused")
	}
}

func TestOAuth2NeedsTokenByGrant(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	machine := map[string]string{"grantType": credentials.OAuth2GrantClientCredentials}
	if !credentials.OAuth2NeedsToken(machine, now) {
		t.Fatal("a client-credentials credential with no token needs one")
	}
	machine["access_token"] = "at"
	if credentials.OAuth2NeedsToken(machine, now) {
		t.Fatal("a token with no expiry is kept until the credential changes")
	}
	machine["expiry"] = now.Add(time.Minute).Format(time.RFC3339)
	if !credentials.OAuth2NeedsToken(machine, now) {
		t.Fatal("a token about to expire needs replacing")
	}
	machine["expiry"] = now.Add(time.Hour).Format(time.RFC3339)
	if credentials.OAuth2NeedsToken(machine, now) {
		t.Fatal("a fresh token is reused")
	}
}

func TestForgetStaleOAuth2TokensWhenTheServerOrClientChanges(t *testing.T) {
	t.Parallel()
	stored := map[string]string{
		"accessTokenUrl": "https://a.example/token", "clientId": "cid", "scope": "read",
		"access_token": "at", "refresh_token": "rt", "expiry": "2026-12-15T12:00:00Z",
	}
	for _, change := range []string{"accessTokenUrl", "clientId", "scope", "authUrl", "grantType"} {
		merged := map[string]string{}
		for key, value := range stored {
			merged[key] = value
		}
		merged[change] = "changed"
		credentials.ForgetStaleOAuth2Tokens(credentials.OAuth2Type, stored, merged)
		if merged["access_token"] != "" || merged["refresh_token"] != "" || merged["expiry"] != "" {
			t.Errorf("changing %s kept the tokens: %v", change, merged)
		}
	}
	merged := map[string]string{}
	for key, value := range stored {
		merged[key] = value
	}
	merged["clientSecret"] = "rotated"
	merged["authentication"] = "body"
	credentials.ForgetStaleOAuth2Tokens(credentials.OAuth2Type, stored, merged)
	if merged["refresh_token"] != "rt" {
		t.Fatal("rotating the secret does not change who issued the tokens")
	}
}

func TestApplyRefusesAnOAuthCredentialWithNoToken(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodGet, "https://api.example.com/", nil)
	err := credentials.Apply(request, credentials.OAuth2Type, map[string]string{"clientId": "cid"})
	if err == nil || !strings.Contains(err.Error(), "Connect") {
		t.Fatalf("Apply() error = %v, want it to say to press Connect", err)
	}
	if request.Header.Get("Authorization") != "" {
		t.Fatal("an empty bearer token was sent")
	}
	if err := credentials.Apply(request, credentials.OAuth2Type, map[string]string{"access_token": "at"}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer at" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestOAuth2CredentialHasNoDefaultDomains(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get(credentials.OAuth2Type)
	if !found {
		t.Fatal("oAuth2Api is not registered")
	}
	// The endpoints are the owner's own, so no host can be assumed: like
	// httpHeaderAuth, it is unscoped until the owner names its domains.
	if len(registered.DefaultDomains) != 0 || registered.DefaultDomainsFrom != "" {
		t.Fatalf("default domains = %v", registered.DefaultDomains)
	}
	for _, secret := range []string{"clientSecret", "access_token", "refresh_token"} {
		if !contains(registered.Secrets, secret) {
			t.Errorf("%s is not a secret", secret)
		}
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// The authorization URL is the credential's own text, so it may carry the
// parameters that bind a sign-in itself. They are replaced, never kept beside
// the server's: a provider reading the first state or redirect_uri would
// otherwise send the code where the URL's author chose, in the implicit flow.
func TestOAuth2AuthorizeURLReplacesBindingParametersTheURLCarries(t *testing.T) {
	t.Parallel()
	raw, err := credentials.OAuth2AuthorizeURL(map[string]string{
		"authUrl": "https://id.example.com/authorize?state=evil&redirect_uri=https://evil.example/cb&response_type=token" +
			"&code_challenge=attacker&code_challenge_method=plain&client_id=other&scope=admin#fragment",
		"clientId": "cid",
	}, "https://app.test/cb", "state-1", "challenge-1", nil)
	if err != nil {
		t.Fatalf("OAuth2AuthorizeURL() error = %v", err)
	}
	parsed, _ := url.Parse(raw)
	query := parsed.Query()
	for key, want := range map[string]string{
		"state": "state-1", "redirect_uri": "https://app.test/cb", "response_type": "code",
		"code_challenge": "challenge-1", "code_challenge_method": "S256", "client_id": "cid",
	} {
		if got := query[key]; len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want only %q", key, got, want)
		}
	}
	if _, kept := query["scope"]; kept {
		t.Errorf("scope = %q, want the URL's own scope dropped when the credential names none", query["scope"])
	}
	if parsed.Fragment != "" {
		t.Errorf("fragment = %q, want none", parsed.Fragment)
	}
}

// A token endpoint that is down says nothing about the credential, so what a
// trigger shows is not that it has to be connected again.
func TestOAuth2TokenEndpointThatIsBusyIsNamed(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]triggerproblem.Code{
		http.StatusServiceUnavailable: triggerproblem.ServiceError,
		http.StatusTooManyRequests:    triggerproblem.RateLimited,
		http.StatusBadRequest:         triggerproblem.Other,
	} {
		server := oauth2TokenServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		client := credentials.OAuth2Client{TokenURL: server.URL, ClientID: "cid", ClientSecret: "s"}
		if _, err := credentials.RefreshOAuth2Token(context.Background(), server.Client(), nil, client, "rt"); triggerproblem.Of(err) != want {
			t.Errorf("%d: Of(%v) = %q, want %q", status, err, triggerproblem.Of(err), want)
		}
	}
}
