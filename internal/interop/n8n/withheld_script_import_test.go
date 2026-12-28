package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The report of an import says what activation would refuse: a node set up with
// a script, in a workspace without the Code node.
func TestAnImportNamesAScriptTheWorkspaceMayNotRun(t *testing.T) {
	catalogue := registry(t)
	if err := catalogue.ApplyAvailability(node.AvailabilityRules{
		Deny: []node.AvailabilityRule{{Type: nodes.JSCodeNodeType, Tenant: "acme"}},
	}); err != nil {
		t.Fatalf("ApplyAvailability() error = %v", err)
	}
	for _, test := range []struct {
		tenant, parameters string
		blocked            bool
	}{
		{"acme", `{"type":"code","code":"return a.json.n - b.json.n;"}`, true},
		{"acme", `{"type":"random"}`, false},
		{"globex", `{"type":"code","code":"return a.json.n - b.json.n;"}`, false},
	} {
		result, err := n8n.Import([]byte(communityFixture("n8n-nodes-base.sort", 1, test.parameters)), workflow.CatalogFor(catalogue, test.tenant))
		if err != nil {
			t.Fatalf("Import() error = %v", err)
		}
		blocking := blockingFor(result, "Step")
		if test.blocked != (len(blocking) == 1 && blocking[0].Field == "code" && strings.Contains(blocking[0].Reason, "JavaScript is not available to this workspace")) || !test.blocked && len(blocking) != 0 {
			t.Errorf("%s %s: blocking issues = %+v, want blocked = %v", test.tenant, test.parameters, blocking, test.blocked)
		}
	}
}
