package nodes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The engine itself refuses the script of a tenant without the Code node, so a
// node that reaches it past the compiler runs nothing either.
func TestTheJavaScriptEngineRefusesATenantWithoutTheCodeNode(t *testing.T) {
	catalogue := node.NewRegistry()
	if err := nodes.RegisterAll(catalogue); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := catalogue.ApplyAvailability(node.AvailabilityRules{
		Deny: []node.AvailabilityRule{{Type: nodes.JSCodeNodeType, Tenant: "acme"}},
	}); err != nil {
		t.Fatalf("ApplyAvailability() error = %v", err)
	}
	for executorID, ir := range map[string]workflow.IRNode{
		nodes.JSCodeExecutorID:      jsNode(nodes.JSCodeNodeType, map[string]any{"jsCode": "return items;"}),
		nodes.ForeignCodeExecutorID: jsNode(nodes.ForeignCodeNodeType, map[string]any{"jsCode": "return items;"}),
		nodes.SortExecutorID:        jsNode(nodes.SortNodeType, map[string]any{"type": "code", "code": "return 0;"}),
	} {
		executor := jsExecutor(t, executorID, nodes.WithNodeCatalog(catalogue))
		run := func(tenant string) error {
			_, err := executor.Execute(context.Background(), ir, scores(), engine.Request{Execution: engine.ExecutionContext{TenantID: tenant}})
			return err
		}
		if err := run("acme"); err == nil || !strings.Contains(err.Error(), "JavaScript is not available to this workspace") {
			t.Errorf("%s for acme: error = %v, want it refused", executorID, err)
		}
		if err := run("globex"); err != nil {
			t.Errorf("%s for globex: error = %v", executorID, err)
		}
	}
}
