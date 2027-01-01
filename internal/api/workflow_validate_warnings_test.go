package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What the editor shows a person beside a node, a dry run says to whoever wrote
// the document elsewhere: an expression stored as text, and a credential a run
// would stop at.
func TestADryRunWarnsOfWhatTheEditorWouldShow(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner, stranger := keys["owner"], keys["acme"]
	if stranger == "" {
		t.Fatal("the fixture has no second workspace")
	}
	agent := mintScopedKey(t, server, owner, "agent", map[string]any{"scopes": []string{"workflow:write"}})
	create := func(key string, body map[string]any) string {
		id, _ := server.callJSON(t, http.MethodPost, "/api/v1/credentials", key, body, http.StatusCreated)["id"].(string)
		return id
	}
	plain := create(owner, map[string]any{"name": "Partner", "type": "httpHeaderAuth",
		"fields": map[string]string{"name": "X-Key", "value": "secret"}, "allowedDomains": []string{"partner.test"}})
	unconnected := create(owner, map[string]any{"name": "Our mailbox", "type": "gmailOAuth2",
		"fields": map[string]string{"clientId": "id.apps.test", "clientSecret": "secret"}})
	theirs := create(stranger, map[string]any{"name": "Not yours", "type": "httpHeaderAuth",
		"fields": map[string]string{"name": "X-Key", "value": "secret"}, "allowedDomains": []string{"partner.test"}})

	request := func(change func(*workflow.Node)) workflow.Document {
		call := workflow.Node{ID: "call", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"method": "GET", "url": "https://partner.test/orders", "authentication": "none"}}
		change(&call)
		return documentReferencing("Warned", call)
	}
	set := func(key string, value any) func(*workflow.Node) {
		return func(call *workflow.Node) { call.Parameters[key] = value }
	}
	attach := func(credentialType, id string) func(*workflow.Node) {
		return func(call *workflow.Node) { call.Credentials = map[string]string{credentialType: id} }
	}

	for name, test := range map[string]struct {
		change func(*workflow.Node)
		field  string // the end of it; "" wants no warning
		says   string
	}{
		"an expression as text":  {set("url", "https://partner.test/{{ $json.id }}"), "/parameters/url", `"mode":"expression"`},
		"the way n8n writes one": {set("url", "={{ $('Fetch').item.json.url }}"), "/parameters/url", "as plain text"},
		"deep in a list": {func(call *workflow.Node) {
			call.Parameters["sendQuery"] = true
			call.Parameters["queryParameters"] = []any{map[string]any{"name": "q", "value": "{{$now}}"}}
		}, "/parameters/queryParameters/0/value", "as plain text"},
		"an expression":           {set("url", map[string]any{"mode": "expression", "value": "https://partner.test/{{ $json.id }}"}), "", ""},
		"braces of another maker": {set("body", "Hello {{name}}, pay {{ amount }} $"), "", ""},
		"code": {func(call *workflow.Node) {
			call.Type, call.Parameters = "kilasflow.jsCode", map[string]any{"jsCode": "return [{json: {text: `{{ $json.id }}`}}]"}
		}, "", ""},
		"a disabled node":        {func(call *workflow.Node) { call.Disabled, call.Parameters["url"] = true, "{{ $json.url }}" }, "", ""},
		"another product's name": {set("jsonBody", "{}"), "/parameters/jsonBody", `has no parameter "jsonBody", but it has "body"`},
		"a name of nobody":       {set("colour", "red"), "/parameters/colour", `has no parameter "colour": what it doesn't know, it ignores`},
		"a choice of nobody":     {set("authentication", "httpHeaderAuth"), "/parameters/authentication", "which is none of its choices: none, genericCredentialType"},
		"a choice by expression": {set("authentication", map[string]any{"mode": "expression", "value": "{{ 'none' }}"}), "", ""},
		"options nobody chose":   {set("options", map[string]any{}), "", ""},
		"what an old document holds": {func(call *workflow.Node) {
			call.Type, call.Parameters = "kilasflow.embeddings", map[string]any{"mode": "cluster", "model": "m"}
		}, "", ""},
		"an option of nobody": {func(call *workflow.Node) {
			call.Type, call.Parameters = "kilasflow.webhook", map[string]any{"path": "a", "options": map[string]any{"ignoreBotz": true}}
		}, "/parameters/options/ignoreBotz", `has no option "options.ignoreBotz"`},
		"a credential":               {attach("httpHeaderAuth", plain), "", ""},
		"one that is not connected":  {attach("gmailOAuth2", unconnected), "/credentials/gmailOAuth2", `"Our mailbox" is not connected yet`},
		"one that is gone":           {attach("httpHeaderAuth", "cred_gone"), "/credentials/httpHeaderAuth", "cred_gone does not exist in this workspace"},
		"one of another workspace's": {attach("httpHeaderAuth", theirs), "/credentials/httpHeaderAuth", theirs + " does not exist in this workspace"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, key := range []string{owner, agent} {
				answer := server.callJSON(t, http.MethodPost, "/api/v1/workflows/validate", key, workflowDraft(request(test.change)), http.StatusOK)
				warnings, _ := answer["warnings"].([]any)
				if test.field == "" {
					for _, entry := range warnings {
						t.Errorf("warned of %v, want nothing", entry)
					}
					continue
				}
				if len(warnings) != 1 {
					t.Fatalf("warnings = %v, want one", warnings)
				}
				warning, _ := warnings[0].(map[string]any)
				field, _ := warning["field"].(string)
				reason, _ := warning["reason"].(string)
				if !strings.HasSuffix(field, test.field) || !strings.Contains(reason, test.says) || warning["nodeId"] != "call" {
					t.Errorf("warning = %v, want %s at %s", warning, test.says, test.field)
				}
				if strings.Contains(reason, "Not yours") {
					t.Error("the warning names another workspace's credential")
				}
			}
		})
	}
}

// What an embed session may know of a credential is its grant's business.
func TestADryRunTellsAnEmbedSessionNothingAboutCredentials(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	owner := keys["owner"]
	id := server.createWorkflowAs(t, owner, "Embedded")
	token := mintEmbedSessionAs(t, server, owner, id, "workflow:read", "workflow:write")
	call := workflow.Node{ID: "call", Name: "Call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"method": "GET", "url": "https://partner.test", "authentication": "none"},
		Credentials: map[string]string{"httpHeaderAuth": "cred_gone"}}
	got := embedRequest(t, server.handler, token, http.MethodPost, "/api/v1/workflows/validate", workflowDraft(documentReferencing("Embedded", call)))
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), "does not exist") {
		t.Errorf("validate = %d %s, want no word about the credential", got.Code, got.Body)
	}
}
