package nodes

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Expressions in a chat model node: a model name, a temperature or a base URL
// that depends on the item.
//
// A chat model runs before the trigger and before every step of the workflow,
// so there is no item yet for `{{ $json.model }}` to read. Like the memory
// node, it hands its parameters on as they are written, and the node that asks
// the model resolves them against each item it works on.

// The keys of a model descriptor that is written out per item.
const (
	modelWrittenKey     = "written"
	modelNodeTypeKey    = "nodeType"
	modelCredentialsKey = "credentials"
)

// describesChatModel is the executor of one chat model node type, whose
// parameters hold no expression.
func describesChatModel(nodeType string) (engine.ExecutorFunc, bool) {
	switch nodeType {
	case ChatModelNodeType:
		return executeChatModel, true
	case OpenAIChatModelNodeType:
		return executeProviderChatModel(openAIChatModelProvider()), true
	case OpenRouterChatModelNodeType:
		return executeProviderChatModel(openRouterChatModelProvider()), true
	case AnthropicChatModelNodeType:
		return executeAnthropicChatModel, true
	case AzureOpenAIChatModelNodeType:
		return executeAzureOpenAIChatModel, true
	case HuggingFaceInferenceModelNodeType:
		return executeHuggingFaceInferenceModel, true
	}
	return nil, false
}

// executeChatModelNode runs every chat model node. One without an expression
// is described at once, so a missing credential fails it here; one with an
// expression is described by the node that asks it (resolveWrittenModel).
func executeChatModelNode(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	describe, known := describesChatModel(ir.Type)
	if !known {
		return nil, fmt.Errorf("node %q: %s is not a chat model", ir.Name, ir.Type)
	}
	if !holdsExpressionMarker(ir.Parameters) {
		return describe(ctx, ir, input, request)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentials := make(map[string]any, len(ir.Credentials))
	for typeID, id := range ir.Credentials {
		credentials[typeID] = id
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind": modelKind, "nodeName": ir.Name, modelNodeTypeKey: ir.Type,
		modelWrittenKey: cloneMap(ir.Parameters), modelCredentialsKey: credentials,
	}}}}}, nil
}

// resolveWrittenModel binds a model whose parameters hold expressions. Which
// model that is depends on the item, so it is worked out in forItem, as a
// selector's choice is.
func (backend *modelBackend) resolveWrittenModel(ctx context.Context, nodeName string, descriptor, written map[string]any, request engine.Request) (resolvedModel, error) {
	modelNode := textValue(descriptor["nodeName"], nodeName)
	nodeType := textValue(descriptor[modelNodeTypeKey], "")
	describe, known := describesChatModel(nodeType)
	if !known {
		return resolvedModel{}, fmt.Errorf("node %q: %q is not a chat model", modelNode, nodeType)
	}
	credentials := map[string]string{}
	for typeID, id := range mapValue(descriptor[modelCredentialsKey]) {
		credentials[typeID] = textValue(id, "")
	}
	return resolvedModel{choose: func(scope expression.Context) (resolvedModel, error) {
		// The labels name places in the parameters of the node that asks.
		scope.ParameterLabel = nil
		parameters, err := expression.Resolve(written, scope)
		if err != nil {
			return resolvedModel{}, fmt.Errorf("node %q: %w", modelNode, err)
		}
		// The nodes read an empty model as one nobody chose, and use their
		// default. An expression that came out empty is a mistake to show, not
		// a reason to ask another model.
		locator, _ := property.ReadLocator(parameters["model"])
		if holdsExpressionMarker(written["model"]) && strings.TrimSpace(textValue(locator.Value, "")) == "" {
			return resolvedModel{}, fmt.Errorf("node %q: the expression in Model gave nothing for this item", modelNode)
		}
		parameters = cloneMap(parameters)
		if err := numericModelSettings(parameters); err != nil {
			return resolvedModel{}, fmt.Errorf("node %q: %w", modelNode, err)
		}
		output, err := describe(ctx, workflow.IRNode{
			Name: modelNode, Type: nodeType, Parameters: parameters, Credentials: credentials,
		}, nil, request)
		if err != nil {
			return resolvedModel{}, err
		}
		plain, found, err := soleDescriptor(output[0], "model")
		if err != nil || !found {
			return resolvedModel{}, fmt.Errorf("node %q: the chat model could not be read", modelNode)
		}
		return backend.resolveModel(ctx, nodeName, plain, request)
	}}, nil
}

// resolvedOnce is a sub-node that is set up once, an embeddings model or a text
// splitter, with the values of its expressions: read against the first item
// where the node is a step, and against none where it is connected to another
// one, since it runs before the items do. An expression that gives nothing
// fails the node: read as not set, it would mean the default.
func resolvedOnce(ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.IRNode, error) {
	if !holdsExpressionMarker(ir.Parameters) {
		return ir, nil
	}
	item := workflow.Item{JSON: map[string]any{}}
	if items := input["main"]; len(items) > 0 {
		item = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, 0))
	if err != nil {
		return ir, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for _, holder := range [][2]map[string]any{{ir.Parameters, parameters}, {mapValue(ir.Parameters["options"]), mapValue(parameters["options"])}} {
		for _, key := range slices.Sorted(maps.Keys(holder[0])) {
			if expression.IsExpression(holder[0][key]) && textValue(holder[1][key], "") == "" {
				return ir, fmt.Errorf("node %q: the expression in %s gave nothing; connected to another node, this one is set up before the items arrive, so it cannot read $json", ir.Name, key)
			}
		}
	}
	ir.Parameters = parameters
	return ir, nil
}

// numericModelSettings makes numbers of the settings an expression gave as
// text, as data from a form or a sheet is. Text that is no number is refused:
// the node would read it as 0, which is a temperature nobody asked for.
func numericModelSettings(parameters map[string]any) error {
	numeric := append([]string{
		ModelOptionTimeout, ModelOptionMaxRetries, AnthropicOptionMaxTokens, AnthropicOptionThinkingBudget, AnthropicOptionTopK,
	}, samplingOptionKeys...)
	for _, holder := range []map[string]any{parameters, mapValue(parameters[modelOptionsKey])} {
		for _, key := range numeric {
			text, isText := holder[key].(string)
			if !isText {
				continue
			}
			if text = strings.TrimSpace(text); text == "" {
				delete(holder, key)
				continue
			}
			number, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return fmt.Errorf("%s must be a number, not %q", key, text)
			}
			holder[key] = number
		}
	}
	return nil
}
