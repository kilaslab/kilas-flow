package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// AI Agent Tool is an agent another agent may call. It has a model, a memory
// and tools of its own, and answers one task per call. The agent that calls it
// sees the answer and nothing of how it was found, so a specialist's long
// search does not fill the conversation of the agent that asked.
//
// It runs in the calling agent's loop, not in a run of its own: its calls are
// in that agent's call log, under the tool call, and a person's approval one
// of its tools needs parks the same run.

const (
	AgentToolNodeType   = "kilasflow.agentTool"
	AgentToolExecutorID = "core.agentTool"

	toolKindAgent = "agent"
)

func agentToolNode() node.Definition {
	agent := agentNode()
	definition := node.Definition{
		Type: AgentToolNodeType, Version: workflow.V(1),
		DisplayName: "AI Agent Tool",
		Description: "An agent that another AI Agent can give a task to. It has its own model and tools, and hands back only its answer.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:users-round"},
		IconColor:   "#a855f7",
		Codex:       toolCodex(),
		Outputs:     []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Parameters: []node.PropertyDefinition{
			toolNameProperty(),
			toolDescriptionProperty(),
			{
				Key: "prompt", Label: "Task", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 3},
				Description: "What this agent is asked. As it stands, the agent that calls it writes the task. It sees nothing of that agent's conversation, so the task has to say all it needs.",
				Default: map[string]any{
					"mode":  "expression",
					"value": "{{ $fromAI('task', 'What to do, with everything needed to do it: this agent does not see the conversation') }}",
				},
			},
			{
				Key: "systemMessage", Label: "System message", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "What this agent is for and how it should work. Supports expressions.",
			},
			{Key: "maxIterations", Label: "Maximum tool iterations", Kind: node.PropertyNumber, Default: 10},
			needsFallbackProperty(),
			{
				Key: "passthroughBinaryImages", Label: "Passthrough binary images", Kind: node.PropertyBoolean, Default: true,
				Description: "Send the images of the calling agent's input item to this agent's model too. Turn off for a model that reads text only.",
			},
			agentOptions(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     AgentToolExecutorID,
		Validate:       validateAgentTool,
		ValidateNew:    checkAgentIterations,
	}
	// The agent's own inputs, without the items: a tool is called, not fed.
	for _, port := range agent.Inputs {
		if port.Kind != workflow.ConnectionMain {
			definition.Inputs = append(definition.Inputs, port)
		}
	}
	definition.PortsFor = withFallbackPort(definition.Inputs, definition.Outputs)
	return definition
}

func validateAgentTool(n workflow.Node) error {
	if err := validateToolNameAndDescription(n); err != nil {
		return err
	}
	if err := validateToolFromAI(n); err != nil {
		return err
	}
	if err := ai.CheckFromAIConsistent(n.Parameters); err != nil {
		return err
	}
	return validateAgentConfiguration(n)
}

// executeAgentTool emits the agent's descriptor: its settings, and the
// descriptors of what is connected to it. The calling agent runs it.
func executeAgentTool(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parameters := make(map[string]any, len(ir.Parameters))
	for key, value := range ir.Parameters {
		parameters[key] = value
	}
	connected := map[string]any{}
	for _, port := range []string{"model", fallbackModelPort, "memory", "tools", "outputParser"} {
		if port == fallbackModelPort && ir.Parameters[needsFallbackKey] != true {
			continue
		}
		var descriptors []any
		for _, descriptor := range descriptorsFrom(input[port]) {
			descriptors = append(descriptors, descriptor)
		}
		if len(descriptors) > 0 {
			connected[port] = descriptors
		}
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind": toolKindAgent, "name": toolNameFor(ir), "nodeName": ir.Name,
		"description": textValue(ir.Parameters["toolDescription"], ""),
		"parameters":  parameters, "connected": connected,
	}}}}}, nil
}

// agentAsTool makes a connected AI Agent Tool callable. What is connected to
// it is resolved now, so a missing model or a refused credential is reported
// before the calling agent asks its own model anything.
func (executor *AgentExecutor) agentAsTool(ctx context.Context, ir workflow.IRNode, descriptor map[string]any, request engine.Request) (*agentTool, error) {
	name := textValue(descriptor["name"], "")
	if name == "" {
		return nil, fmt.Errorf("node %q: a connected tool has no name", ir.Name)
	}
	parameters, _ := descriptor["parameters"].(map[string]any)
	inner := workflow.IRNode{
		// The run's events and logs belong to the agent that is running.
		ID: ir.ID, Name: textValue(descriptor["nodeName"], name),
		Type: AgentToolNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
	}
	input := workflow.NodeInput{}
	connected, _ := descriptor["connected"].(map[string]any)
	for port, raw := range connected {
		descriptors, _ := raw.([]any)
		for _, attached := range descriptors {
			input[port] = append(input[port], workflow.Item{JSON: map[string]any{descriptorKey: attached}})
		}
	}
	parts, err := executor.agentParts(ctx, inner, input, request)
	if err != nil {
		return nil, err
	}
	tool := &agentTool{
		name: name, description: textValue(descriptor["description"], ""),
		executor: executor, node: inner, parts: parts, request: request,
	}
	for _, attached := range parts.tools {
		if pausing, can := attached.(ai.PausingTool); can && pausing.Pauses() {
			tool.pauses = true
		}
	}
	return tool, nil
}

// agentTool runs a whole agent for one tool call.
type agentTool struct {
	name        string
	description string
	executor    *AgentExecutor
	node        workflow.IRNode
	parts       *agentParts
	request     engine.Request
	pauses      bool
	// item is the calling agent's input item and itemIndex its place
	// (bindToolsToItem).
	item      workflow.Item
	itemIndex int
}

var _ ai.PausingTool = (*agentTool)(nil)

// agentToolState is an agent that waits inside a tool call.
type agentToolState struct {
	Run json.RawMessage `json:"run"`
	// Counted is what it had spent when it paused, which the calling agent
	// has counted already.
	Counted ai.Usage `json:"counted"`
}

// Definition offers the model one typed property for each $fromAI call.
func (tool *agentTool) Definition() ai.ToolDefinition {
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	if calls, err := ai.ExtractFromAI(tool.node.Parameters); err == nil && len(calls) > 0 {
		schema = ai.FromAISchema(calls)
	}
	return ai.ToolDefinition{Name: tool.name, Description: tool.description, Parameters: schema}
}

// Pauses reports whether one of this agent's own tools can wait for a person.
func (tool *agentTool) Pauses() bool { return tool.pauses }

func (tool *agentTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	return tool.run(ctx, arguments, nil, ai.Usage{})
}

func (tool *agentTool) Resume(ctx context.Context, arguments, raw, answer json.RawMessage) (string, error) {
	var state agentToolState
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", fmt.Errorf("read the paused agent: %w", err)
	}
	return tool.run(ctx, arguments, &ai.AgentResume{State: state.Run, Answer: answer}, state.Counted)
}

func (tool *agentTool) run(ctx context.Context, arguments json.RawMessage, resume *ai.AgentResume, counted ai.Usage) (string, error) {
	supplied, _, err := toolArgumentsItem(arguments)
	if err != nil {
		return "", err
	}
	item := tool.item
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	filled, fromAI, err := fillToolFromAI(tool.node.Parameters, supplied)
	if err != nil {
		return "", fmt.Errorf("tool %q: %w", tool.name, err)
	}
	// The conversation it is part of: an expression reads the calling agent's
	// item, and $fromAI what that agent's model wrote.
	input := workflow.NodeInput{"main": {item}}
	scope := expressionContext(item, input, tool.request, tool.itemIndex)
	scope.ParameterLabel = nil
	scope.FromAIArguments = fromAI
	parameters, err := expression.Resolve(filled, scope)
	if err != nil {
		return "", fmt.Errorf("tool %q: %w", tool.name, err)
	}
	agentRequest, err := tool.executor.agentRequest(tool.node, tool.parts, parameters, item, input, tool.request, tool.itemIndex)
	if err != nil {
		return "", err
	}
	// Its answer is one text for the calling agent; nobody watches it written.
	agentRequest.Stream = false
	agentRequest.Resume = resume
	calls, sink := ai.AgentInTool(ctx)
	tool.parts.nameSources(calls)
	agentRequest.Calls = calls

	result, err := tool.executor.runtime.Run(ctx, agentRequest, sink)
	spent := result.Usage
	ai.RecordToolUsage(ctx, spent.Since(counted))
	var pause *ai.PauseError
	if errors.As(err, &pause) {
		state, marshalErr := json.Marshal(agentToolState{Run: pause.State, Counted: spent})
		if marshalErr != nil {
			return "", fmt.Errorf("keep the paused agent: %w", marshalErr)
		}
		return "", &ai.PauseError{State: state, Cause: pause.Cause}
	}
	if err != nil {
		return "", err
	}
	return result.Output, nil
}

// AgentToolDefinition is the node's definition, for the n8n importer, which
// writes the task's default where n8n stored none.
func AgentToolDefinition() node.Definition { return agentToolNode() }
