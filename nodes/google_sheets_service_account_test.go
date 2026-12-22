package nodes_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const serviceAccountEmail = "robot@project.iam.gserviceaccount.com"

var (
	serviceAccountKeyOnce sync.Once
	serviceAccountKey     *rsa.PrivateKey
)

func sheetsServiceAccountKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	serviceAccountKeyOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		serviceAccountKey = key
	})
	return serviceAccountKey
}

// serviceAccountPEM is the key as Google's JSON key file holds it: PKCS#8,
// with its newlines written as \n, the way it arrives when pasted out of the
// file.
func serviceAccountPEM(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(sheetsServiceAccountKey(t))
	if err != nil {
		t.Fatal(err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return strings.ReplaceAll(string(block), "\n", `\n`)
}

// fakeGoogleToken is Google's token endpoint: it checks each assertion's
// signature against the service account's public key and answers with a
// numbered access token.
type fakeGoogleToken struct {
	t      *testing.T
	server *httptest.Server
	public *rsa.PublicKey

	mu     sync.Mutex
	claims []map[string]any
	refuse string // when set, every exchange is refused with this error
	// asked counts the requests, and fail answers one in the endpoint's place
	// when it returns true.
	asked int
	fail  func(asked int, w http.ResponseWriter) bool
}

func newFakeGoogleToken(t *testing.T) *fakeGoogleToken {
	t.Helper()
	fake := &fakeGoogleToken{t: t, public: &sheetsServiceAccountKey(t).PublicKey}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeGoogleToken) serve(w http.ResponseWriter, r *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.asked++
	if fake.fail != nil && fake.fail(fake.asked, w) {
		return
	}
	if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		fake.t.Errorf("grant_type = %q, want the JWT bearer grant", r.PostForm.Get("grant_type"))
	}
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		fake.t.Errorf("assertion has %d parts, want 3", len(parts))
		http.Error(w, "bad assertion", http.StatusBadRequest)
		return
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(fake.public, crypto.SHA256, digest[:], signature); err != nil {
		fake.t.Errorf("assertion signature does not verify: %v", err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(raw, &claims)
	fake.claims = append(fake.claims, claims)
	w.Header().Set("Content-Type", "application/json")
	if fake.refuse != "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": fake.refuse})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": fmt.Sprintf("sa-token-%d", len(fake.claims)), "token_type": "Bearer", "expires_in": 3599,
	})
}

func (fake *fakeGoogleToken) exchanges() []map[string]any {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]map[string]any(nil), fake.claims...)
}

func (fake *fakeGoogleToken) endpoint() string {
	parsed, err := url.Parse(fake.server.URL)
	if err != nil {
		fake.t.Fatal(err)
	}
	return parsed.Host
}

// serviceAccountCreds resolves every id to a googleApi credential holding the
// test key, allowed to reach the Sheets stub and Google's own APIs.
type serviceAccountCreds struct {
	host, key, delegated string
}

func (creds serviceAccountCreds) ResolveCredential(_ context.Context, id string) (engine.Credential, error) {
	fields := map[string]string{"email": serviceAccountEmail, "privateKey": creds.key}
	if creds.delegated != "" {
		fields["delegatedEmail"] = creds.delegated
	}
	return engine.Credential{
		ID: id, Name: "robot", Type: "googleApi", Fields: fields,
		AllowedDomains: []string{creds.host, "*.googleapis.com"},
	}, nil
}

// serviceAccountSheets is a Sheets stub that expects the minted token, a
// token stub, and the executor aimed at both under a policy that grants just
// those two loopback endpoints.
type serviceAccountSheets struct {
	fake    *fakeSheets
	token   *fakeGoogleToken
	policy  safehttp.Policy
	request engine.Request
}

func newServiceAccountSheets(t *testing.T, delegated string) *serviceAccountSheets {
	t.Helper()
	fake := newFakeSheets(t, sheetsDoc)
	fake.bearer = "sa-token-1"
	fake.addTab(0, "Sheet1", 10, sheetsRow("name", "age"), sheetsRow("Ann", 31.0))
	token := newFakeGoogleToken(t)
	t.Cleanup(nodes.SetGoogleServiceAccountTokenURLForTest(token.server.URL + "/token"))
	policy := sheetsPolicy(t, fake.endpoint())
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, token.endpoint())
	return &serviceAccountSheets{
		fake: fake, token: token, policy: policy,
		request: engine.Request{Credentials: serviceAccountCreds{
			host: httptestHost(fake.server.URL), key: serviceAccountPEM(t), delegated: delegated,
		}},
	}
}

func serviceAccountIR(parameters map[string]any, credentials map[string]string) workflow.IRNode {
	return workflow.IRNode{
		ID: "sheets", Name: "Sheets", Type: nodes.GoogleSheetsNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: credentials,
	}
}

// A node set to a service account signs in with a token minted from its
// googleApi credential: the assertion is the account's, signed with its key,
// for the Sheets scope and nobody else's, and Google's token is what reaches
// the Sheets API. A second run reuses the token instead of minting another.
func TestSheetsSignsInWithAServiceAccountsMintedToken(t *testing.T) {
	setup := newServiceAccountSheets(t, "")
	executor := nodes.NewGoogleSheetsExecutor(setup.policy)
	ir := serviceAccountIR(sheetsParams("read", map[string]any{"authentication": "serviceAccount"}), map[string]string{"googleApi": "sa"})

	for run := 0; run < 2; run++ {
		output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, setup.request)
		if err != nil {
			t.Fatalf("run %d: Execute() error = %v\ncalls:\n%s", run, err, setup.fake.callLog())
		}
		expectJSON(t, output[0], map[string]any{"row_number": 2.0, "name": "Ann", "age": 31.0})
	}

	exchanges := setup.token.exchanges()
	if len(exchanges) != 1 {
		t.Fatalf("token exchanges = %d, want one, reused by the second run", len(exchanges))
	}
	claims := exchanges[0]
	if claims["iss"] != serviceAccountEmail || claims["scope"] != "https://www.googleapis.com/auth/spreadsheets" ||
		claims["aud"] != "https://oauth2.googleapis.com/token" {
		t.Errorf("claims = %v, want the account, the Sheets scope and Google's token audience", claims)
	}
	if _, impersonates := claims["sub"]; impersonates {
		t.Errorf("claims = %v, want no sub when no user is impersonated", claims)
	}
	setup.fake.mu.Lock()
	defer setup.fake.mu.Unlock()
	if len(setup.fake.bearers) == 0 {
		t.Fatal("the Sheets stub saw no call")
	}
	for _, bearer := range setup.fake.bearers {
		if bearer != "Bearer sa-token-1" {
			t.Errorf("Sheets saw Authorization %q, want the minted token", bearer)
		}
	}
}

// With a user to impersonate, the assertion names them as its subject.
func TestSheetsServiceAccountImpersonatesTheDelegatedUser(t *testing.T) {
	setup := newServiceAccountSheets(t, "ann@example.com")
	executor := nodes.NewGoogleSheetsExecutor(setup.policy)
	ir := serviceAccountIR(sheetsParams("read", map[string]any{"authentication": "serviceAccount"}), map[string]string{"googleApi": "sa"})
	if _, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, setup.request); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	exchanges := setup.token.exchanges()
	if len(exchanges) != 1 || exchanges[0]["sub"] != "ann@example.com" {
		t.Fatalf("exchanges = %v, want one naming the delegated user as sub", exchanges)
	}
}

// Google's refusal reaches the person with its reason, and neither the key
// nor the signed assertion rides along; no Sheets call goes out unsigned.
func TestSheetsReportsAServiceAccountRefusalWithoutTheKey(t *testing.T) {
	setup := newServiceAccountSheets(t, "")
	setup.token.refuse = "Invalid JWT Signature."
	executor := nodes.NewGoogleSheetsExecutor(setup.policy)
	ir := serviceAccountIR(sheetsParams("read", map[string]any{"authentication": "serviceAccount"}), map[string]string{"googleApi": "sa"})
	_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, setup.request)
	if err == nil || !strings.Contains(err.Error(), "Invalid JWT Signature") || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("error = %v, want Google's refusal", err)
	}
	body := strings.SplitN(serviceAccountPEM(t), `\n`, 3)[1]
	if strings.Contains(err.Error(), body) || strings.Contains(err.Error(), "eyJ") {
		t.Errorf("error = %v, want neither the key nor the assertion in it", err)
	}
	if got := setup.fake.callsMatching(`.`); len(got) != 0 {
		t.Errorf("Sheets calls went out without a token: %v", got)
	}
}

// The token exchange goes through the instance's egress policy: with the
// token endpoint not granted, nothing is minted and nothing reaches Sheets.
func TestSheetsServiceAccountTokenObeysTheEgressPolicy(t *testing.T) {
	setup := newServiceAccountSheets(t, "")
	executor := nodes.NewGoogleSheetsExecutor(sheetsPolicy(t, setup.fake.endpoint()))
	ir := serviceAccountIR(sheetsParams("read", map[string]any{"authentication": "serviceAccount"}), map[string]string{"googleApi": "sa"})
	_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, setup.request)
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("error = %v, want safehttp.ErrBlocked", err)
	}
	if got := setup.token.exchanges(); len(got) != 0 {
		t.Errorf("the token endpoint was reached: %v", got)
	}
	if got := setup.fake.callsMatching(`.`); len(got) != 0 {
		t.Errorf("Sheets calls went out: %v", got)
	}
}

// Each Authentication uses its own credential and never the other's: a
// service-account node does not fall back to an OAuth credential, and an
// OAuth node does not sign with a service account.
func TestSheetsUsesOnlyTheCredentialOfItsAuthentication(t *testing.T) {
	setup := newServiceAccountSheets(t, "")
	executor := nodes.NewGoogleSheetsExecutor(setup.policy)
	for _, test := range []struct {
		name        string
		parameters  map[string]any
		credentials map[string]string
		missing     string
	}{
		{"service account with an OAuth credential", map[string]any{"authentication": "serviceAccount"},
			map[string]string{nodes.GoogleSheetsCredentialType: "oauth"}, "googleApi"},
		{"OAuth with a service account", map[string]any{"authentication": "oAuth2"},
			map[string]string{"googleApi": "sa"}, nodes.GoogleSheetsCredentialType},
		// A blank value is the default, as the configuration check and the
		// compiler read it, and a padded one is the value inside.
		{"blank authentication with a service account", map[string]any{"authentication": "  "},
			map[string]string{"googleApi": "sa"}, nodes.GoogleSheetsCredentialType},
		{"padded service account with an OAuth credential", map[string]any{"authentication": " serviceAccount "},
			map[string]string{nodes.GoogleSheetsCredentialType: "oauth"}, "googleApi"},
	} {
		ir := serviceAccountIR(sheetsParams("read", test.parameters), test.credentials)
		_, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, setup.request)
		if err == nil || !strings.Contains(err.Error(), test.missing) {
			t.Errorf("%s: error = %v, want it to name %s", test.name, err, test.missing)
		}
	}
	if got := setup.fake.callsMatching(`.`); len(got) != 0 {
		t.Errorf("Sheets calls went out: %v", got)
	}
	if got := setup.token.exchanges(); len(got) != 0 {
		t.Errorf("a token was minted: %v", got)
	}
}

// The trigger signs in with a service account too, minting a read-only
// token: it only ever reads the sheet it watches.
func TestSheetsTriggerSignsInWithAServiceAccount(t *testing.T) {
	setup := newServiceAccountSheets(t, "")
	trigger := nodes.NewGoogleSheetsPoller(setup.policy)
	node := triggerNode("rowAdded", nil)
	node.Parameters["authentication"] = "serviceAccount"
	node.Credentials = map[string]string{"googleApi": "sa"}

	_, _, err := trigger.Poll(context.Background(), poller.Claim{
		Cursor: repository.PollCursor{}, Node: node, Request: setup.request,
		Now: time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Poll() error = %v\ncalls:\n%s", err, setup.fake.callLog())
	}
	exchanges := setup.token.exchanges()
	if len(exchanges) != 1 || exchanges[0]["scope"] != "https://www.googleapis.com/auth/spreadsheets.readonly" {
		t.Fatalf("exchanges = %v, want one for the read-only Sheets scope", exchanges)
	}
	if got := setup.fake.callsMatching(`.`); len(got) == 0 {
		t.Error("the trigger read nothing")
	}
}
