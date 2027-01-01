package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A template is imported as its site hands it out, by whoever sends it: the
// browser took the record off already, and the command line did not.
func TestATemplateImportsInsideItsRecord(t *testing.T) {
	const bare = `{"nodes":[{"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}],"connections":{}`
	for name, try := range map[string]struct{ payload, want string }{
		"bare":                    {bare + `}`, "Imported workflow"},
		"a template":              {`{"id":7,"name":"Daily digest","workflow":` + bare + `}}`, "Daily digest"},
		"inside a response":       {`{"workflow":{"id":7,"name":" Daily digest ","workflow":` + bare + `}}}`, "Daily digest"},
		"with a name of its own":  {`{"name":"Daily digest","workflow":` + bare + `,"name":"Digest"}}`, "Digest"},
		"a name that is no text":  {`{"name":[7],"workflow":` + bare + `}}`, "Imported workflow"},
		"a list of one":           {`[` + bare + `}]`, "Imported workflow"},
		"a workflow beside nodes": {bare + `,"workflow":{"nodes":[]}}`, "Imported workflow"},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := n8n.Import([]byte(try.payload), nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.Document.Name != try.want || len(result.Document.Nodes) != 1 {
				t.Errorf("imported %q with %d nodes, want %q with 1", result.Document.Name, len(result.Document.Nodes), try.want)
			}
		})
	}
	for _, payload := range []string{`{"workflow":"x"}`, `{"workflow":null}`, `[` + bare + `},` + bare + `}]`, `[]`, `{`} {
		if _, err := n8n.Import([]byte(payload), nil); err == nil {
			t.Errorf("%s was imported", payload)
		}
	}
}
