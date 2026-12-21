package n8n_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// httpWithCredentials is a manual trigger feeding one HTTP Request-shaped
// node named Call of the given type and version, with the given parameters and
// a credentials map listing each type.
func httpWithCredentials(nodeType string, version float64, parameters string, listed ...string) []byte {
	references := make([]string, 0, len(listed))
	for _, credentialType := range listed {
		references = append(references, fmt.Sprintf(`%q:{"id":"7","name":"%s account"}`, credentialType, credentialType))
	}
	return []byte(fmt.Sprintf(`{"name":"HTTP","nodes":[
	  {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"b","name":"Call","type":%q,"typeVersion":%v,"position":[220,0],"parameters":%s,"credentials":{%s}}],
	  "connections":{"Manual":{"main":[[{"node":"Call","type":"main","index":0}]]}}}`,
		nodeType, version, parameters, strings.Join(references, ",")))
}

// callCredentialIssues splits the credentials issues on the Call node into
// the blocking one (at most one) and the notes about unused credentials.
func callCredentialIssues(t *testing.T, result n8n.ImportResult) (blocking []n8n.ImportIssue, unused []n8n.ImportIssue) {
	t.Helper()
	for _, issue := range result.Unsupported {
		if issue.NodeName != "Call" || issue.Field != "credentials" {
			continue
		}
		switch issue.Severity {
		case n8n.SeverityBlocking:
			blocking = append(blocking, issue)
		case n8n.SeverityDropped:
			unused = append(unused, issue)
		default:
			t.Errorf("credentials issue with severity %s: %s", issue.Severity, issue.Reason)
		}
	}
	if len(blocking) > 1 || len(unused) > 1 {
		t.Fatalf("want at most one of each, got blocking %+v unused %+v", blocking, unused)
	}
	return blocking, unused
}

// n8n keeps a credential chosen under an earlier authentication setting in the
// node's credentials map and reads only the one its current mode names. The
// import asks for that one and notes the rest without blocking on them.
func TestHTTPRequestAsksOnlyForTheCredentialItsAuthenticationUses(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		nodeType   string
		version    float64
		parameters string
		listed     []string
		// used is the types the blocking issue names; empty means none.
		used []string
		// unused is the types the dropped note names; empty means no note.
		unused []string
	}{
		{
			name: "predefined with a stale predefined", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://api.anthropic.com/v1/messages","authentication":"predefinedCredentialType","nodeCredentialType":"anthropicApi"}`,
			listed:     []string{"anthropicApi", "googlePalmApi"}, used: []string{"anthropicApi"}, unused: []string{"googlePalmApi"},
		},
		{
			name: "predefined with a stale generic", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://graph.facebook.com/v19.0/me","authentication":"predefinedCredentialType","nodeCredentialType":"facebookGraphApi"}`,
			listed:     []string{"facebookGraphApi", "httpHeaderAuth"}, used: []string{"facebookGraphApi"}, unused: []string{"httpHeaderAuth"},
		},
		{
			name: "generic with a stale predefined", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpHeaderAuth"}`,
			listed:     []string{"httpHeaderAuth", "openAiApi"}, used: []string{"httpHeaderAuth"}, unused: []string{"openAiApi"},
		},
		{
			name: "legacy header auth", nodeType: "n8n-nodes-base.httpRequest", version: 1,
			parameters: `{"url":"https://example.com","authentication":"headerAuth"}`,
			listed:     []string{"httpBasicAuth", "httpHeaderAuth"}, used: []string{"httpHeaderAuth"}, unused: []string{"httpBasicAuth"},
		},
		{
			name: "none with leftovers", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"none"}`,
			listed:     []string{"httpHeaderAuth", "openAiApi"}, unused: []string{"httpHeaderAuth", "openAiApi"},
		},
		{
			name: "no authentication parameter is None", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com"}`,
			listed:     []string{"httpQueryAuth"}, unused: []string{"httpQueryAuth"},
		},
		{
			name: "mode chosen by an expression keeps all", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"={{ $json.mode }}"}`,
			listed:     []string{"httpHeaderAuth", "openAiApi"}, used: []string{"httpHeaderAuth", "openAiApi"},
		},
		{
			name: "type chosen by an expression keeps all", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"predefinedCredentialType","nodeCredentialType":"={{ $json.type }}"}`,
			listed:     []string{"anthropicApi", "openAiApi"}, used: []string{"anthropicApi", "openAiApi"},
		},
		{
			name: "SSL certificates provided", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpBasicAuth","provideSslCertificates":true}`,
			listed:     []string{"httpBasicAuth", "httpSslAuth", "openAiApi"}, used: []string{"httpBasicAuth", "httpSslAuth"}, unused: []string{"openAiApi"},
		},
		{
			name: "SSL credential left from an earlier setting", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpBasicAuth"}`,
			listed:     []string{"httpBasicAuth", "httpSslAuth"}, used: []string{"httpBasicAuth"}, unused: []string{"httpSslAuth"},
		},
		{
			name: "SSL certificates provided by an expression", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"none","provideSslCertificates":"={{ $json.mtls }}"}`,
			listed:     []string{"httpSslAuth", "openAiApi"}, used: []string{"httpSslAuth"}, unused: []string{"openAiApi"},
		},
		{
			// Only a credential from an earlier setting is listed: the type the
			// current one names is still what the node reads, and blocks.
			name: "predefined with only a stale credential", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`,
			listed:     []string{"googlePalmApi"}, used: []string{"openAiApi"}, unused: []string{"googlePalmApi"},
		},
		{
			name: "generic with only a stale credential", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpHeaderAuth"}`,
			listed:     []string{"openAiApi"}, used: []string{"httpHeaderAuth"}, unused: []string{"openAiApi"},
		},
		{
			name: "legacy mode with only a stale credential", nodeType: "n8n-nodes-base.httpRequest", version: 1,
			parameters: `{"url":"https://example.com","authentication":"queryAuth"}`,
			listed:     []string{"httpBasicAuth"}, used: []string{"httpQueryAuth"}, unused: []string{"httpBasicAuth"},
		},
		{
			// Version 3 and later have no Header Auth mode: the node reads no
			// credential for it and sent the request unsigned.
			name: "a stray version 1 mode on version 4.2", nodeType: "n8n-nodes-base.httpRequest", version: 4.2,
			parameters: `{"url":"https://example.com","authentication":"headerAuth"}`,
			listed:     []string{"httpHeaderAuth"}, unused: []string{"httpHeaderAuth"},
		},
		{
			name: "HTTP Request Tool", nodeType: "n8n-nodes-base.httpRequestTool", version: 4.2,
			parameters: `{"url":"https://api.openai.com/v1/models","toolDescription":"Lists models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`,
			listed:     []string{"httpHeaderAuth", "openAiApi"}, used: []string{"openAiApi"}, unused: []string{"httpHeaderAuth"},
		},
		{
			name: "LangChain HTTP Request Tool", nodeType: "@n8n/n8n-nodes-langchain.toolHttpRequest", version: 1.1,
			parameters: `{"url":"https://example.com","toolDescription":"Calls it","authentication":"genericCredentialType","genericAuthType":"httpQueryAuth"}`,
			listed:     []string{"httpQueryAuth", "openAiApi"}, used: []string{"httpQueryAuth"}, unused: []string{"openAiApi"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result, err := n8n.Import(httpWithCredentials(test.nodeType, test.version, test.parameters, test.listed...), registry(t))
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			blocking, unused := callCredentialIssues(t, result)
			if len(test.used) == 0 {
				if len(blocking) != 0 {
					t.Fatalf("no listed credential is in use, but the import blocks: %s", blocking[0].Reason)
				}
			} else {
				if len(blocking) != 1 {
					t.Fatalf("want one blocking credentials issue, got none")
				}
				reason := blocking[0].Reason
				for _, credentialType := range append(slices.Clone(test.listed), test.used...) {
					named := strings.Contains(reason, credentialType+" ")
					if want := slices.Contains(test.used, credentialType); named != want {
						t.Errorf("blocking issue names %s = %v, want %v: %s", credentialType, named, want, reason)
					}
				}
			}
			if len(test.unused) == 0 {
				if len(unused) != 0 {
					t.Fatalf("every listed credential is in use, but a note says otherwise: %s", unused[0].Reason)
				}
				return
			}
			if len(unused) != 1 {
				t.Fatalf("want one note on the unused credentials, got none")
			}
			note := unused[0].Reason
			if !strings.Contains(note, "its authentication setting does not read") || !strings.Contains(note, "earlier setting") ||
				!strings.Contains(note, "left behind and need") || !strings.Contains(note, "nothing attached") {
				t.Errorf("note does not say the credential is not read and needs nothing attached: %s", note)
			}
			for _, credentialType := range test.listed {
				if named := strings.Contains(note, credentialType); named != slices.Contains(test.unused, credentialType) {
					t.Errorf("note names %s = %v: %s", credentialType, named, note)
				}
			}
			if len(unused[0].CredentialTypes) != 0 {
				t.Errorf("a note on unused credentials offers types to attach: %v", unused[0].CredentialTypes)
			}
			// The node arrives unbound either way: no n8n reference is kept.
			for _, imported := range result.Document.Nodes {
				if imported.Name == "Call" && len(imported.Credentials) != 0 {
					t.Errorf("imported node carries credentials %v", imported.Credentials)
				}
			}
		})
	}
}

// The predefined case names exactly the type to create, and no other.
func TestHTTPRequestCredentialAdviceNamesOnlyTheUsedType(t *testing.T) {
	t.Parallel()
	result, err := n8n.Import(httpWithCredentials("n8n-nodes-base.httpRequest", 4.2,
		`{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`,
		"httpHeaderAuth", "openAiApi"), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	blocking, _ := callCredentialIssues(t, result)
	if len(blocking) != 1 {
		t.Fatal("want one blocking credentials issue")
	}
	reason := blocking[0].Reason
	if !strings.Contains(reason, `this node used openAiApi "openAiApi account" in n8n`) || strings.Contains(reason, "httpHeaderAuth") {
		t.Errorf("reason = %s", reason)
	}
	if !slices.Equal(blocking[0].CredentialTypes, []string{"openAiApi"}) {
		t.Errorf("attachable types = %v, want [openAiApi]", blocking[0].CredentialTypes)
	}
}

func TestCredentialsInUse(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		nodeType   string
		version    float64
		parameters map[string]any
		listed     []string
		want       []string
	}{
		{"predefined", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "predefinedCredentialType", "nodeCredentialType": "anthropicApi"},
			[]string{"googlePalmApi", "anthropicApi"}, []string{"anthropicApi"}},
		{"none", "n8n-nodes-base.httpRequest", 4.2, map[string]any{"authentication": "none"}, []string{"httpHeaderAuth"}, []string{}},
		{"legacy OAuth2", "n8n-nodes-base.httpRequest", 1, map[string]any{"authentication": "oAuth2"}, []string{"oAuth2Api", "httpBasicAuth"}, []string{"oAuth2Api"}},
		{"unknown mode keeps all", "n8n-nodes-base.httpRequest", 4.2, map[string]any{"authentication": "somethingNew"}, []string{"b", "a"}, []string{"a", "b"}},
		{"generic without a type keeps all", "n8n-nodes-base.httpRequest", 4.2, map[string]any{"authentication": "genericCredentialType"}, []string{"httpHeaderAuth"}, []string{"httpHeaderAuth"}},
		{"legacy OAuth1", "n8n-nodes-base.httpRequest", 1, map[string]any{"authentication": "oAuth1"}, []string{"oAuth1Api", "httpBasicAuth"}, []string{"oAuth1Api"}},
		{"legacy digest", "n8n-nodes-base.httpRequest", 1, map[string]any{"authentication": "digestAuth"}, []string{"httpDigestAuth", "httpQueryAuth"}, []string{"httpDigestAuth"}},
		{"legacy query", "n8n-nodes-base.httpRequest", 1, map[string]any{"authentication": "queryAuth"}, []string{"httpQueryAuth", "httpHeaderAuth"}, []string{"httpQueryAuth"}},
		{"a version 3 node reads no legacy mode", "n8n-nodes-base.httpRequest", 3, map[string]any{"authentication": "basicAuth"}, []string{"httpBasicAuth"}, []string{}},
		{"a version 2 node reads no legacy mode", "n8n-nodes-base.httpRequest", 2, map[string]any{"authentication": "oAuth2"}, []string{"oAuth2Api"}, []string{}},
		{"the LangChain tool reads no legacy mode", "@n8n/n8n-nodes-langchain.toolHttpRequest", 1.1, map[string]any{"authentication": "headerAuth"}, []string{"httpHeaderAuth"}, []string{}},
		{"version 1 has no certificates", "n8n-nodes-base.httpRequest", 1,
			map[string]any{"authentication": "basicAuth", "provideSslCertificates": true}, []string{"httpBasicAuth", "httpSslAuth"}, []string{"httpBasicAuth"}},
		{"version 2 has no certificates", "n8n-nodes-base.httpRequest", 2,
			map[string]any{"authentication": "none", "provideSslCertificates": true}, []string{"httpSslAuth"}, []string{}},
		{"version 3 reads certificates", "n8n-nodes-base.httpRequest", 3,
			map[string]any{"authentication": "none", "provideSslCertificates": true}, []string{"httpSslAuth"}, []string{"httpSslAuth"}},
		{"certificates by an expression keep a listed one", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "none", "provideSslCertificates": "={{ $json.mtls }}"}, []string{"httpSslAuth", "httpHeaderAuth"}, []string{"httpSslAuth"}},
		{"certificates by an expression add no unlisted one", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth", "provideSslCertificates": "={{ $json.mtls }}"},
			[]string{"httpHeaderAuth"}, []string{"httpHeaderAuth"}},
		{"certificates on add the unlisted credential", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth", "provideSslCertificates": true},
			[]string{"httpHeaderAuth"}, []string{"httpHeaderAuth", "httpSslAuth"}},
		{"the type the mode names is in use though only a stale one is listed", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "predefinedCredentialType", "nodeCredentialType": "anthropicApi"}, []string{"googlePalmApi"}, []string{"anthropicApi"}},
		// With nothing listed the translator names the type to create and the
		// node does not block, as before: nothing is in use to attach.
		{"nothing listed", "n8n-nodes-base.httpRequest", 4.2,
			map[string]any{"authentication": "predefinedCredentialType", "nodeCredentialType": "anthropicApi"}, nil, []string{}},
		// n8n's own node is imported to call this workspace with no
		// credential, so the importer releases its n8nApi; the score does too.
		{"a released credential is not in use", "n8n-nodes-base.n8n", 1, map[string]any{"resource": "workflow", "operation": "getAll"}, []string{"n8nApi"}, []string{}},
		{"another node type keeps all", "n8n-nodes-base.telegram", 1.2, map[string]any{"authentication": "none"}, []string{"telegramApi"}, []string{"telegramApi"}},
		{"an unknown node type keeps all", "example.unknown", 1, nil, []string{"x"}, []string{"x"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := n8n.CredentialsInUse(test.nodeType, test.version, test.parameters, test.listed)
			if !slices.Equal(got, test.want) {
				t.Errorf("CredentialsInUse() = %v, want %v", got, test.want)
			}
		})
	}
}

// A node listing only a credential from an earlier setting still blocks on the
// type its current setting names, and offers that type to attach.
func TestHTTPRequestWithOnlyAStaleCredentialBlocksOnTheNamedType(t *testing.T) {
	t.Parallel()
	result, err := n8n.Import(httpWithCredentials("n8n-nodes-base.httpRequest", 4.2,
		`{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`,
		"googlePalmApi"), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	blocking, unused := callCredentialIssues(t, result)
	if len(blocking) != 1 || len(unused) != 1 {
		t.Fatalf("want one blocking issue and one note, got blocking %+v unused %+v", blocking, unused)
	}
	reason := blocking[0].Reason
	if !strings.Contains(reason, "openAiApi (which its authentication setting names, with no credential of that type attached)") ||
		!strings.Contains(reason, "create ") || strings.Contains(reason, "googlePalmApi") {
		t.Errorf("reason = %s", reason)
	}
	if !slices.Equal(blocking[0].CredentialTypes, []string{"openAiApi"}) {
		t.Errorf("attachable types = %v, want [openAiApi]", blocking[0].CredentialTypes)
	}
	if !strings.Contains(unused[0].Reason, "googlePalmApi") {
		t.Errorf("note = %s", unused[0].Reason)
	}
}

// A version 1 mode left on a later HTTP Request is one n8n's node does not
// read: it sent the request unsigned, so it imports with None and says so.
func TestHTTPRequestStrayLegacyModeImportsAsNone(t *testing.T) {
	t.Parallel()
	result, err := n8n.Import(httpWithCredentials("n8n-nodes-base.httpRequest", 4.2,
		`{"url":"https://example.com","authentication":"basicAuth"}`), registry(t))
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, node := range result.Document.Nodes {
		if node.Name == "Call" && node.Parameters["authentication"] != "none" {
			t.Errorf("authentication = %v, want none", node.Parameters["authentication"])
		}
	}
	noted := false
	for _, issue := range result.Unsupported {
		if issue.NodeName != "Call" {
			continue
		}
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue: %s", issue.Reason)
		}
		noted = noted || issue.Field == "authentication" && strings.Contains(issue.Reason, `"basicAuth"`) && strings.Contains(issue.Reason, "None")
	}
	if !noted {
		t.Errorf("no note on the stray mode: %+v", result.Unsupported)
	}
}
