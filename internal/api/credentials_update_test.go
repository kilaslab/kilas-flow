package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// An update carries what the caller changed. A field it did not send is a
// field it did not mean to touch, and clearing it is data loss the caller
// cannot see: the secret never came back to it, so nothing on its screen says
// the key is gone.
func TestAnUpdateKeepsTheSecretsItDidNotSend(t *testing.T) {
	handler, store := credentialAPI(t, api.Deps{})
	created := storeCredential(t, handler, "Verifier", "jwtAuth", map[string]string{
		"keyType": "passphrase", "secret": "hs-secret", "privateKey": "pem-private", "algorithm": "HS256",
	})

	// A rename that sends neither secret, the way a client that only knows the
	// public half would write it.
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name":   "Verifier (renamed)",
		"fields": map[string]string{"keyType": "passphrase", "algorithm": "HS256"},
	}, http.StatusOK)

	_, fields, err := store.Resolve(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["secret"] != "hs-secret" || fields["privateKey"] != "pem-private" {
		t.Fatalf("stored secrets after an update that omitted them = %#v, want both kept", fields)
	}

	// An explicit empty string is still how a caller clears a field.
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name":   "Verifier (renamed)",
		"fields": map[string]string{"keyType": "passphrase", "algorithm": "HS256", "privateKey": ""},
	}, http.StatusOK)
	_, fields, err = store.Resolve(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["privateKey"] != "" || fields["secret"] != "hs-secret" {
		t.Fatalf("stored secrets after clearing privateKey = %#v", fields)
	}
}

func TestAGoogleUpdateKeepsTheRefreshTokenConnectStored(t *testing.T) {
	handler, store := credentialAPI(t, api.Deps{})
	created := storeCredential(t, handler, "Drive", credentials.GoogleDriveOAuthType, map[string]string{
		"clientId": "tenant-cid", "clientSecret": "tenant-csec",
	})
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	record, fields, err := store.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	// What Connect writes after the popup.
	fields["access_token"] = "ya29.access"
	fields["refresh_token"] = "1//refresh"
	if _, err := store.Update(context.Background(), tenant, created.ID, credentials.Record{
		Name: record.Name, Fields: fields, AllowedDomains: record.AllowedDomains,
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	// The dashboard edits the client id and sends nothing for the tokens.
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name":   "Drive",
		"fields": map[string]string{"clientId": "tenant-cid-2"},
	}, http.StatusOK)
	_, fields, err = store.Resolve(context.Background(), tenant, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["clientId"] != "tenant-cid-2" {
		t.Fatalf("clientId = %q, want the edit applied", fields["clientId"])
	}
	if fields["clientSecret"] != "tenant-csec" || fields["refresh_token"] != "1//refresh" || fields["access_token"] != "ya29.access" {
		t.Fatalf("stored fields = %#v, want the client secret and both tokens kept", fields)
	}
}

// An omitted scope is not "unrestricted". Reading it that way means a client
// that never sends allowedDomains — any client that only renames — silently
// lets the secret go to every host.
func TestAnUpdateThatOmitsTheScopeKeepsIt(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	created := requestJSON[credentialResource](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Scoped", "type": "httpBearerAuth",
		"fields":         map[string]string{"token": "keep-me"},
		"allowedDomains": []string{"api.partner.test"},
	}, http.StatusCreated)

	renamed := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Scoped (renamed)", "fields": map[string]string{},
	}, http.StatusOK)
	if len(renamed.AllowedDomains) != 1 || renamed.AllowedDomains[0] != "api.partner.test" {
		t.Fatalf("allowedDomains after an update that omitted it = %#v, want the stored scope", renamed.AllowedDomains)
	}

	// An explicit empty list is the caller saying "unrestricted", and it is
	// honoured as that — from a caller who sends the token again, since it
	// lets the stored one go to hosts it was not saved for.
	cleared := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Scoped (renamed)", "fields": map[string]string{"token": "keep-me"}, "allowedDomains": []string{},
	}, http.StatusOK)
	if len(cleared.AllowedDomains) != 0 {
		t.Fatalf("allowedDomains after an explicit empty list = %#v, want none", cleared.AllowedDomains)
	}
}

func TestAGoogleUpdateThatOmitsTheScopeDoesNotResetItToTheDefaults(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	created := requestJSON[credentialResource](t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Drive", "type": credentials.GoogleDriveOAuthType,
		"fields":         map[string]string{"clientId": "tenant-cid", "clientSecret": "tenant-csec"},
		"allowedDomains": []string{"www.googleapis.com"},
	}, http.StatusCreated)

	renamed := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive (renamed)", "fields": map[string]string{},
	}, http.StatusOK)
	if len(renamed.AllowedDomains) != 1 || renamed.AllowedDomains[0] != "www.googleapis.com" {
		t.Fatalf("allowedDomains = %#v, want the narrower stored scope, not the defaults", renamed.AllowedDomains)
	}

	// An explicit empty list on a Google credential still means "the Google
	// hosts", as it does at create. Those are wider than the stored scope, so
	// the client secret comes with it.
	cleared := requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Drive (renamed)", "fields": map[string]string{"clientSecret": "tenant-csec"}, "allowedDomains": []string{},
	}, http.StatusOK)
	if len(cleared.AllowedDomains) != len(credentials.GoogleDefaultDomains) {
		t.Fatalf("allowedDomains = %#v, want the Google defaults", cleared.AllowedDomains)
	}
}

// The placeholder is what the API shows in place of a secret. Stored as the
// secret itself, it authenticates every later request with eight bullets and
// is indistinguishable, on every read, from a real value.
func TestCreateRefusesTheRedactionPlaceholder(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	requestProblem(t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Copied", "type": "httpBearerAuth",
		"fields": map[string]string{"token": credentials.RedactedValue},
	}, http.StatusUnprocessableEntity)
	requestProblem(t, handler, http.MethodPost, "/api/v1/credentials", map[string]any{
		"name": "Copied", "type": "httpBasicAuth",
		"fields": map[string]string{"user": credentials.RedactedValue, "password": "hunter2"},
	}, http.StatusUnprocessableEntity)

	// FEAT-tjcr13: every refusal of a credential payload is located on the
	// field it is about and names that field by its label. The audit's case
	// was `credential field "name" is required` for the Header name field,
	// read by people who had filled the credential's own Name.
	stored := storeCredential(t, handler, "Kept", "httpBearerAuth", map[string]string{"token": "abc"})
	credentialsPath := "/api/v1/credentials"
	for _, testCase := range []struct {
		name   string
		method string
		path   string
		body   map[string]any
		field  string
		says   string
	}{
		{"a required field left out", http.MethodPost, credentialsPath,
			map[string]any{"name": "Header", "type": "httpHeaderAuth", "fields": map[string]string{"value": "v"}},
			"body.fields.name", "Header name is required."},
		{"the placeholder on create", http.MethodPost, credentialsPath,
			map[string]any{"name": "Copied", "type": "httpBearerAuth", "fields": map[string]string{"token": credentials.RedactedValue}},
			"body.fields.token", "Token holds the redaction placeholder"},
		{"a field the type does not have", http.MethodPost, credentialsPath,
			map[string]any{"name": "Extra", "type": "httpBearerAuth", "fields": map[string]string{"token": "abc", "extra": "y"}},
			"body.fields.extra", `HTTP Bearer Auth has no field "extra".`},
		{"an unknown type", http.MethodPost, credentialsPath,
			map[string]any{"name": "Nope", "type": "nope", "fields": map[string]string{}},
			"body.type", `Credential type "nope" is not supported.`},
		{"a name of spaces", http.MethodPost, credentialsPath,
			map[string]any{"name": "   ", "type": "httpBearerAuth", "fields": map[string]string{"token": "abc"}},
			"body.name", "Name is required."},
		{"a name over 120 characters", http.MethodPost, credentialsPath,
			map[string]any{"name": strings.Repeat("界", 121), "type": "httpBearerAuth", "fields": map[string]string{"token": "abc"}},
			"body.name", "Name must be at most 120 characters; this one has 121."},
		{"a rename over 120 characters", http.MethodPut, credentialsPath + "/" + stored.ID,
			map[string]any{"name": strings.Repeat("a", 121), "fields": map[string]string{}},
			"body.name", "Name must be at most 120 characters"},
		{"a scope on a file", http.MethodPost, credentialsPath,
			map[string]any{"name": "File", "type": "sqlite", "fields": map[string]string{"path": "workflow.db"}, "allowedDomains": []string{"db.partner.test"}},
			"body.allowedDomains", "Allowed hosts must be empty for a SQLite credential"},
		{"a changed type", http.MethodPut, credentialsPath + "/" + stored.ID,
			map[string]any{"name": "Kept", "type": "httpBasicAuth", "fields": map[string]string{}},
			"body.type", "Type cannot be changed"},
		{"a required field cleared on update", http.MethodPut, credentialsPath + "/" + stored.ID,
			map[string]any{"name": "Kept", "fields": map[string]string{"token": ""}},
			"body.fields.token", "Token is required."},
		{"an unsaved test missing a field", http.MethodPost, "/api/v1/credential-types/httpHeaderAuth/test",
			map[string]any{"fields": map[string]string{"name": "X-Api-Key"}},
			"body.fields.value", "Header value is required."},
	} {
		recorder := doJSON(t, handler, testCase.method, testCase.path, testCase.body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body: %s)", testCase.name, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != testCase.field {
			t.Fatalf("%s: errors = %+v, want one located at %s", testCase.name, problem.Errors, testCase.field)
		}
		if !strings.Contains(problem.Detail, testCase.says) || problem.Errors[0].Message != problem.Detail {
			t.Errorf("%s: detail = %q, errors[0].message = %q, want one sentence that says %q",
				testCase.name, problem.Detail, problem.Errors[0].Message, testCase.says)
		}
		if strings.Contains(problem.Detail, "credential field") || strings.Contains(problem.Detail, credentials.RedactedValue) {
			t.Errorf("%s: detail %q quotes a field key the old way, or echoes a value", testCase.name, problem.Detail)
		}
	}
}

// An update that sends the placeholder for a secret that was never set keeps
// it unset, rather than storing the bullets as its value.
func TestAPlaceholderForAnUnsetSecretIsNotStored(t *testing.T) {
	handler, store := credentialAPI(t, api.Deps{})
	created := storeCredential(t, handler, "Verifier", "jwtAuth", map[string]string{
		"keyType": "passphrase", "secret": "hs-secret", "algorithm": "HS256",
	})
	requestJSON[credentialResource](t, handler, http.MethodPut, "/api/v1/credentials/"+created.ID, map[string]any{
		"name": "Verifier",
		"fields": map[string]string{
			"keyType": "passphrase", "algorithm": "HS256",
			"secret": credentials.RedactedValue, "privateKey": credentials.RedactedValue,
		},
	}, http.StatusOK)
	_, fields, err := store.Resolve(context.Background(), repository.TenantScope{ID: repository.DefaultTenantID}, created.ID)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if fields["secret"] != "hs-secret" {
		t.Fatalf("secret = %q, want the stored value", fields["secret"])
	}
	if fields["privateKey"] == credentials.RedactedValue {
		t.Fatal("the placeholder was stored as the private key")
	}
}

// The mask means "a value is stored here". Shown for a secret that was never
// set, it tells the editor a private key exists that does not.
func TestTheMaskShowsOnlyForSecretsThatAreSet(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	created := storeCredential(t, handler, "Verifier", "jwtAuth", map[string]string{
		"keyType": "passphrase", "secret": "hs-secret", "algorithm": "HS256",
	})
	if created.Fields["secret"] != credentials.RedactedValue {
		t.Fatalf("secret = %q, want the mask for a stored value", created.Fields["secret"])
	}
	if created.Fields["privateKey"] == credentials.RedactedValue {
		t.Fatal("privateKey shows the mask although it was never set")
	}

	fetched := requestJSON[credentialResource](t, handler, http.MethodGet, "/api/v1/credentials/"+created.ID, nil, http.StatusOK)
	if fetched.Fields["secret"] != credentials.RedactedValue || fetched.Fields["privateKey"] == credentials.RedactedValue {
		t.Fatalf("GET fields = %#v, want the mask on secret only", fetched.Fields)
	}
	// The bookkeeping that makes this possible is not a field.
	for key := range fetched.Fields {
		if key != "keyType" && key != "secret" && key != "publicKey" && key != "privateKey" && key != "algorithm" {
			t.Errorf("GET returned an undeclared field %q", key)
		}
	}
}

// A name of exactly 120 characters is accepted however many bytes it takes,
// and the surrounding spaces a form sends do not count toward the cap.
func TestANameOfOneHundredTwentyCharactersIsAccepted(t *testing.T) {
	handler, _ := credentialAPI(t, api.Deps{})
	name := strings.Repeat("界", 120)
	created := storeCredential(t, handler, "  "+name+"  ", "httpBearerAuth", map[string]string{"token": "abc"})
	if created.Name != name {
		t.Fatalf("created name = %q, want the 120 characters trimmed of their padding", created.Name)
	}
}
