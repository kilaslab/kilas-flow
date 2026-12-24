package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Without a mode of its own an HTTP Request signs with the type it names, and
// n8n's node needs the mode said.
func TestAnExportSaysTheModeOfASignIn(t *testing.T) {
	t.Parallel()
	exported, lossy := exportOf(t, registry(t), workflow.Node{ID: "a", Name: "N", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"url": "https://example.com", "genericAuthType": "httpBasicAuth"}})
	if exported.Parameters["authentication"] != "genericCredentialType" || exported.Parameters["genericAuthType"] != "httpBasicAuth" {
		t.Errorf("exported %v with %+v, want the generic mode and its type", exported.Parameters, lossy)
	}
}
