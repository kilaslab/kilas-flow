package templates

import (
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// An HTTP Request in predefined-credential mode takes exactly the type it
// names when that type can sign a request, as the compiler does; the score
// must not count it as a node that cannot take its credential.
func TestUnattachableAsksTheHTTPRequestWhichTypeItNames(t *testing.T) {
	t.Parallel()
	catalog := shippedCatalog(t)
	for _, test := range []struct {
		name, parameters, credential string
		missing                      []string
	}{
		{"predefined OpenAI", `{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`, "openAiApi", nil},
		{"predefined Mistral", `{"url":"https://api.mistral.ai/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"mistralCloudApi"}`, "mistralCloudApi", nil},
		{"names one type, carries another", `{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"openAiApi"}`, "mistralCloudApi", []string{"mistralCloudApi"}},
		{"generic mode with a predefined type", `{"url":"https://api.openai.com/v1/models","authentication":"genericCredentialType","genericAuthType":"httpHeaderAuth"}`, "openAiApi", []string{"openAiApi"}},
		{"a type KilasFlow has no definition for", `{"url":"https://example.myshopify.com/admin","authentication":"predefinedCredentialType","nodeCredentialType":"shopifyAccessTokenApi"}`, "shopifyAccessTokenApi", []string{"shopifyAccessTokenApi"}},
		{"type named by an expression", `{"url":"https://api.openai.com/v1/models","authentication":"predefinedCredentialType","nodeCredentialType":"={{ 'openAiApi' }}"}`, "openAiApi", []string{"openAiApi"}},
		{"a registered type that cannot sign", `{"url":"https://example.com","authentication":"predefinedCredentialType","nodeCredentialType":"postgres"}`, "postgres", []string{"postgres"}},
		{"generic header auth", `{"url":"https://example.com","authentication":"genericCredentialType","genericAuthType":"httpHeaderAuth"}`, "httpHeaderAuth", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			payload := []byte(`{"name":"HTTP","nodes":[
			  {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
			  {"id":"b","name":"Call","type":"n8n-nodes-base.httpRequest","typeVersion":4.2,"position":[220,0],"parameters":` + test.parameters + `,
			   "credentials":{"` + test.credential + `":{"id":"1","name":"x"}}}],
			  "connections":{"Manual":{"main":[[{"node":"Call","type":"main","index":0}]]}}}`)
			imported, err := n8n.Import(payload, catalog)
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			call := -1
			for index, current := range imported.Document.Nodes {
				if current.Name == "Call" {
					call = index
				}
			}
			if call < 0 {
				t.Fatal("imported workflow has no Call node")
			}
			got := unattachable([]string{test.credential}, imported.Document.Nodes[call], catalog)
			if !slices.Equal(got, test.missing) {
				t.Fatalf("unattachable() = %v, want %v", got, test.missing)
			}
		})
	}
}
