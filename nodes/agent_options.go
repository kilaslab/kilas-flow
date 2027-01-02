package nodes

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What an AI Agent can do beyond the plain tool loop. Every one of these is
// opted into: an agent saved before they existed, and one that sets none, runs
// exactly as it always has.

const (
	// needsFallbackKey is n8n's own name for the switch that gives an agent
	// or a chain a second model, so an imported workflow means the same here.
	needsFallbackKey  = "needsFallback"
	fallbackModelPort = "fallbackModel"

	agentOptionForceTool    = "forceToolCallOnFirstIteration"
	agentOptionConcurrency  = "toolConcurrency"
	agentOptionPlan         = "planning"
	agentOptionTokenLimit   = "maxTotalTokens"
	agentOptionToolLimit    = "maxToolCalls"
	agentOptionCostLimit    = "maxCost"
	agentOptionInputPrice   = "inputTokenPrice"
	agentOptionOutputPrice  = "outputTokenPrice"
	agentOptionSummarize    = "summarizeAboveTokens"
	agentOptionSearchAbove  = "searchToolsAbove"
	defaultToolConcurrency  = 5
	minimumSummarizeTokens  = 1000
	defaultSummarizeTokens  = 50_000
	defaultAgentTokenLimit  = 200_000
	defaultAgentToolLimit   = 25
	defaultSearchToolsAbove = 20
)

// needsFallbackProperty is the switch that adds the Fallback Model input.
func needsFallbackProperty() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: needsFallbackKey, Label: "Use a fallback model", Kind: node.PropertyBoolean, Default: false,
		Description: "Adds a second model input. When the main model still fails after its own retries, the fallback answers instead.",
	}
}

func fallbackModelInput() workflow.Port {
	return workflow.Port{
		Name: fallbackModelPort, DisplayName: "Fallback Model", Kind: workflow.ConnectionLanguageModel,
		Required: true, MaxConnections: 1,
	}
}

// withFallbackPort is the PortsFor of a node whose static inputs hold one
// model: with the switch on, a fallback model input follows it. The switch is
// read as the stored boolean and as nothing else, because the editor mirrors
// this rule (modelRootInputs in web/src/lib/workflow-editor/ports.ts).
func withFallbackPort(inputs, outputs []workflow.Port) func(map[string]any, workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	return func(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
		if parameters[needsFallbackKey] != true {
			return inputs, outputs
		}
		resolved := make([]workflow.Port, 0, len(inputs)+1)
		for _, port := range inputs {
			resolved = append(resolved, port)
			if port.Kind == workflow.ConnectionLanguageModel {
				resolved = append(resolved, fallbackModelInput())
			}
		}
		return resolved, outputs
	}
}

// resolveFallback resolves the model on the fallback input, or returns nil
// when the switch is off.
func (backend *modelBackend) resolveFallback(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (*resolvedModel, error) {
	if ir.Parameters[needsFallbackKey] != true {
		return nil, nil
	}
	descriptor, found, err := soleDescriptor(input[fallbackModelPort], fallbackModelPort)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !found {
		return nil, fmt.Errorf("node %q: connect a chat model to the Fallback Model input, or turn the fallback model off", ir.Name)
	}
	model, err := backend.resolveModel(ctx, ir.Name, descriptor, request)
	if err != nil {
		return nil, err
	}
	return &model, nil
}

// settings is the part of a model request the model node decides.
func (model resolvedModel) settings() ai.ModelRequest {
	return ai.ModelRequest{
		Model: model.name, Temperature: model.temperature, TopP: model.topP,
		FrequencyPenalty: model.frequencyPenalty, PresencePenalty: model.presencePenalty,
		MaxTokens: model.maxTokens, MaxRetries: model.maxRetries, Timeout: model.timeout,
		ReasoningEffort: model.reasoningEffort, ResponseFormat: model.responseFormat,
	}
}

// agentOptions is the agent's Options collection. An option that is not added
// is off, and a default here is what the option starts at once it is added.
func agentOptions() node.PropertyDefinition {
	atLeast := func(value float64) *node.TypeOptions { return &node.TypeOptions{MinValue: numberBound(value)} }
	return node.PropertyDefinition{
		Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
		Description: "An option you do not add is off.",
		Fields: []node.PropertyDefinition{
			{
				Key: agentOptionConcurrency, Label: "Tools at once", Kind: node.PropertyNumber, Default: float64(defaultToolConcurrency),
				TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(ai.MaxToolConcurrency)},
				Description: "How many of the tools the model asks for in one step run at the same time. Without this option they run one after another. Leave it off when one tool depends on what another has changed.",
			},
			{
				Key: agentOptionPlan, Label: "Plan first", Kind: node.PropertyBoolean, Default: true,
				Description: "The agent writes down its steps for a longer task and keeps them up to date while it works. The plan is in the output as plan.",
			},
			{
				Key: agentOptionForceTool, Label: "Force a tool call first", Kind: node.PropertyBoolean, Default: true,
				Description: "The model must use a tool before it may answer. Useful when it tends to answer from memory instead of looking things up.",
			},
			{
				Key: agentOptionSummarize, Label: "Summarize long conversations", Kind: node.PropertyNumber, Default: float64(defaultSummarizeTokens),
				TypeOptions: atLeast(minimumSummarizeTokens),
				Description: "Once the conversation is longer than this many tokens, its older part is replaced by a summary the same model writes. Set it below the model's context size.",
			},
			{
				Key: agentOptionSearchAbove, Label: "Search for tools above", Kind: node.PropertyNumber, Default: float64(defaultSearchToolsAbove),
				TypeOptions: atLeast(1),
				Description: "With more tools than this, the model gets a tool search and loads only the ones it needs, instead of reading every tool's description on every step.",
			},
			{
				Key: agentOptionToolLimit, Label: "Tool call limit", Kind: node.PropertyNumber, Default: float64(defaultAgentToolLimit),
				TypeOptions: atLeast(1),
				Description: "How many tool calls one item may make. After that the agent has to answer with what it has.",
			},
			{
				Key: agentOptionTokenLimit, Label: "Token limit", Kind: node.PropertyNumber, Default: float64(defaultAgentTokenLimit),
				TypeOptions: atLeast(1),
				Description: "How many tokens one item may use, prompts and answers together. The agent stops after the step that reaches it, and the output says stoppedBy: tokens.",
			},
			{
				Key: agentOptionCostLimit, Label: "Cost limit", Kind: node.PropertyNumber, Default: float64(1),
				TypeOptions: atLeast(0),
				Description: "What one item may cost, in the currency of the two prices below, which this limit needs. The agent stops after the step that reaches it, and the output says stoppedBy: cost.",
			},
			{
				Key: agentOptionInputPrice, Label: "Price per million input tokens", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: atLeast(0),
				Description: "What your provider charges for the model. With a price set, the output holds the item's cost.",
			},
			{
				Key: agentOptionOutputPrice, Label: "Price per million output tokens", Kind: node.PropertyNumber, Default: float64(0),
				TypeOptions: atLeast(0),
			},
		},
	}
}

// agentControls reads one item's resolved options.
func agentControls(parameters map[string]any, fallback *resolvedModel) ai.Controls {
	options, _ := parameters[modelOptionsKey].(map[string]any)
	number := func(key string) float64 { return max(numberValue(options[key]), 0) }
	controls := ai.Controls{
		ToolConcurrency: int(number(agentOptionConcurrency)),
		ForceFirstTool:  boolValue(options[agentOptionForceTool]),
		Plan:            boolValue(options[agentOptionPlan]),
		SummarizeAbove:  int(number(agentOptionSummarize)),
		ToolSearchAbove: int(number(agentOptionSearchAbove)),
		Limits: ai.Limits{
			TotalTokens: int(number(agentOptionTokenLimit)),
			ToolCalls:   int(number(agentOptionToolLimit)),
			Cost:        number(agentOptionCostLimit),
			InputPrice:  number(agentOptionInputPrice),
			OutputPrice: number(agentOptionOutputPrice),
		},
	}
	if fallback != nil {
		controls.Fallback = &ai.FallbackModel{Model: fallback.model, Settings: fallback.settings()}
	}
	return controls
}

// checkResolvedOptions is validateAgentOptions for one item, once its
// expressions have values. An option that came to nothing, or to no number,
// would be off: a limit on what the agent spends above all.
func checkResolvedOptions(written, resolved map[string]any) error {
	options, _ := resolved[modelOptionsKey].(map[string]any)
	fields, _ := written[modelOptionsKey].(map[string]any)
	whole := expression.IsExpression(written[modelOptionsKey])
	for _, field := range agentOptions().Fields {
		if field.Kind != node.PropertyNumber || !(whole || expression.IsExpression(fields[field.Key])) {
			continue
		}
		value, present := options[field.Key]
		if _, isNumber := numberIn(value); present && !isNumber {
			return fmt.Errorf("%s must be a number, and its expression gave %q; remove the option for none", field.Label, textValue(value, ""))
		}
	}
	return validateAgentOptions(resolved)
}

// validateAgentOptions refuses, before the workflow is saved as runnable, an
// option that could not do what it says. A value held in an expression is
// known only when the node runs, and is checked there.
func validateAgentOptions(parameters map[string]any) error {
	options, _ := parameters[modelOptionsKey].(map[string]any)
	if len(options) == 0 || expression.IsExpression(parameters[modelOptionsKey]) {
		return nil
	}
	fixed := func(key string) (float64, bool) {
		value, present := options[key]
		if !present || value == nil || expression.IsExpression(value) {
			return 0, false
		}
		return numberValue(value), true
	}
	for _, bound := range []struct {
		key, label string
		least      float64
	}{
		{agentOptionConcurrency, "Tools at once", 1},
		{agentOptionSummarize, "Summarize long conversations", minimumSummarizeTokens},
		{agentOptionSearchAbove, "Search for tools above", 1},
		{agentOptionToolLimit, "Tool call limit", 1},
		{agentOptionTokenLimit, "Token limit", 1},
	} {
		if value, set := fixed(bound.key); set && value < bound.least {
			return fmt.Errorf("%s must be at least %g", bound.label, bound.least)
		}
	}
	cost, limited := fixed(agentOptionCostLimit)
	if limited && cost <= 0 {
		return fmt.Errorf("Cost limit must be above zero; remove the option for no limit")
	}
	if limited {
		_, inputUnknown := options[agentOptionInputPrice].(map[string]any)
		_, outputUnknown := options[agentOptionOutputPrice].(map[string]any)
		input, _ := fixed(agentOptionInputPrice)
		output, _ := fixed(agentOptionOutputPrice)
		if input <= 0 && output <= 0 && !inputUnknown && !outputUnknown {
			return fmt.Errorf("Cost limit needs the price of the model's tokens: add Price per million input tokens and Price per million output tokens")
		}
	}
	return nil
}

// checkAgentIterations holds the agent to the bound the OpenAI node's tool loop
// keeps: each iteration is a model call, and the run itself replaces anything
// below one by the default.
func checkAgentIterations(n workflow.Node) error {
	raw := n.Parameters["maxIterations"]
	if unwritten(raw) {
		return nil
	}
	_, err := wholeInRange(raw, "maxIterations", 1, maxAppToolsIterations)
	return err
}

// addAgentExtras puts what the options produced on the output item. Without
// them the item is exactly what it was before they existed.
func addAgentExtras(payload map[string]any, controls ai.Controls, result ai.AgentResult) {
	if result.StoppedBy != "" {
		payload["stoppedBy"] = string(result.StoppedBy)
	}
	if controls.Limits.InputPrice > 0 || controls.Limits.OutputPrice > 0 {
		payload["cost"] = result.Cost
	}
	if controls.Fallback != nil {
		payload["usedFallbackModel"] = result.UsedFallback
	}
	if controls.Plan {
		plan := make([]any, 0, len(result.Plan))
		for _, step := range result.Plan {
			plan = append(plan, map[string]any{"step": step.Step, "status": step.Status})
		}
		payload["plan"] = plan
	}
}
