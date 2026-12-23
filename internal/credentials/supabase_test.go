package credentials_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Supabase's sign-in against a stand-in for its token endpoint and Management
// API. The Supabase node's use of it is tested in nodes/supabase_oauth_test.go.

func TestSupabaseOAuthIsAConnectTypeHeldToTheManagementAPI(t *testing.T) {
	t.Parallel()
	if !credentials.IsConnectOAuth(credentials.SupabaseOAuthType) || !credentials.IsSupabaseOAuth(credentials.SupabaseOAuthType) {
		t.Fatal("the Supabase account type does not connect through the Connect popup")
	}
	if credentials.IsGoogleOAuth(credentials.SupabaseOAuthType) || credentials.IsMicrosoftOAuth(credentials.SupabaseOAuthType) || credentials.IsSupabaseOAuth("supabaseApi") {
		t.Fatal("the Supabase account type is read as another")
	}
	if scope := credentials.ConnectScope(credentials.SupabaseOAuthType, map[string]string{}); scope != "" {
		t.Errorf("ConnectScope() = %q, want none: the OAuth app holds the permissions", scope)
	}
	record := credentials.Record{Type: credentials.SupabaseOAuthType}
	credentials.ApplyDefaultDomains(&record)
	if !reflect.DeepEqual(record.AllowedDomains, []string{"api.supabase.com"}) {
		t.Fatalf("default domains = %v, want the Management API alone", record.AllowedDomains)
	}
	for _, host := range []string{"abcdefghijklmnopqrst.supabase.co", "supabase.com", "x.api.supabase.com"} {
		if record.AllowsHost(host) {
			t.Errorf("the token may go to %s", host)
		}
	}
	connected, isOAuth := credentials.OAuthConnected(credentials.Record{Type: credentials.SupabaseOAuthType, SetSecrets: []string{"clientSecret", "refresh_token"}})
	if !connected || !isOAuth {
		t.Errorf("OAuthConnected() = %v, %v, want a refresh token to mean connected", connected, isOAuth)
	}
	definition, _ := credentials.Default().Get(credentials.SupabaseOAuthType)
	if definition.SignsAnyRequest() {
		t.Error("any request may be signed with a Supabase account")
	}
}

// Widening where the credential may be sent drops the tokens Connect wrote and
// asks for the client secret again, as it does for a Google type.
func TestWideningASupabaseAccountsDomainsDropsItsTokens(t *testing.T) {
	t.Parallel()
	fields := func() map[string]string {
		return map[string]string{"clientId": "app", "clientSecret": "sba_secret", "access_token": "sbp_token", "refresh_token": "sbr_refresh", "expiry": "2030-01-01T00:00:00Z", "account": "organization acme"}
	}
	before := credentials.Record{Type: credentials.SupabaseOAuthType, Fields: fields(), AllowedDomains: []string{"api.supabase.com"}}
	after := credentials.Record{Type: credentials.SupabaseOAuthType, Fields: fields(), AllowedDomains: []string{"api.supabase.com", "*.supabase.co"}}
	if err := credentials.RequireSecretsOnNewTarget(before, after, map[string]string{}); err == nil || !strings.Contains(err.Error(), "Client secret must be entered again") {
		t.Errorf("widening = %v, want the client secret asked for", err)
	}
	if after.Fields["access_token"] != "" || after.Fields["refresh_token"] != "" {
		t.Errorf("the tokens stayed: %v", after.Fields)
	}
}

func TestSupabaseAuthorizeURLSendsPKCEAndNoScope(t *testing.T) {
	t.Parallel()
	raw := credentials.SupabaseAuthorizeURL("supabase-app", "https://flows.example.test/oauth/callback", "signed-state", "the-challenge")
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "https" || parsed.Host != "api.supabase.com" || parsed.Path != "/v1/oauth/authorize" {
		t.Fatalf("authorize URL = %s, want Supabase's", raw)
	}
	want := url.Values{
		"client_id": {"supabase-app"}, "redirect_uri": {"https://flows.example.test/oauth/callback"}, "response_type": {"code"},
		"state": {"signed-state"}, "code_challenge": {"the-challenge"}, "code_challenge_method": {"S256"},
	}
	if query := parsed.Query(); !reflect.DeepEqual(query, want) {
		t.Errorf("query = %v, want %v", query, want)
	}
}

// Both token requests authenticate the client with HTTP Basic and keep the
// secret out of the body; the refresh keeps a rotated refresh token.
func TestSupabaseTokenRequestsUseBasicAuth(t *testing.T) {
	t.Parallel()
	var forms []url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("supabase-app:sba_secret")) {
			t.Errorf("Authorization = %q, want the client in HTTP Basic", r.Header.Get("Authorization"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		forms = append(forms, r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "sbp_new", "refresh_token": "sbr_new", "token_type": "Bearer", "expires_in": 3600, "scope": "projects:read secrets:read", "project_refs": nil,
		})
	}))
	t.Cleanup(server.Close)
	exchanged, err := credentials.ExchangeSupabaseCode(t.Context(), server.Client(), server.URL, "supabase-app", "sba_secret", "https://r.test/cb", "the-code", "the-verifier")
	if err != nil {
		t.Fatalf("ExchangeSupabaseCode() error = %v", err)
	}
	refreshed, err := credentials.RefreshSupabaseToken(t.Context(), server.Client(), server.URL, "supabase-app", "sba_secret", "sbr_old")
	if err != nil {
		t.Fatalf("RefreshSupabaseToken() error = %v", err)
	}
	for _, fields := range []map[string]string{exchanged, refreshed} {
		if fields["access_token"] != "sbp_new" || fields["refresh_token"] != "sbr_new" || fields["expiry"] == "" || len(fields) != 3 {
			t.Errorf("fields = %v, want the two tokens and their expiry", fields)
		}
	}
	want := []url.Values{
		{"grant_type": {"authorization_code"}, "code": {"the-code"}, "redirect_uri": {"https://r.test/cb"}, "code_verifier": {"the-verifier"}},
		{"grant_type": {"refresh_token"}, "refresh_token": {"sbr_old"}},
	}
	if !reflect.DeepEqual(forms, want) {
		t.Errorf("forms = %v, want %v", forms, want)
	}
	if _, err := credentials.ExchangeSupabaseCode(t.Context(), server.Client(), server.URL, "supabase-app", "sba_secret", "https://r.test/cb", "the-code", " "); err == nil || len(forms) != 2 {
		t.Errorf("an exchange without a verifier = %v after %d requests, want it refused unsent", err, len(forms))
	}
}

// A refused token request names the status and the OAuth error code and none
// of what was sent, and one answered with a redirect to another host is not
// sent there.
func TestSupabaseTokenRefusalsNameNoSecret(t *testing.T) {
	t.Parallel()
	thief := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the token request followed a redirect with Authorization %q", r.Header.Get("Authorization"))
	}))
	t.Cleanup(thief.Close)
	for _, status := range []int{http.StatusBadRequest, http.StatusTemporaryRedirect} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			w.Header().Set("Location", strings.Replace(thief.URL, "127.0.0.1", "localhost", 1))
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","message":"` + r.PostForm.Get("refresh_token") + `"}`))
		}))
		t.Cleanup(server.Close)
		policy := safehttp.DefaultPolicy()
		policy.AllowPrivateNetworks = true
		_, err := credentials.RefreshSupabaseToken(t.Context(), safehttp.NewClient(policy), server.URL, "supabase-app", "sba_secret", "sbr_old")
		if err == nil {
			t.Fatalf("%d: no error", status)
		}
		for _, secret := range []string{"sba_secret", "sbr_old", base64.StdEncoding.EncodeToString([]byte("supabase-app:sba_secret"))} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%d: the error holds a secret: %v", status, err)
			}
		}
	}
}

// The connected account is named after the one organization its projects are
// in, and after nothing when that is not one.
func TestSupabaseAccountIsTheOrganization(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`[{"ref":"abcdefghijklmnopqrst","organization_slug":"acme"},{"ref":"zyxwvutsrqponmlkjihg","organization_slug":"acme"}]`:  "organization acme",
		`[{"id":"abcdefghijklmnopqrst","organization_id":"acme-old"}]`:                                                           "organization acme-old",
		`[{"ref":"abcdefghijklmnopqrst","organization_slug":"acme"},{"ref":"zyxwvutsrqponmlkjihg","organization_slug":"other"}]`: "",
		`[{"ref":"abcdefghijklmnopqrst","organization_slug":"<b>"}]`:                                                             "",
		`[]`: "", `{}`: "",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer sbp_token" {
				t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(body))
		}))
		account, err := credentials.FetchOAuthAccount(t.Context(), server.Client(), credentials.SupabaseOAuthType, server.URL, "sbp_token")
		server.Close()
		if account != want || (err == nil) != (want != "") {
			t.Errorf("%s: account = %q, %v, want %q", body, account, err, want)
		}
	}
}

// The Test button checks both permissions a node needs, and asks for the names
// of a project's keys without the keys.
func TestTheSupabaseAccountTestChecksBothPermissions(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, projects string
		keysStatus     int
		want, wantErr  string
	}{
		{"both", `[{"ref":"zyxwvutsrqponmlkjihg","name":"a","status":"INACTIVE"},{"ref":"abcdefghijklmnopqrst","name":"b","status":"ACTIVE_HEALTHY"}]`, 200, "projects it can see: 2", ""},
		{"no project", `[]`, 500, "projects it can see: 0", ""},
		{"no Secrets permission", `[{"ref":"abcdefghijklmnopqrst","status":"ACTIVE_HEALTHY"}]`, 403, "", "read access to Secrets"},
		{"keys not answered", `[{"ref":"abcdefghijklmnopqrst","status":"ACTIVE_HEALTHY"}]`, 500, "", "answered 500"},
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Host != "api.supabase.com" || r.Header.Get("Authorization") != "Bearer sbp_token":
				t.Errorf("%s: %s signed %q", test.name, r.Host, r.Header.Get("Authorization"))
			case r.URL.RequestURI() == "/v1/projects":
				_, _ = w.Write([]byte(test.projects))
			case r.URL.RequestURI() == "/v1/projects/abcdefghijklmnopqrst/api-keys":
				w.WriteHeader(test.keysStatus)
			default:
				t.Errorf("%s: asked for %s", test.name, r.URL)
			}
		}))
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		transport.TLSClientConfig.ServerName = "example.com"
		record := credentials.Record{Type: credentials.SupabaseOAuthType}
		detail, err := credentials.RunSupabaseTestForTest(t.Context(), record, map[string]string{"access_token": "sbp_token"}, safehttp.DefaultPolicy(), &http.Client{Transport: transport})
		server.Close()
		switch {
		case test.wantErr == "" && (err != nil || !strings.Contains(detail, test.want)):
			t.Errorf("%s: %q, %v, want %q", test.name, detail, err, test.want)
		case test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)):
			t.Errorf("%s: %v, want %q", test.name, err, test.wantErr)
		}
	}

	// RunTest reaches the same test: with no token it says so before it asks
	// anybody.
	definition, _ := credentials.Default().Get(credentials.SupabaseOAuthType)
	_, err := credentials.RunTest(t.Context(), definition, credentials.Record{Type: credentials.SupabaseOAuthType}, map[string]string{}, safehttp.DefaultPolicy())
	if err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("RunTest() without a token = %v", err)
	}
}

// A 429 is waited out as long as Supabase says, never for nothing and never for
// longer than five minutes.
func TestSupabaseRetryAfterStaysWithinBounds(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Duration{
		"": 30 * time.Second, "soon": 30 * time.Second, "NaN": time.Second, "0": time.Second, "-5": time.Second, " 7 ": 7 * time.Second, "1.5": 1500 * time.Millisecond,
		"300": 5 * time.Minute, "301": 5 * time.Minute, "99999999999999999999": 5 * time.Minute, "Inf": 5 * time.Minute,
		"Tue, 01 Dec 2026 10:00:20 GMT": 20 * time.Second, "Tue, 01 Dec 2026 09:00:00 GMT": time.Second, "Wed, 02 Dec 2026 10:00:00 GMT": 5 * time.Minute,
	} {
		if got := credentials.SupabaseRetryAfterForTest(header, now); got != want {
			t.Errorf("Retry-After %q = %s, want %s", header, got, want)
		}
	}
}
