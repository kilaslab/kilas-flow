package n8n_test

import (
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// n8n's Webhook hands an uploaded file over as binary data, so an imported one
// does, and the option that makes this server's do it is not written into a
// file for n8n, which knows no such option.
func TestAnImportedWebhookReceivesFiles(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		receives   bool
	}{
		"post":           {`"path":"p","httpMethod":"POST"`, true},
		"with options":   {`"path":"p","httpMethod":"PUT","options":{"binaryPropertyName":"doc","responseCode":201}`, true},
		"several":        {`"path":"p","multipleMethods":true,"httpMethod":["GET","POST"]`, true},
		"get":            {`"path":"p","httpMethod":"GET"`, false},
		"get by default": {`"path":"p"`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported := importFixture(t, fmt.Sprintf(`{"name":"Files","connections":{},"nodes":[
				{"id":"a","name":"Webhook","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],"parameters":{%s}}]}`, test.parameters))
			options, _ := imported.Document.Nodes[0].Parameters["options"].(map[string]any)
			if receives, _ := options["receiveFiles"].(bool); receives != test.receives {
				t.Errorf("options = %v, want receiveFiles %v", options, test.receives)
			}
			if name == "with options" && (options["binaryPropertyName"] != "doc" || options["responseCode"] != float64(201)) {
				t.Errorf("options = %v, want the author's own kept", options)
			}
			exported, err := n8n.Export(imported.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			written, _ := exported.Document.Nodes[0].Parameters["options"].(map[string]any)
			if _, leaked := written["receiveFiles"]; leaked {
				t.Errorf("exported options = %v", written)
			}
			if name == "with options" && written["binaryPropertyName"] != "doc" {
				t.Errorf("exported options = %v, want the prefix kept", written)
			}
			// Exporting does not change the workflow it was made from.
			if receives, _ := options["receiveFiles"].(bool); receives != test.receives {
				t.Errorf("exporting changed the workflow's options to %v", options)
			}
		})
	}
}
