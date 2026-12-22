package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// n8n has no channel for a skill, so an export names the edge and leaves it out.
func TestExportNamesASkillsConnectionAsLost(t *testing.T) {
	document := workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, Name: "Skill", Nodes: []workflow.Node{
		{ID: "agent", Name: "Coder", Type: nodes.CodingAgentNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"prompt": "x", "folder": "x"}},
		{ID: "skill", Name: "Style", Type: nodes.AgentSkillNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{}},
	}, Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionSkill,
		Source: workflow.Endpoint{NodeID: "skill", Port: "skill"}, Target: workflow.Endpoint{NodeID: "agent", Port: "skills"}}}}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, lost := range exported.Lossy {
		if strings.Contains(lost.Reason, "ai_skill") || strings.Contains(lost.Reason, "not exported") {
			return
		}
	}
	t.Errorf("lossy = %+v", exported.Lossy)
}
