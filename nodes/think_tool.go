package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Think tool: a scratchpad an AI Agent can write a thought to before it
// answers. It obtains nothing and changes nothing. The call and its argument
// land in the agent's tool log, which is the whole point: a model that is
// told it can "think" out loud through a tool plans multi-step answers more
// reliably, and the plan stays visible in the execution afterwards.
const (
	ThinkToolExecutorID = "core.thinkTool"
	ThinkToolNodeType   = "kilasflow.thinkTool"

	toolKindThink = "think"
)

// DefaultThinkToolDescription is n8n's own wording, so an imported Think
// tool with no description of its own prompts the model the same way it did
// there.
const DefaultThinkToolDescription = "Use the tool to think about something. It will not obtain new information or change the database, but just append the thought to the log. Use it when complex reasoning or some cache memory is needed."

// maxThoughtBytes bounds what one call echoes back to the model. A thought
// longer than this is a model in a loop, not a plan; the echo is cut rather
// than refused so the run carries on.
const maxThoughtBytes = 32 << 10

func thinkToolNode() node.Definition {
	description := toolDescriptionProperty()
	description.Default = DefaultThinkToolDescription
	return node.Definition{
		Type:           ThinkToolNodeType,
		Version:        workflow.V(1),
		DisplayName:    "Think Tool",
		Description:    "Gives an AI Agent a scratchpad to reason in before it answers. Obtains nothing and changes nothing.",
		Category:       "AI",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: "builtin:lightbulb"},
		IconColor:      "#a855f7",
		Inputs:         nil,
		Outputs:        []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Parameters:     []node.PropertyDefinition{toolNameProperty(), description},
		SharedSettings: sharedSettings(),
		ExecutorID:     ThinkToolExecutorID,
		Validate:       validateToolNameAndDescription,
		Codex:          toolCodex(),
	}
}

// executeThinkTool emits a think tool descriptor.
func executeThinkTool(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind":        toolKindThink,
		"name":        toolNameFor(ir),
		"description": textValue(ir.Parameters["toolDescription"], ""),
		"nodeName":    ir.Name,
	}}}}}, nil
}

// thinkToolFrom wraps a think tool descriptor as a callable tool.
func (executor *AgentExecutor) thinkToolFrom(ir workflow.IRNode, descriptor map[string]any) (ai.Tool, error) {
	name := textValue(descriptor["name"], "")
	if name == "" {
		return nil, fmt.Errorf("node %q: a connected tool has no name", ir.Name)
	}
	description := textValue(descriptor["description"], "")
	if strings.TrimSpace(description) == "" {
		description = DefaultThinkToolDescription
	}
	return &thinkTool{name: name, description: description}, nil
}

// thinkTool answers every call with the thought it was given.
type thinkTool struct {
	name        string
	description string
}

func (tool *thinkTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        tool.name,
		Description: tool.description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"thought": map[string]any{
					"type":        "string",
					"description": "A thought to think about.",
				},
			},
			"required": []string{"thought"},
		},
	}
}

// Invoke echoes the thought. A model that sends the thought under another
// key, or as a bare string, still gets it back: refusing the call would cost
// the agent an iteration for nothing.
func (tool *thinkTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	thought := thoughtFrom(arguments)
	if len(thought) > maxThoughtBytes {
		thought = truncateUTF8(thought, maxThoughtBytes)
	}
	encoded, err := json.Marshal(map[string]any{"thought": thought})
	if err != nil {
		return "", fmt.Errorf("encode tool result: %w", err)
	}
	return string(encoded), nil
}

func thoughtFrom(arguments json.RawMessage) string {
	trimmed := strings.TrimSpace(string(arguments))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var asObject map[string]any
	if err := json.Unmarshal(arguments, &asObject); err == nil {
		if thought, ok := asObject["thought"].(string); ok {
			return thought
		}
		if input, ok := asObject["input"].(string); ok {
			return input
		}
		return trimmed
	}
	var asString string
	if err := json.Unmarshal(arguments, &asString); err == nil {
		return asString
	}
	return trimmed
}

// truncateUTF8 cuts text to at most limit bytes without splitting a rune.
func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
