package nodes

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// agentParts is what is connected to an agent, made ready once for all the
// items it answers. The AI Agent and the AI Agent Tool are built from the same
// parts.
type agentParts struct {
	model resolvedModel
	tools *connectedTools

	memory    map[string]any
	hasMemory bool

	parser answerShape
}

// agentParts resolves what is connected to ir. Everything that can be refused
// before a model is asked is refused here.
func (executor *AgentExecutor) agentParts(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (*agentParts, error) {
	modelDescriptor, found, err := soleDescriptor(input["model"], "model")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !found {
		return nil, fmt.Errorf("node %q: connect a chat model to the model port", ir.Name)
	}
	parts := &agentParts{}
	parts.memory, parts.hasMemory, err = soleDescriptor(input["memory"], "memory")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if parts.model, err = executor.resolveModel(ctx, ir.Name, modelDescriptor, request); err != nil {
		return nil, err
	}
	if parts.model.fallback, err = executor.resolveFallback(ctx, ir, input, request); err != nil {
		return nil, err
	}
	// Uncapped on purpose, and order-stable: the runner sorts a node's incoming
	// edges before it assembles input, so N tools arrive as N descriptors in the
	// same order on every run.
	if parts.tools, err = executor.connectTools(ctx, ir, input["tools"], request, executor.agentToolFrom); err != nil {
		return nil, err
	}

	// The parser slot is capped at one connection like the model and memory
	// slots; two descriptors here means a graph bypassed the compiler.
	parts.parser, err = parserSlot(input["outputParser"], ir.Name)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return parts, nil
}

// nameSources tells a call log which node each tool comes from.
func nameSources(calls *ai.CallRecorder, sources map[string]string) {
	for tool, node := range sources {
		calls.SetToolSource(tool, node)
	}
}

// agentRequest is what the agent's runtime is asked to do for one item.
// parameters are the node's, resolved for that item. Its calls are kept in
// calls, and its tools use sessions, which the caller closes. Streaming is the
// caller's to add.
func (executor *AgentExecutor) agentRequest(ctx context.Context, ir workflow.IRNode, parts *agentParts, parameters map[string]any, item workflow.Item, input workflow.NodeInput, request engine.Request, index int, calls *ai.CallRecorder, sessions *mcpSessions) (ai.AgentRequest, error) {
	// systemPrompt stays as an alias for graphs saved before the system
	// message existed; where both are set, the message wins.
	systemPrompt := textValue(parameters["systemMessage"], "")
	if systemPrompt == "" {
		systemPrompt = textValue(parameters["systemPrompt"], "")
	}
	if err := checkResolvedOptions(ir.Parameters, parameters); err != nil {
		return ai.AgentRequest{}, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
	}
	scope := expressionContext(item, input, request, index)
	model, err := parts.model.forItem(scope)
	if err != nil {
		return ai.AgentRequest{}, err
	}
	shape, err := parts.parser.forItem(ctx, request, scope)
	if err != nil {
		return ai.AgentRequest{}, err
	}
	tools, sources, err := parts.tools.forItem(ctx, item, input, index, sessions)
	if err != nil {
		return ai.AgentRequest{}, err
	}
	nameSources(calls, sources)
	agentRequest := ai.AgentRequest{
		Calls:            calls,
		Model:            model.model,
		Stream:           model.stream,
		ModelName:        model.name,
		SystemPrompt:     systemPrompt,
		Input:            textValue(parameters["prompt"], ""),
		Tools:            tools,
		MaxIterations:    int(numberValue(parameters["maxIterations"])),
		MaxTokens:        model.maxTokens,
		MaxRetries:       model.maxRetries,
		OutputSchema:     shape.schema,
		OutputMaxRetries: shape.retries,
		// Read back by presence for the reason they were written by
		// presence: zero is a value a user chooses, not the absence of one.
		Temperature:      model.temperature,
		TopP:             model.topP,
		FrequencyPenalty: model.frequencyPenalty,
		PresencePenalty:  model.presencePenalty,
		ReasoningEffort:  model.reasoningEffort,
		ResponseFormat:   model.responseFormat,
		Controls:         agentControls(parameters, model.fallback),
		// One model request, not the whole run: an agent that takes three tool
		// turns makes three requests and each of them gets this long. The run
		// as a whole stays bounded by the deployment's ceiling.
		RequestTimeout: model.timeout,
	}
	if parts.hasMemory {
		// Simple Memory resolves to this deployment's own store; Postgres
		// and Redis Chat Memory to the customer's, through their
		// credential and the same outbound guards their nodes use.
		sources := memorySources{builtin: executor.memory, sqlGuard: executor.sqlGuard, policy: executor.policy}
		binding, bound, err := sources.bind(ir.Name, parts.memory, item, input, request, index)
		if err != nil {
			return ai.AgentRequest{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if bound {
			agentRequest.Memory = binding.memory
			agentRequest.Session = binding.session
			// The bounds the memory node declared travel beside the key,
			// so two memory nodes with different bounds retain different
			// amounts. Zero means the memory's own defaults.
			agentRequest.SessionPolicy = binding.policy
		}
	}

	// The parameter's declared default is on, so a document that never
	// wrote it behaves the way the node describes. The editor writes
	// defaults into the document and an import does not, and the node must
	// mean the same thing either way.
	if boolOr(parameters, "passthroughBinaryImages", true) {
		images, err := inputImages(request, item)
		if err != nil {
			return ai.AgentRequest{}, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		agentRequest.Images = images
	}
	return agentRequest, nil
}
