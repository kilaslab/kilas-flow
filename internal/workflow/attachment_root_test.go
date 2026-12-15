package workflow_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A trigger whose only input takes attachments (an MCP Server Trigger takes
// tools and puts out nothing) is where its workflow's runs start, so the
// graph has a root and its tools are connected to it. Without the mark the
// same graph has no root at all.
func TestATriggerTakingOnlyAttachmentsIsARoot(t *testing.T) {
	compile := func(root bool) error {
		_, err := workflow.Compile(workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mcp", Name: "MCP", Settings: map[string]any{},
			Nodes: []workflow.Node{
				{ID: "server", Name: "Server", Type: "kilasflow.mcpTrigger", TypeVersion: workflow.V(1)},
				{ID: "tool", Name: "Tool", Type: "kilasflow.thinkTool", TypeVersion: workflow.V(1)},
			},
			Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionTool,
				Source: workflow.Endpoint{NodeID: "tool", Port: "tool"}, Target: workflow.Endpoint{NodeID: "server", Port: "tools"}}},
		}, catalog{
			"kilasflow.mcpTrigger": {
				Type: "kilasflow.mcpTrigger", Version: workflow.V(1), AttachmentRoot: root,
				Inputs: []workflow.Port{{Name: "tools", Kind: workflow.ConnectionTool}},
			},
			"kilasflow.thinkTool": {
				Type: "kilasflow.thinkTool", Version: workflow.V(1),
				Outputs: []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
			},
		})
		return err
	}
	if err := compile(true); err != nil {
		t.Fatalf("Compile() error = %v, want the trigger counted as the root", err)
	}
	if err := compile(false); err == nil {
		t.Fatal("Compile() accepted a graph whose only candidate root is not marked as one")
	}
}
