package loadoptions_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/property"
)

// pickerTokenStub is Google's token endpoint for the picker tests: it records
// the scope each assertion asks for and answers with a token naming it.
type pickerTokenStub struct {
	server *httptest.Server
	mu     sync.Mutex
	scopes []string
}

func newPickerTokenStub(t *testing.T) *pickerTokenStub {
	t.Helper()
	stub := &pickerTokenStub{}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		parts := strings.Split(r.PostForm.Get("assertion"), ".")
		var claims struct {
			Scope string `json:"scope"`
		}
		if len(parts) == 3 {
			raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
			_ = json.Unmarshal(raw, &claims)
		}
		stub.mu.Lock()
		stub.scopes = append(stub.scopes, claims.Scope)
		count := len(stub.scopes)
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("sa-%d", count), "token_type": "Bearer", "expires_in": 3600,
		})
	}))
	t.Cleanup(stub.server.Close)
	t.Cleanup(loadoptions.SetGoogleServiceAccountTokenURLForTest(stub.server.URL + "/token"))
	return stub
}

func (stub *pickerTokenStub) minted() []string {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]string(nil), stub.scopes...)
}

func serviceAccountCredential(t *testing.T) *fakeCredentials {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeCredentials{
		id: "cred_robot",
		record: credentials.Record{
			ID: "cred_robot", Name: "Robot", Type: credentials.GoogleServiceAccountType, AllowedDomains: []string{"127.0.0.1"},
		},
		fields: map[string]string{
			"email":      "robot@project.iam.gserviceaccount.com",
			"privateKey": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		},
	}
}

// The Sheets pickers read Google with a service account as well as with the
// OAuth2 type their loader names: listing spreadsheets mints a Drive metadata
// token, and reading a spreadsheet's tabs mints one for the scope the node
// runs with, read-only for the trigger.
func TestGoogleSheetsPickersReadWithAServiceAccount(t *testing.T) {
	stub := newSheetsStub(t)
	tokens := newPickerTokenStub(t)
	policy := grantedPolicy(t, stub.server.URL)
	tokenHost, _ := url.Parse(tokens.server.URL)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, tokenHost.Host)
	resolver := sheetsResolver(t, policy)
	robot := serviceAccountCredential(t)

	result, err := resolver.Load(context.Background(),
		internalLoader(loadoptions.GoogleSheetsDocumentsLoader, credentials.GoogleSheetsOAuthType),
		loadoptions.Scope{TenantID: "t1"}, "cred_robot", robot)
	if err != nil {
		t.Fatalf("Load(documents) error = %v", err)
	}
	if len(result.Options) != 2 {
		t.Fatalf("documents = %#v, want the two spreadsheets", result)
	}
	if stub.auth != "Bearer sa-1" {
		t.Errorf("Authorization = %q, want the minted token", stub.auth)
	}

	for _, test := range []struct {
		loaderType string
		scope      string
	}{
		{credentials.GoogleSheetsOAuthType, credentials.GoogleSheetsScope},
		{credentials.GoogleSheetsTriggerOAuthType, credentials.GoogleSheetsReadonlyScope},
	} {
		if _, err := resolver.Load(context.Background(),
			internalLoader(loadoptions.GoogleSheetsSheetsLoader, test.loaderType, "documentId"),
			loadoptions.Scope{TenantID: "t1", Dependencies: map[string]string{"documentId": "doc-1"}}, "cred_robot", robot); err != nil {
			t.Fatalf("Load(sheets for %s) error = %v", test.loaderType, err)
		}
	}
	want := []string{credentials.GoogleDriveMetadataScope, credentials.GoogleSheetsScope, credentials.GoogleSheetsReadonlyScope}
	if got := tokens.minted(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("minted scopes = %q, want %q", got, want)
	}
}

// A service account with nothing shared with it lists nothing, and the picker
// says why instead of showing an empty list.
func TestGoogleSheetsDocumentsExplainWhatAServiceAccountSees(t *testing.T) {
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"files":[]}`))
	}))
	t.Cleanup(empty.Close)
	t.Cleanup(loadoptions.SetGoogleSheetsBasesForTest(empty.URL+"/drive/v3", ""))
	tokens := newPickerTokenStub(t)
	policy := grantedPolicy(t, empty.URL)
	tokenHost, _ := url.Parse(tokens.server.URL)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, tokenHost.Host)

	result, err := sheetsResolver(t, policy).Load(context.Background(),
		internalLoader(loadoptions.GoogleSheetsDocumentsLoader, credentials.GoogleSheetsOAuthType),
		loadoptions.Scope{TenantID: "t1"}, "cred_robot", serviceAccountCredential(t))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(result.Options) != 0 || !strings.Contains(result.Reason, "shared with its address") {
		t.Fatalf("result = %#v, want a reason saying what a service account can see", result)
	}
}

// The alternate is the Sheets pickers' own: another loader still refuses a
// service account, and a Sheets picker still refuses an unrelated type.
func TestOnlyTheSheetsPickersTakeAServiceAccount(t *testing.T) {
	t.Parallel()
	resolver := loadoptions.NewResolver(grantedPolicy(t, "http://127.0.0.1:1"), 0)
	if err := resolver.RegisterInternal("other.loader", func(context.Context, loadoptions.Scope) (loadoptions.Result, error) {
		return loadoptions.Result{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := loadoptions.RegisterGoogleSheets(resolver); err != nil {
		t.Fatal(err)
	}
	robot := serviceAccountCredential(t)
	if _, err := resolver.Load(context.Background(),
		property.OptionsLoader{Source: property.LoaderInternal, Name: "other.loader", CredentialType: credentials.GoogleDriveOAuthType},
		loadoptions.Scope{TenantID: "t1"}, "cred_robot", robot); err == nil || !strings.Contains(err.Error(), "googleApi credential") {
		t.Errorf("Load(other loader) error = %v, want the service account refused", err)
	}
	other := sheetsCredential("127.0.0.1")
	other.record.Type = credentials.GoogleDriveOAuthType
	if _, err := resolver.Load(context.Background(),
		internalLoader(loadoptions.GoogleSheetsDocumentsLoader, credentials.GoogleSheetsOAuthType),
		loadoptions.Scope{TenantID: "t1"}, "cred_sheets", other); err == nil {
		t.Error("a Sheets picker took a Drive credential")
	}
}
