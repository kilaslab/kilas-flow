package n8n_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n has a name of its own for the deletion of media, and reads no other.
func TestWhatsAppMediaDeletionKeepsItsMeaningBothWays(t *testing.T) {
	t.Parallel()

	node, result := importNode(t, "n8n-nodes-base.whatsApp", 1, `{"resource":"media","operation":"mediaDelete","mediaDeleteId":"881203"}`)
	if node.Type != nodes.WhatsAppNodeType || node.Parameters["operation"] != nodes.WhatsAppOperationMediaDelete || len(blockingFor(result, "Legacy")) != 0 {
		t.Fatalf("imported as %s with %v, %+v, want the node's own Delete media", node.Type, node.Parameters, result.Unsupported)
	}
	if back := exportedLegacyNode(t, result); back.Parameters["operation"] != "mediaDelete" || back.Parameters["mediaDeleteId"] != "881203" {
		t.Errorf("exported with %v, want n8n's own name", back.Parameters)
	}
}
