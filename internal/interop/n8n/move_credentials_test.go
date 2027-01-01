package n8n_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// credentialTypes are the types this server registers, as GET /credential-types gives
// them.
func credentialTypes(t *testing.T) []n8n.CredentialType {
	t.Helper()
	registry := credentials.NewRegistry()
	if err := credentials.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	var types []n8n.CredentialType
	for _, kind := range registry.List() {
		one := n8n.CredentialType{ID: kind.ID}
		for _, field := range kind.Properties {
			one.Fields = append(one.Fields, field.Key)
			if field.Required {
				one.Required = append(one.Required, field.Key)
			}
		}
		types = append(types, one)
	}
	return types
}

// The file is what n8n 2.50 exports after credentials with made-up secrets were
// imported to it.
func TestTheCredentialsOfAnN8NExportArrive(t *testing.T) {
	t.Parallel()
	export, err := os.ReadFile("testdata/credentials/export.json")
	if err != nil {
		t.Fatal(err)
	}
	moved, err := n8n.MoveCredentials(export, credentialTypes(t))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]n8n.MovedCredential{}
	for _, one := range moved {
		found[one.Name] = one
		shown := fmt.Sprint(one) + one.Problem + strings.Join(one.Notes, " ") + strings.Join(one.AllowedDomains, " ")
		if strings.Contains(shown, "SECRET") {
			t.Errorf("%s: what may be shown holds a secret: %s", one.Name, shown)
		}
	}
	const google = "https://www.googleapis.com/auth/"
	signIn := func(kind string, more map[string]string) map[string]string {
		fields := map[string]string{
			"clientId": "SECRET-" + kind + "-clientId", "clientSecret": "SECRET-" + kind + "-clientSecret",
			"access_token": "SECRET-" + kind + "-access", "refresh_token": "SECRET-" + kind + "-refresh", "expiry": "1970-01-01T00:00:00Z",
		}
		maps.Copy(fields, more)
		return fields
	}
	for name, want := range map[string]struct {
		kind    string
		fields  map[string]string
		domains []string
		note    string
		problem string
	}{
		"httpHeaderAuth full": {kind: "httpHeaderAuth", fields: map[string]string{"name": "X-Api-Key", "value": "SECRET-h"}, domains: []string{"api.example.com", "*.example.org"}},
		"postgres full": {kind: "postgres", fields: map[string]string{"host": "localhost", "database": "postgres", "user": "postgres",
			"password": "SECRET-postgres-password", "port": "5432", "sslMode": "require"}},
		"mySql full": {kind: "mysql", fields: map[string]string{"host": "localhost", "database": "mysql", "user": "mysql",
			"password": "SECRET-mySql-password", "port": "3306", "tls": "false"}},
		"googleSheetsOAuth2Api full":     {kind: "googleSheetsOAuth2Api", fields: signIn("googleSheetsOAuth2Api", nil)},
		"gmailOAuth2 short":              {kind: "gmailOAuth2", fields: map[string]string{"clientId": "SECRET-gmailOAuth2-clientId", "clientSecret": "SECRET-gmailOAuth2-clientSecret"}, note: "press Connect"},
		"microsoftOutlookOAuth2Api full": {kind: "microsoftOutlookOAuth2Api", fields: signIn("microsoftOutlookOAuth2Api", map[string]string{"tenantId": "my-tenant", "useShared": "false", "userPrincipalName": "SECRET-microsoftOutlookOAuth2Api-userPrincipalName"})},
		"oAuth2Api full": {kind: "oAuth2Api", fields: signIn("oAuth2Api", map[string]string{"grantType": "authorizationCode",
			"authUrl": "https://id.example/auth", "accessTokenUrl": "https://id.example/token", "scope": "a b", "authentication": "header", "authQueryParameters": "SECRET-oAuth2Api-authQueryParameters"})},
		"groqApi full":               {kind: "httpBearerAuth", fields: map[string]string{"token": "SECRET-groqApi-apiKey"}, domains: []string{"api.groq.com"}},
		"deepSeekApi short":          {kind: "httpBearerAuth", fields: map[string]string{"token": "SECRET-deepSeekApi-apiKey"}, domains: []string{"api.deepseek.com"}},
		"telegramApi short":          {kind: "telegramApi", fields: map[string]string{"accessToken": "SECRET-telegramApi-accessToken"}},
		"openAiApi full":             {kind: "openAiApi", fields: map[string]string{"apiKey": "SECRET-openAiApi-apiKey", "url": "https://api.openai.com/v1"}},
		"linkedInOAuth2Api full":     {kind: "linkedInOAuth2Api", fields: map[string]string{"accessToken": "SECRET-linkedInOAuth2Api-access"}, note: "when it runs out"},
		"aws full":                   {kind: "aws", fields: map[string]string{"region": "eu-west-1", "accessKeyId": "SECRET-aws-accessKeyId", "secretAccessKey": "SECRET-aws-secretAccessKey"}},
		"googleApi full":             {kind: "googleApi", fields: map[string]string{"region": "global", "email": "a@b.iam.gserviceaccount.com", "privateKey": "SECRET-googleApi-privateKey", "delegatedEmail": "c@d.example"}},
		"notionOAuth2Api full":       {problem: "no credential type here holds it"},
		"whatsAppTriggerApi short":   {kind: "whatsAppTriggerApi", problem: "verifyToken"},
		"slackOAuth2Api full":        {kind: "slackOAuth2Api", fields: signIn("slackOAuth2Api", map[string]string{"signatureSecret": "SECRET-slackOAuth2Api-signatureSecret"})},
		"redis full":                 {kind: "redis", fields: map[string]string{"password": "SECRET-redis-password", "host": "localhost", "port": "6379", "database": "0", "ssl": "false", "disableTlsVerification": "false"}},
		"googleAnalyticsOAuth2 none": {},
	} {
		got, there := found[name]
		if want.kind == "" && want.problem == "" {
			if there {
				t.Errorf("%s came from nowhere", name)
			}
			continue
		}
		if !strings.Contains(got.Problem, want.problem) || (got.Problem == "") != (want.problem == "") || got.Type != want.kind {
			t.Errorf("%s: type %q, problem %q", name, got.Type, got.Problem)
			continue
		}
		if want.fields != nil && !maps.Equal(got.Fields, want.fields) {
			t.Errorf("%s:\n got %v\nwant %v", name, got.Fields, want.fields)
		}
		if !slices.Equal(got.AllowedDomains, want.domains) {
			t.Errorf("%s: allowed domains %v, want %v", name, got.AllowedDomains, want.domains)
		}
		if notes := strings.Join(got.Notes, "; "); want.note == "" && notes != "" || !strings.Contains(notes, want.note) {
			t.Errorf("%s: notes %q, want %q", name, notes, want.note)
		}
	}
	// The scope stays this server's default, and the sign-in is renewed at its first use.
	if sheets := found["googleSheetsOAuth2Api full"]; !credentials.TokenNeedsRefresh(sheets.Fields, time.Now()) || strings.Contains(fmt.Sprint(sheets.Fields), google) {
		t.Error("the moved Google sign-in is not renewed, or asks for n8n's scopes")
	}
}

func TestWhatACredentialLosesOnTheWayIsSaid(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		kind, data string
		note       string
		fields     map[string]string
	}{
		"a tunnel":           {"postgres", `{"host":"h","database":"d","user":"u","password":"PW","ssl":"allow","sshTunnel":true,"sshHost":"HIDDEN"}`, "not taken over: sshTunnel", map[string]string{"sslMode": "disable"}},
		"no TLS in n8n":      {"postgres", `{"host":"h","database":"d","user":"u","password":"PW","ssl":"allow"}`, "SSL mode is disable", map[string]string{"sslMode": "disable"}},
		"any certificate":    {"postgres", `{"host":"h","database":"d","user":"u","password":"PW","allowUnauthorizedCerts":true}`, "", map[string]string{"sslMode": "require"}},
		"an organization":    {"openAiApi", `{"apiKey":"PW","organizationId":"org-HIDDEN"}`, "not taken over: organizationId", nil},
		"a secret elsewhere": {"telegramApi", `{"accessToken":"={{ $secrets.vault.HIDDEN }}"}`, "enter it here by hand", nil},
		"not for requests":   {"httpBearerAuth", `{"token":"PW","allowedHttpRequestDomains":"none"}`, "fill in Allowed hosts here, or it may go to any host", nil},
		"no domain at all":   {"httpBearerAuth", `{"token":"PW","allowedHttpRequestDomains":"domains","allowedDomains":" , "}`, "fill in Allowed hosts here, or it may go to any host", nil},
		"computed domains":   {"httpBearerAuth", `{"token":"PW","allowedHttpRequestDomains":"domains","allowedDomains":"={{ $secrets.HIDDEN }}"}`, "n8n read allowedDomains from an expression", nil},
		"no name":            {"httpBearerAuth", `{"token":"PW"}`, "it has no name", nil},
		"a key of its own":   {"httpBasicAuth", `{"user":"u","password":"=PW"}`, "password from an expression", nil},
		"no impersonation":   {"googleApi", `{"privateKey":"PW","inpersonate":false,"delegatedEmail":"a@b.example"}`, "", map[string]string{"delegatedEmail": ""}},
	} {
		called := "One"
		if name == "no name" {
			called = " "
		}
		moved, err := n8n.MoveCredentials(fmt.Appendf(nil, `{"name":%q,"type":%q,"data":%s}`, called, test.kind, test.data), credentialTypes(t))
		if err != nil || len(moved) != 1 {
			t.Fatalf("%s: %v, %v", name, moved, err)
		}
		shown := strings.Join(moved[0].Notes, "; ") + moved[0].Problem
		if len(moved[0].AllowedDomains) > 0 {
			t.Errorf("%s: allowed domains %q", name, moved[0].AllowedDomains)
		}
		if !strings.Contains(shown, test.note) || test.note == "" && shown != "" || strings.Contains(shown, "HIDDEN") || strings.Contains(shown, "PW") {
			t.Errorf("%s: says %q, want %q", name, shown, test.note)
		}
		for field, want := range test.fields {
			if moved[0].Fields[field] != want {
				t.Errorf("%s: %s = %q, want %q", name, field, moved[0].Fields[field], want)
			}
		}
	}
}

func TestAFileThatHoldsNoReadableCredentialsIsRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		file string
		want error
	}{
		"still encrypted":  {`[{"name":"A","type":"telegramApi","data":"U2FsdGVkX1HIDDEN"}]`, n8n.ErrEncryptedCredentials},
		"workflows":        {`[{"name":"A","nodes":[],"connections":{}}]`, n8n.ErrNoCredentials},
		"something else":   {`"HIDDEN"`, n8n.ErrNoCredentials},
		"a list of values": {`["HIDDEN"]`, n8n.ErrNoCredentials},
	} {
		if _, err := n8n.MoveCredentials(json.RawMessage(test.file), credentialTypes(t)); !errors.Is(err, test.want) || strings.Contains(err.Error(), "HIDDEN") {
			t.Errorf("%s: %v", name, err)
		}
	}
	moved, err := n8n.MoveCredentials([]byte(`[]`), nil)
	if err != nil || len(moved) != 0 {
		t.Errorf("an empty export = %v, %v", moved, err)
	}
	moved, err = n8n.MoveCredentials([]byte(`[{"name":"Free","type":"openAiApi","data":{"apiKey":"x"},"isManaged":true}]`), credentialTypes(t))
	if err != nil || moved[0].Problem == "" {
		t.Errorf("n8n's own credential = %v, %v", moved, err)
	}
}
