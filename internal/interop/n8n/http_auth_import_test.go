package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// FEAT-c81kp3: the HTTP Request's authentication modes and multipart bodies
// import as runnable, and the report names the credential type to create.

func httpFixture(typeVersion, parameters, credentials string) string {
	return `{
	  "name": "HTTP auth",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Call","type":"n8n-nodes-base.httpRequest","typeVersion":` + typeVersion + `,"position":[220,0],
	     "parameters":` + parameters + `,"credentials":` + credentials + `}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Call","type":"main","index":0}]]}}
	}`
}

// Template 18862's shape: a Whisper transcription signed with the OpenAI
// credential, uploading the item's audio as a multipart form.
const transcriptionParameters = `{
  "method": "POST", "url": "https://api.openai.com/v1/audio/transcriptions",
  "authentication": "predefinedCredentialType", "nodeCredentialType": "openAiApi",
  "sendBody": true, "contentType": "multipart-form-data",
  "bodyParameters": {"parameters": [
    {"parameterType": "formBinaryData", "name": "file", "inputDataFieldName": "data"},
    {"name": "model", "value": "whisper-1"},
    {"name": "language", "value": "={{ $json.lang }}"}
  ]},
  "options": {}
}`

func TestPredefinedCredentialAndMultipartImportAsRunnable(t *testing.T) {
	t.Parallel()
	result := importFixture(t, httpFixture("4.2", transcriptionParameters, `{"openAiApi":{"id":"7","name":"OpenAI account"}}`))
	imported := nodeByName(result.Document, "Call")

	if imported.Parameters["authentication"] != nodes.HTTPAuthPredefined || imported.Parameters["nodeCredentialType"] != "openAiApi" {
		t.Fatalf("auth parameters = %v", imported.Parameters)
	}
	if imported.Parameters["bodyType"] != "multipart" {
		t.Fatalf("bodyType = %v", imported.Parameters["bodyType"])
	}
	parts, _ := imported.Parameters["formParts"].(map[string]any)[nodes.HTTPFormPartsGroup].([]any)
	if len(parts) != 3 {
		t.Fatalf("formParts = %v", imported.Parameters["formParts"])
	}
	file, _ := parts[0].(map[string]any)
	if file["parameterType"] != nodes.HTTPFormBinary || file["name"] != "file" || file["inputDataFieldName"] != "data" {
		t.Fatalf("file part = %v", file)
	}
	if model, _ := parts[1].(map[string]any); model["parameterType"] != nodes.HTTPFormText || model["value"] != "whisper-1" {
		t.Fatalf("model part = %v", model)
	}

	for _, issue := range result.Unsupported {
		if issue.Field == "contentType" {
			t.Fatalf("multipart is still reported: %v", issue)
		}
	}
	bound, found := issueOn(result, "credentials")
	if !found || bound.Severity != n8n.SeverityBlocking ||
		!strings.Contains(bound.Reason, `KilasFlow "OpenAI" credential (type openAiApi)`) {
		t.Fatalf("credentials issue = %+v, want it to name the type to create", bound)
	}
	named, found := issueOn(result, "nodeCredentialType")
	if !found || named.Severity != n8n.SeverityLossy || !strings.Contains(named.Reason, "openAiApi") {
		t.Fatalf("nodeCredentialType issue = %+v", named)
	}

	// Attaching the credential it names is all it takes to compile.
	document := result.Document
	document.ID = "wf_transcribe"
	for index := range document.Nodes {
		if document.Nodes[index].Name == "Call" {
			document.Nodes[index].Credentials = map[string]string{"openAiApi": "cred-1"}
		}
	}
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() with the named credential attached error = %v", err)
	}

	// And it goes back to n8n as it came.
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var call n8n.Node
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Call" {
			call = candidate
		}
	}
	if call.Parameters["contentType"] != "multipart-form-data" || call.Parameters["authentication"] != "predefinedCredentialType" ||
		call.Parameters["nodeCredentialType"] != "openAiApi" {
		t.Fatalf("exported parameters = %v", call.Parameters)
	}
	entries, _ := call.Parameters["bodyParameters"].(map[string]any)["parameters"].([]any)
	if len(entries) != 3 {
		t.Fatalf("exported bodyParameters = %v", call.Parameters["bodyParameters"])
	}
	if first, _ := entries[0].(map[string]any); first["parameterType"] != "formBinaryData" || first["inputDataFieldName"] != "data" {
		t.Fatalf("exported file part = %v", first)
	}
}

func TestPredefinedCredentialKilasFlowLacksIsBlockedByName(t *testing.T) {
	t.Parallel()
	result := importFixture(t, httpFixture("4.2", `{
	  "method": "POST", "url": "https://api.stripe.com/v1/charges",
	  "authentication": "predefinedCredentialType", "nodeCredentialType": "stripeApi"
	}`, `{"stripeApi":{"id":"9","name":"Stripe account"}}`))
	issue, found := issueOn(result, "nodeCredentialType")
	if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "no credential type") {
		t.Fatalf("issue = %+v, want a blocking issue naming the missing type", issue)
	}
	bound, _ := issueOn(result, "credentials")
	if !strings.Contains(bound.Reason, "KilasFlow has no stripeApi credential type") {
		t.Fatalf("credentials issue = %q", bound.Reason)
	}
}

func TestGenericAuthTypesImport(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, version, parameters string
		wantType                  string
		blocking                  bool
	}{
		{"generic oAuth2Api", "4.2", `{"url":"https://api.example.com","authentication":"genericCredentialType","genericAuthType":"oAuth2Api"}`, credentials.OAuth2Type, false},
		{"generic header", "4.2", `{"url":"https://api.example.com","authentication":"genericCredentialType","genericAuthType":"httpHeaderAuth"}`, "httpHeaderAuth", false},
		{"generic digest", "4.2", `{"url":"https://api.example.com","authentication":"genericCredentialType","genericAuthType":"httpDigestAuth"}`, "httpDigestAuth", true},
		{"v1 oAuth2", "1", `{"url":"https://api.example.com","authentication":"oAuth2"}`, credentials.OAuth2Type, false},
		{"v1 oAuth1", "1", `{"url":"https://api.example.com","authentication":"oAuth1"}`, "oAuth1Api", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := importFixture(t, httpFixture(test.version, test.parameters, `{}`))
			imported := nodeByName(result.Document, "Call")
			if imported.Parameters["authentication"] != nodes.HTTPAuthGeneric || imported.Parameters["genericAuthType"] != test.wantType {
				t.Fatalf("parameters = %v", imported.Parameters)
			}
			blocked := false
			named := false
			for _, issue := range result.Unsupported {
				if issue.NodeName != "Call" {
					continue
				}
				blocked = blocked || issue.Severity == n8n.SeverityBlocking
				named = named || strings.Contains(issue.Reason, test.wantType)
			}
			if blocked != test.blocking || !named {
				t.Fatalf("issues = %+v, want blocking=%v and the type named", result.Unsupported, test.blocking)
			}
		})
	}
}

func TestHTTPRequestExportsTheGenericCredentialItCarries(t *testing.T) {
	t.Parallel()
	result := importFixture(t, httpFixture("4.2", `{"url":"https://api.example.com"}`, `{}`))
	document := result.Document
	for index := range document.Nodes {
		if document.Nodes[index].Name == "Call" {
			document.Nodes[index].Credentials = map[string]string{"httpHeaderAuth": "cred-1"}
		}
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Call" && (candidate.Parameters["authentication"] != "genericCredentialType" || candidate.Parameters["genericAuthType"] != "httpHeaderAuth") {
			t.Fatalf("exported = %v, want n8n told which generic credential signs it", candidate.Parameters)
		}
	}
}

// A node whose generic mode names no type signs with the first attached
// generic credential; n8n's generic mode has no such default, so the export
// names the type that signs — or says none, when nothing is attached.
func TestHTTPRequestExportsGenericModeWithoutATypeAsN8NReadsIt(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		attached map[string]string
		want     map[string]any
	}{
		{"attached", map[string]string{"httpBearerAuth": "cred-1"}, map[string]any{"authentication": "genericCredentialType", "genericAuthType": "httpBearerAuth"}},
		{"nothing attached", nil, map[string]any{"authentication": "none", "genericAuthType": nil}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := importFixture(t, httpFixture("4.2", `{"url":"https://api.example.com"}`, `{}`))
			document := result.Document
			for index := range document.Nodes {
				if document.Nodes[index].Name == "Call" {
					document.Nodes[index].Parameters["authentication"] = nodes.HTTPAuthGeneric
					document.Nodes[index].Credentials = test.attached
				}
			}
			exported, err := n8n.Export(document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			for _, candidate := range exported.Document.Nodes {
				if candidate.Name != "Call" {
					continue
				}
				for key, want := range test.want {
					if got := candidate.Parameters[key]; got != want {
						t.Fatalf("exported %s = %v, want %v (parameters %v)", key, got, want, candidate.Parameters)
					}
				}
			}
		})
	}
}

// Templates 2783 and 13270's shape: an HTTP Request in Predefined Credential
// Type mode signed with n8n's Google Analytics or GitHub credential imports as
// a credential to attach, not as a node that cannot run.
func TestPredefinedGitHubAndGoogleAnalyticsImportAsRunnable(t *testing.T) {
	t.Parallel()
	for _, typeID := range []string{"githubApi", credentials.GoogleAnalyticsOAuthType} {
		t.Run(typeID, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, httpFixture("4.2", `{
			  "method": "GET", "url": "https://api.example.test/x",
			  "authentication": "predefinedCredentialType", "nodeCredentialType": "`+typeID+`"
			}`, `{"`+typeID+`":{"id":"3","name":"Account"}}`))
			named, found := issueOn(result, "nodeCredentialType")
			if !found || named.Severity == n8n.SeverityBlocking {
				t.Fatalf("nodeCredentialType issue = %+v, want a credential to create, not a blocker", named)
			}
			document := result.Document
			document.ID = "wf_predefined"
			for index := range document.Nodes {
				if document.Nodes[index].Name == "Call" {
					document.Nodes[index].Credentials = map[string]string{typeID: "cred-1"}
				}
			}
			if _, err := workflow.Compile(document, registry(t)); err != nil {
				t.Fatalf("Compile() with %s attached error = %v", typeID, err)
			}
		})
	}
}

// The service types n8n's templates sign HTTP Requests with in Predefined
// Credential Type mode after GitHub: each imports as a credential to create,
// named by its KilasFlow display name, and the node compiles once one is
// attached. A type this server lacks still blocks.
func TestPredefinedServiceCredentialTypesImportAsRunnable(t *testing.T) {
	t.Parallel()
	for typeID, displayName := range map[string]string{
		"todoistApi": "Todoist", "googlePalmApi": "Google Gemini (native API)", "virusTotalApi": "VirusTotal",
		"supabaseApi": "Supabase", "zendeskApi": "Zendesk", "notionApi": "Notion", "cloudflareApi": "Cloudflare",
		"googleOAuth2Api": "Google OAuth2 API", "googleAdsOAuth2Api": "Google Ads OAuth2", "wooCommerceApi": "WooCommerce",
	} {
		t.Run(typeID, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, httpFixture("4.2", `{
			  "method": "POST", "url": "https://api.example.test/v1/items",
			  "authentication": "predefinedCredentialType", "nodeCredentialType": "`+typeID+`",
			  "sendBody": true, "specifyBody": "json", "jsonBody": "={{ JSON.stringify($json) }}"
			}`, `{"`+typeID+`":{"id":"3","name":"Account"}}`))
			named, found := issueOn(result, "nodeCredentialType")
			if !found || named.Severity == n8n.SeverityBlocking {
				t.Fatalf("nodeCredentialType issue = %+v, want a credential to create, not a blocker", named)
			}
			want := `create a KilasFlow "` + displayName + `" credential (type ` + typeID + `)`
			if !strings.Contains(named.Reason, want) {
				t.Errorf("reason = %q, want it to say %q", named.Reason, want)
			}
			call := nodeByName(result.Document, "Call")
			if call.Parameters["authentication"] != nodes.HTTPAuthPredefined || call.Parameters["nodeCredentialType"] != typeID {
				t.Fatalf("auth parameters = %v", call.Parameters)
			}
			document := result.Document
			document.ID = "wf_" + typeID
			for index := range document.Nodes {
				if document.Nodes[index].Name == "Call" {
					document.Nodes[index].Credentials = map[string]string{typeID: "cred-1"}
				}
			}
			if _, err := workflow.Compile(document, registry(t)); err != nil {
				t.Fatalf("Compile() with %s attached error = %v", typeID, err)
			}
			// And it goes back to n8n under the same name.
			exported, err := n8n.Export(document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			for _, candidate := range exported.Document.Nodes {
				if candidate.Name == "Call" && candidate.Parameters["nodeCredentialType"] != typeID {
					t.Errorf("exported nodeCredentialType = %v, want %s", candidate.Parameters["nodeCredentialType"], typeID)
				}
			}
		})
	}
	result := importFixture(t, httpFixture("4.2", `{
	  "url": "https://api.example.test", "authentication": "predefinedCredentialType", "nodeCredentialType": "zohoCrmOAuth2Api"
	}`, `{}`))
	if named, _ := issueOn(result, "nodeCredentialType"); named.Severity != n8n.SeverityBlocking {
		t.Errorf("a type this server lacks = %+v, want it blocking", named)
	}
}
