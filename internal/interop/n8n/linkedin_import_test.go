package n8n_test

// The LinkedIn mapping. Each shape below was written here to match one n8n
// saves for its LinkedIn node at version 1; none is copied from a template.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const linkedInN8NType = "n8n-nodes-base.linkedIn"

func TestLinkedInImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.LinkedInNodeType != nodes.LinkedInNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.LinkedInNodeType, nodes.LinkedInNodeType)
	}
}

// issuesOn lists the import's issues on the Legacy node of a given severity.
func issuesOn(result n8n.ImportResult, severity n8n.IssueSeverity) []n8n.ImportIssue {
	var found []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Severity == severity && issue.Field != "credentials" {
			found = append(found, issue)
		}
	}
	return found
}

// Every shape n8n saves for a post imports as the native node with nothing
// blocking, passes the node's validator, keeps its expressions however deep
// they sit, and goes back out exactly as it came.
func TestLinkedInShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters string
		want       map[string]any
		lossy      string
	}{
		{
			name:       "person text from an expression",
			parameters: `{"person":"Zx9","text":"={{ $json.output }}","additionalFields":{}}`,
			want:       map[string]any{"person": "Zx9", "text": map[string]any{"mode": "expression", "value": "{{ $json.output }}"}},
		},
		{
			name:       "organization image",
			parameters: `{"postAs":"organization","organization":"1234567","text":"Hi","shareMediaCategory":"IMAGE","binaryPropertyName":"photo","additionalFields":{"title":"={{ $json.t }}"}}`,
			want: map[string]any{"postAs": "organization", "shareMediaCategory": "IMAGE", "binaryPropertyName": "photo",
				"additionalFields": map[string]any{"title": map[string]any{"mode": "expression", "value": "{{ $json.t }}"}}},
		},
		{
			name:       "article with every field and connections only",
			parameters: `{"authentication":"communityManagement","person":"Zx9","text":"Read","shareMediaCategory":"ARTICLE","additionalFields":{"originalUrl":"={{ $json.url }}","title":"T","description":"D","thumbnailBinaryPropertyName":"thumb","visibility":"CONNECTIONS"}}`,
			want:       map[string]any{"authentication": "communityManagement", "shareMediaCategory": "ARTICLE"},
		},
		{
			name:       "person left to the token",
			parameters: `{"text":"Hello"}`,
			want:       map[string]any{"text": "Hello"},
			lossy:      "the member the credential's token belongs to",
		},
		{
			name:       "organization with a member's visibility",
			parameters: `{"postAs":"organization","organization":"9","text":"x","additionalFields":{"visibility":"CONNECTIONS"}}`,
			want:       map[string]any{"organization": "9"},
			lossy:      "an organization's post is public",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, linkedInN8NType, 1, test.parameters)
			if imported.Type != nodes.LinkedInNodeType {
				t.Fatalf("imported as %s with %+v", imported.Type, result.Unsupported)
			}
			if blocking := issuesOn(result, n8n.SeverityBlocking); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			lossy := issuesOn(result, n8n.SeverityLossy)
			if test.lossy == "" && len(lossy) > 0 {
				t.Errorf("lossy issues: %+v", lossy)
			}
			if test.lossy != "" && (len(lossy) != 1 || !strings.Contains(lossy[0].Reason, test.lossy)) {
				t.Errorf("lossy issues = %+v, want one naming %q", lossy, test.lossy)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("parameter %s = %#v, want %#v", key, got, want)
				}
			}
			definition, _ := registry(t).Get(nodes.LinkedInNodeType, workflow.V(1))
			if err := definition.Validate(imported); err != nil {
				t.Errorf("Validate() = %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != linkedInN8NType || exported.TypeVersion != 1 || !reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
				t.Errorf("exported as %s %v %#v", exported.Type, exported.TypeVersion, exported.Parameters)
			}
		})
	}
}

// What the native node does not run arrives as the placeholder, naming it,
// and goes back out as n8n wrote it.
func TestLinkedInRefusesWhatTheNodeDoesNotRun(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ parameters, want string }{
		{`{"resource":"comment","text":"x"}`, `resource is "comment"`},
		{`{"operation":"delete","text":"x"}`, `operation is "delete"`},
		{`{"text":"x","shareMediaCategory":"VIDEO"}`, `shareMediaCategory is "VIDEO"`},
		{`{"text":"x","shareMediaCategory":"DOCUMENT"}`, `shareMediaCategory is "DOCUMENT"`},
		{`{"text":"x","postAs":"group"}`, `postAs is "group"`},
		{`{"text":"x","authentication":"oAuth1"}`, `authentication is "oAuth1"`},
		{`{"text":"x","additionalFields":{"feedDistribution":"NONE"}}`, "sets feedDistribution"},
	} {
		imported, result := importNode(t, linkedInN8NType, 1, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != linkedInN8NType ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s %#v", test.parameters, exported.Type, exported.Parameters)
		}
	}
	// A media category only an item settles imports; the node judges it per item.
	if imported, _ := importNode(t, linkedInN8NType, 1, `{"text":"x","shareMediaCategory":"={{ $json.kind }}"}`); imported.Type != nodes.LinkedInNodeType {
		t.Errorf("an expression media category imported as %s", imported.Type)
	}
}

// An article with no link imports as the node but blocks activation until one
// is set, and a parameter n8n's node never had is named as left behind.
func TestLinkedInImportNamesWhatIsMissingOrUnknown(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, linkedInN8NType, 1, `{"person":"Zx9","text":"x","shareMediaCategory":"ARTICLE","additionalFields":{"title":"T"}}`)
	if imported.Type != nodes.LinkedInNodeType {
		t.Fatalf("imported as %s", imported.Type)
	}
	if blocking := issuesOn(result, n8n.SeverityBlocking); len(blocking) != 1 || blocking[0].Field != "additionalFields.originalUrl" {
		t.Errorf("blocking = %+v, want the missing Original URL", blocking)
	}

	imported, result = importNode(t, linkedInN8NType, 1, `{"person":"Zx9","text":"x","shareAs":"me"}`)
	dropped := issuesOn(result, n8n.SeverityDropped)
	if len(dropped) != 1 || dropped[0].Field != "shareAs" {
		t.Errorf("dropped = %+v, want shareAs named", dropped)
	}
	if _, kept := imported.Parameters["shareAs"]; kept {
		t.Error("an unknown parameter was carried onto the node")
	}
}

// Both of n8n's LinkedIn credentials point at the one local type, and the
// node takes it.
func TestLinkedInCredentialsPointAtTheLocalType(t *testing.T) {
	t.Parallel()
	for _, n8nCredential := range []string{"linkedInOAuth2Api", "linkedInCommunityManagementOAuth2Api"} {
		if got := n8n.LocalCredentialTypes(n8nCredential, nodes.LinkedInNodeType); !containsAll(got, "linkedInOAuth2Api") {
			t.Errorf("LocalCredentialTypes(%s) = %v, want linkedInOAuth2Api among them", n8nCredential, got)
		}
	}
	catalog := registry(t)
	if definition, found := catalog.Lookup(nodes.LinkedInNodeType, workflow.V(1)); !found || !containsAll(definition.RequiredCredentials, "linkedInOAuth2Api") {
		t.Errorf("the node requires %v", definition.RequiredCredentials)
	}
	fixture := `{
	  "name": "Legacy",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Legacy","type":"n8n-nodes-base.linkedIn","typeVersion":1,"position":[220,0],
	     "parameters":{"authentication":"communityManagement","postAs":"organization","organization":"5","text":"x"},
	     "credentials":{"linkedInCommunityManagementOAuth2Api":{"id":"3","name":"LinkedIn CM"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Legacy","type":"main","index":0}]]}}
	}`
	result := importFixture(t, fixture)
	mentioned := false
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Field == "credentials" && strings.Contains(issue.Reason, "linkedInOAuth2Api") {
			mentioned = true
		}
	}
	if !mentioned {
		t.Errorf("issues = %+v, want the credential issue to name linkedInOAuth2Api", result.Unsupported)
	}
}

// The API version is this server's setting alone: it is left out of an export
// and the loss is named.
func TestLinkedInExportLeavesTheAPIVersionBehind(t *testing.T) {
	t.Parallel()
	imported, result := importNode(t, linkedInN8NType, 1, `{"person":"Zx9","text":"x"}`)
	for index := range result.Document.Nodes {
		if result.Document.Nodes[index].ID == imported.ID {
			result.Document.Nodes[index].Parameters["apiVersion"] = "202611"
		}
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	named := false
	for _, issue := range exported.Lossy {
		named = named || (issue.NodeName == "Legacy" && issue.Field == "apiVersion")
	}
	if !named {
		t.Errorf("lossy = %+v, want the API version named", exported.Lossy)
	}
	for _, candidate := range exported.Document.Nodes {
		if _, present := candidate.Parameters["apiVersion"]; candidate.Name == "Legacy" && present {
			t.Error("the API version was exported")
		}
	}
}
