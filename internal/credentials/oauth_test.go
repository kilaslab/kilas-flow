package credentials_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

func TestOAuthStateRoundTripsAndRejectsTampering(t *testing.T) {
	t.Parallel()
	secret := []byte("oauth-signing-key-32-bytes-long!!")
	nonce, err := credentials.NewOAuthNonce()
	if err != nil {
		t.Fatalf("NewOAuthNonce() error = %v", err)
	}
	state, err := credentials.SignOAuthState(secret, credentials.OAuthState{
		TenantID: "ten_1", CredentialID: "cred_1", Origin: "https://app.example.test",
		NonceHash: credentials.OAuthNonceHash(nonce),
	})
	if err != nil {
		t.Fatalf("SignOAuthState() error = %v", err)
	}
	if strings.Contains(state, nonce) {
		t.Fatal("the state carries the nonce itself; it must carry only its hash, since the state travels in a URL")
	}
	parsed, err := credentials.ParseOAuthState(secret, state)
	if err != nil {
		t.Fatalf("ParseOAuthState() error = %v", err)
	}
	if parsed.TenantID != "ten_1" || parsed.CredentialID != "cred_1" || parsed.Origin != "https://app.example.test" {
		t.Fatalf("parsed = %#v", parsed)
	}
	if !parsed.MatchesNonce(nonce) {
		t.Fatal("the state does not match the nonce it was signed with")
	}
	other, _ := credentials.NewOAuthNonce()
	if parsed.MatchesNonce(other) || parsed.MatchesNonce("") {
		t.Fatal("the state matched a nonce it was not signed with")
	}
	if _, err := credentials.ParseOAuthState(secret, state+"x"); err == nil {
		t.Fatal("tampered state was accepted")
	}
	if _, err := credentials.ParseOAuthState([]byte("other-key-32-bytes-long-value!!"), state); err == nil {
		t.Fatal("state signed with another key was accepted")
	}
}

// A state from before the browser binding existed carries no nonce, and with
// no nonce there is nothing to bind it to the browser that started it.
func TestAnOAuthStateWithoutANonceIsRefused(t *testing.T) {
	t.Parallel()
	secret := []byte("oauth-signing-key-32-bytes-long!!")
	state, err := credentials.SignOAuthState(secret, credentials.OAuthState{TenantID: "ten_1", CredentialID: "cred_1"})
	if err != nil {
		t.Fatalf("SignOAuthState() error = %v", err)
	}
	if _, err := credentials.ParseOAuthState(secret, state); err == nil {
		t.Fatal("a state without a nonce was accepted")
	}
}

func TestThePKCEVerifierIsDerivedFromTheNonceAndTheServerKey(t *testing.T) {
	t.Parallel()
	secret := []byte("oauth-signing-key-32-bytes-long!!")
	nonce, _ := credentials.NewOAuthNonce()
	verifier := credentials.PKCEVerifier(secret, nonce)
	// RFC 7636 section 4.1: 43 to 128 unreserved characters.
	if len(verifier) < 43 || len(verifier) > 128 {
		t.Fatalf("verifier length = %d", len(verifier))
	}
	if verifier != credentials.PKCEVerifier(secret, nonce) {
		t.Fatal("the verifier is not reproducible at the callback")
	}
	other, _ := credentials.NewOAuthNonce()
	if verifier == credentials.PKCEVerifier(secret, other) {
		t.Fatal("two nonces gave one verifier")
	}
	if verifier == credentials.PKCEVerifier([]byte("another-key-32-bytes-long-value!"), nonce) {
		t.Fatal("the verifier does not depend on the server key, so anyone holding the nonce could compute it")
	}
	sum := sha256.Sum256([]byte(verifier))
	if got, want := credentials.PKCEChallenge(verifier), base64.RawURLEncoding.EncodeToString(sum[:]); got != want {
		t.Fatalf("challenge = %q, want the S256 transform %q", got, want)
	}
}

func TestTheAuthorizeURLAsksForAnS256Challenge(t *testing.T) {
	t.Parallel()
	raw := credentials.GoogleAuthorizeURL("cid", "https://app.test/oauth/callback", "scope", "state", "the-challenge")
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	if parsed.Query().Get("code_challenge") != "the-challenge" || parsed.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize URL = %s, want an S256 code challenge", raw)
	}
}

// Without the verifier the code is refused by Google, so a code exchanged
// without one is a bug: it is refused here, before any request is made.
func TestExchangeGoogleCodeRefusesAMissingVerifier(t *testing.T) {
	t.Parallel()
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	t.Cleanup(server.Close)
	_, err := credentials.ExchangeGoogleCode(server.Client(), server.URL, "cid", "csec", "https://app.test/oauth/callback", "auth-code", "")
	if err == nil || !strings.Contains(err.Error(), "verifier") {
		t.Fatalf("ExchangeGoogleCode(no verifier) = %v, want it refused", err)
	}
	if called {
		t.Fatal("a code was sent to the token endpoint without a verifier")
	}
}

func TestTokenNeedsRefresh(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	if credentials.TokenNeedsRefresh(map[string]string{
		"refresh_token": "r",
		"access_token":  "a",
		"expiry":        now.Add(10 * time.Minute).Format(time.RFC3339),
	}, now) {
		t.Fatal("a token with ten minutes left should not refresh")
	}
	if !credentials.TokenNeedsRefresh(map[string]string{
		"refresh_token": "r",
		"access_token":  "a",
		"expiry":        now.Add(time.Minute).Format(time.RFC3339),
	}, now) {
		t.Fatal("a token inside the two-minute window should refresh")
	}
	if credentials.TokenNeedsRefresh(map[string]string{"access_token": "a"}, now) {
		t.Fatal("a credential with no refresh token cannot refresh")
	}
}

func TestExchangeGoogleCodeStoresTokens(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Form.Get("code") != "auth-code" || r.Form.Get("code_verifier") != "the-verifier" {
			t.Errorf("code = %q", r.Form.Get("code"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "ya29.access", "refresh_token": "1//refresh",
			"expires_in": 3600, "token_type": "Bearer",
		})
	}))
	t.Cleanup(server.Close)

	fields, err := credentials.ExchangeGoogleCode(server.Client(), server.URL, "cid", "csec", "https://app.test/oauth/callback", "auth-code", "the-verifier")
	if err != nil {
		t.Fatalf("ExchangeGoogleCode() error = %v", err)
	}
	if fields["access_token"] != "ya29.access" || fields["refresh_token"] != "1//refresh" {
		t.Fatalf("fields = %#v", fields)
	}
	if strings.TrimSpace(fields["expiry"]) == "" {
		t.Fatal("expiry was not written")
	}

	// FEAT-fqmh01: the token just issued is then used once, to ask which
	// account it belongs to. Gmail and Drive answer in different shapes, and
	// an answer that names nobody is an error the caller may ignore, never an
	// account and never a message that carries the token or the body.
	for name, testCase := range map[string]struct {
		status  int
		body    string
		account string
	}{
		"gmail profile":   {http.StatusOK, `{"emailAddress":"ada@example.test","messagesTotal":4}`, "ada@example.test"},
		"drive about":     {http.StatusOK, `{"user":{"emailAddress":"ada@example.test"}}`, "ada@example.test"},
		"scope dropped":   {http.StatusForbidden, `{"error":{"message":"insufficient scopes for ya29.access"}}`, ""},
		"no address":      {http.StatusOK, `{"user":{"displayName":"Ada"}}`, ""},
		"not an address":  {http.StatusOK, `{"emailAddress":"<script>"}`, ""},
		"not JSON at all": {http.StatusOK, `ya29.access`, ""},
	} {
		identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer "+fields["access_token"] {
				t.Errorf("%s: Authorization = %q, want the access token as a bearer", name, got)
			}
			w.WriteHeader(testCase.status)
			_, _ = w.Write([]byte(testCase.body))
		}))
		account, err := credentials.FetchGoogleAccount(t.Context(), identity.Client(), credentials.GmailOAuthType, identity.URL, fields["access_token"])
		identity.Close()
		if account != testCase.account || (err == nil) != (testCase.account != "") {
			t.Errorf("%s: FetchGoogleAccount() = %q, %v, want %q", name, account, err, testCase.account)
		}
		if err != nil && strings.Contains(err.Error(), "ya29") {
			t.Errorf("%s: error %q carries the token or the response body", name, err)
		}
	}
	if _, err := credentials.FetchGoogleAccount(t.Context(), server.Client(), "httpBearerAuth", "", "ya29.access"); err == nil {
		t.Error("a type with no identity call was asked for an account")
	}
}

func TestExchangeGoogleCodeRefusesANilClient(t *testing.T) {
	t.Parallel()
	_, err := credentials.ExchangeGoogleCode(nil, "https://oauth2.googleapis.com/token", "cid", "csec", "https://app.test/oauth/callback", "auth-code", "the-verifier")
	if err == nil || !strings.Contains(err.Error(), "http client is not configured") {
		t.Fatalf("ExchangeGoogleCode(nil) = %v, want a refused client", err)
	}
}

// Standalone: the closest test, TestTokenNeedsRefresh, reads a decrypted
// payload, and this answers from a record that has none.
func TestOAuthConnectedReadsTheStoresRecordOfSetSecrets(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		record             credentials.Record
		connected, isOAuth bool
	}{
		"refresh token stored": {
			credentials.Record{Type: credentials.GmailOAuthType, SetSecrets: []string{"access_token", "clientSecret", "refresh_token"}}, true, true,
		},
		"client secret only": {
			credentials.Record{Type: credentials.GoogleDriveOAuthType, SetSecrets: []string{"clientSecret"}}, false, true,
		},
		"nothing set": {
			credentials.Record{Type: credentials.GoogleSheetsOAuthType, SetSecrets: []string{}}, false, true,
		},
		// A row from before the store kept the record: Connect's expiry says.
		"legacy row, connected": {
			credentials.Record{Type: credentials.GmailOAuthType, Fields: map[string]string{"expiry": "2026-01-01T00:00:00Z"}}, true, true,
		},
		"legacy row, never connected": {
			credentials.Record{Type: credentials.GmailOAuthType, Fields: map[string]string{"clientId": "cid"}}, false, true,
		},
		"not an OAuth type": {
			credentials.Record{Type: "httpBearerAuth", SetSecrets: []string{"token"}}, false, false,
		},
	} {
		connected, isOAuth := credentials.OAuthConnected(testCase.record)
		if connected != testCase.connected || isOAuth != testCase.isOAuth {
			t.Errorf("%s: OAuthConnected() = (%v, %v), want (%v, %v)", name, connected, isOAuth, testCase.connected, testCase.isOAuth)
		}
	}
}

func TestGoogleDefaultsFillAnEmptyAllowlist(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: credentials.GoogleDriveOAuthType}
	credentials.ApplyDefaultDomains(&record)
	if len(record.AllowedDomains) == 0 {
		t.Fatal("Google credentials must default to googleapis hosts")
	}
	scoped := credentials.Record{Type: credentials.GmailOAuthType, AllowedDomains: record.AllowedDomains}
	if !scoped.AllowsHost("gmail.googleapis.com") {
		t.Fatal("gmail.googleapis.com must be allowed by the default list")
	}
	if !scoped.AllowsHost("www.googleapis.com") {
		t.Fatal("www.googleapis.com must be allowed by the default list")
	}
	if !scoped.AllowsHost("lh3.googleusercontent.com") {
		t.Fatal("googleusercontent hosts must be allowed by the default list")
	}
}

func TestSameSignInComparesWhatNamesTheSignIn(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, typeID string
		held, stored map[string]string
		want         bool
	}{
		{"untouched", credentials.GoogleDriveOAuthType, map[string]string{"refresh_token": "a"}, map[string]string{"refresh_token": "a"}, true},
		{"another access token", credentials.GoogleDriveOAuthType, map[string]string{"refresh_token": "a", "access_token": "1"}, map[string]string{"refresh_token": "a", "access_token": "2"}, true},
		{"another refresh token", credentials.GoogleDriveOAuthType, map[string]string{"refresh_token": "a"}, map[string]string{"refresh_token": "b"}, false},
		{"no refresh token any more", credentials.MicrosoftOutlookOAuthType, map[string]string{"refresh_token": "a"}, map[string]string{"refresh_token": ""}, false},
		{"kept in a secret manager", credentials.GoogleDriveOAuthType, map[string]string{"refresh_token": "a"}, map[string]string{"refresh_token": "ext://vault/path/key"}, true},
		{"another Slack user token", credentials.SlackOAuthType, map[string]string{"user_refresh_token": "a"}, map[string]string{"user_refresh_token": "b"}, false},
		{"another OAuth2 server", credentials.OAuth2Type, map[string]string{"accessTokenUrl": "https://a.example/token"}, map[string]string{"accessTokenUrl": "https://b.example/token"}, false},
		{"another OAuth2 secret", credentials.OAuth2Type, map[string]string{"clientId": "a", "clientSecret": "1"}, map[string]string{"clientId": "a", "clientSecret": "2"}, true},
	} {
		if got := credentials.SameSignIn(test.typeID, test.held, test.stored); got != test.want {
			t.Errorf("%s: SameSignIn() = %v, want %v", test.name, got, test.want)
		}
	}
}
