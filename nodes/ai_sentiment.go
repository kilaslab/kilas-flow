// The Sentiment Analysis chain at version 2: one output per category.
//
// Version 1 (ai_chains.go) stays registered and frozen: one output, a fixed
// positive/neutral/negative scale, and the answer under `output`. A workflow
// saved with it keeps its single wire and the fields it reads.
//
// Version 2 is the shape n8n's analyser has at every one of its versions, so
// an imported template that branches on sentiment lands on the behaviour its
// author saw there:
//
//   - the categories are one comma-separated text under Options, defaulting to
//     "Positive, Neutral, Negative", and each is one output, in order;
//   - the model is held to exactly one of them by the answer schema's enum,
//     and the item goes out on that category's output, unchanged but for a
//     `sentimentAnalysis` object naming the category;
//   - Include Detailed Results adds a strength and a confidence, each from 0
//     to 1, to that object.
//
// The outputs are built from the categories, so the categories are a fixed
// text: an expression could name a different set on every item, and a wire
// cannot follow that.
package nodes

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// SentimentAnalysisV2ExecutorID binds version 2's executor.
const SentimentAnalysisV2ExecutorID = "core.sentimentAnalysis.v2"

// SentimentAnalysisV2Version is the version that routes by category. n8n's
// 1 and 1.1 both import onto it.
var SentimentAnalysisV2Version = workflow.V(2)

// DefaultSentimentCategories is the category list a node that names none
// runs, in the spelling the Options field shows.
const DefaultSentimentCategories = "Positive, Neutral, Negative"

// MaxSentimentCategories bounds the outputs one analyser may declare, for the
// classifier's reason: the list comes from a document, and every entry is a
// port built before anything reads it.
const MaxSentimentCategories = MaxClassifierCategories

// sentimentCategoriesPlaceholder is the text a system prompt template names
// the categories with.
const sentimentCategoriesPlaceholder = "{categories}"

// sentimentV2SystemPrompt is version 2's own system turn. Ours, not a
// transcription: what is pinned is that {categories} is filled in.
const sentimentV2SystemPrompt = "You are an expert sentiment analyser. You read text and place its sentiment " +
	"in exactly one of these categories: " + sentimentCategoriesPlaceholder + ". You answer with no commentary."

// The field version 2 writes its answer under, and the members of that
// answer, under n8n's names so imported expressions read them.
const (
	sentimentResultField = "sentimentAnalysis"
	sentimentCategoryKey = "category"
	sentimentStrengthKey = "strength"
	sentimentConfidence  = "confidence"
)

func sentimentAnalysisV2Node() node.Definition {
	return node.Definition{
		Type:        SentimentAnalysisNodeType,
		Version:     SentimentAnalysisV2Version,
		DisplayName: "Sentiment Analysis",
		Description: "Places each item's text in one of the sentiment categories you name, and routes it to that category's output.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "sentiment"},
		IconLight:   chainArtwork("sentiment"),
		IconColor:   "#f59e0b",
		Inputs:      chainModelInputs(),
		// The static list is what an unconfigured node resolves to: the
		// default categories.
		Outputs: sentimentOutputs(defaultSentimentCategoryNames()),
		Parameters: []node.PropertyDefinition{
			{
				// Not required: left empty, the item's chatInput field is read
				// (chainInputText).
				Key: "inputText", Label: "Text to Analyze", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 2},
				Description: "The text to analyse. Supports expressions. Left empty, the item's chatInput field is read.",
			},
			{
				Key: modelOptionsKey, Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "categories", Label: "Sentiment Categories", Kind: node.PropertyString,
						Default:     DefaultSentimentCategories,
						TypeOptions: &node.TypeOptions{Rows: 2},
						Description: fmt.Sprintf("The categories, separated by commas. Each is one output of this node, in order. "+
							"Fixed text only, at most %d.", MaxSentimentCategories),
					},
					{
						Key: "systemPromptTemplate", Label: "System Prompt Template", Kind: node.PropertyString,
						Default:     sentimentV2SystemPrompt,
						TypeOptions: &node.TypeOptions{Rows: 6},
						Description: "The system turn sent before the text. {categories} is replaced with the category list. Left blank, the default is sent. Supports expressions.",
					},
					{
						Key: "includeDetailedResults", Label: "Include Detailed Results", Kind: node.PropertyBoolean,
						Default:     false,
						Description: "Add a strength and a confidence, each from 0 to 1, to the result. Both are the model's estimates, not measurements.",
					},
					{
						Key: "enableAutoFixing", Label: "Enable Auto-Fixing", Kind: node.PropertyBoolean,
						Default:     true,
						Description: "Ask the model again when its answer does not fit the categories. Off, such an answer fails the item.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     SentimentAnalysisV2ExecutorID,
		Validate:       validateSentimentAnalysisV2,
		PortsFor:       sentimentPorts,
	}
}

func defaultSentimentCategoryNames() []string {
	names, _ := splitSentimentCategories(DefaultSentimentCategories)
	return names
}

// sentimentCategories reads the category list from the node's parameters:
// the default when Options names none, else the comma-separated text, each
// entry trimmed. A blank entry, a repeat (case aside: the model's answer is
// matched to a category without regard to case), more than the ceiling, an
// expression or a value that is not text is refused.
func sentimentCategories(parameters map[string]any) ([]string, error) {
	raw, present := mapValue(parameters[modelOptionsKey])["categories"]
	if !present || raw == nil {
		return defaultSentimentCategoryNames(), nil
	}
	if expression.IsExpression(raw) {
		return nil, fmt.Errorf("options.categories must be fixed text: the node's outputs are built from it, so an expression cannot set it")
	}
	text, isText := raw.(string)
	if !isText {
		return nil, fmt.Errorf("options.categories must be text, the categories separated by commas")
	}
	return splitSentimentCategories(text)
}

func splitSentimentCategories(text string) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("options.categories names no category; list them separated by commas, or remove the option to use %q", DefaultSentimentCategories)
	}
	entries := strings.Split(text, ",")
	if len(entries) > MaxSentimentCategories {
		return nil, fmt.Errorf("options.categories names %d categories; a sentiment analyser may declare at most %d", len(entries), MaxSentimentCategories)
	}
	names := make([]string, 0, len(entries))
	seen := map[string]int{}
	for index, entry := range entries {
		name := strings.TrimSpace(entry)
		if name == "" {
			return nil, fmt.Errorf("options.categories: category %d is blank", index+1)
		}
		folded := strings.ToLower(name)
		if first, repeated := seen[folded]; repeated {
			return nil, fmt.Errorf("options.categories: category %d (%q) repeats category %d", index+1, name, first)
		}
		seen[folded] = index + 1
		names = append(names, name)
	}
	return names, nil
}

func validateSentimentAnalysisV2(n workflow.Node) error {
	_, err := sentimentCategories(n.Parameters)
	return err
}

// sentimentOutputs is one main output per category, named by position and
// labelled by category, the identity/label split a Switch branch uses.
func sentimentOutputs(names []string) []workflow.Port {
	outputs := make([]workflow.Port, 0, len(names))
	for index, name := range names {
		outputs = append(outputs, workflow.Port{Name: fmt.Sprintf("%d", index), DisplayName: name, Kind: workflow.ConnectionMain})
	}
	return outputs
}

// sentimentPorts is the node's ports for one configuration. A category list
// the node refuses still produces one output, so the compiler reports the
// list's own error rather than "no such port" for every wire after the first.
func sentimentPorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	names, err := sentimentCategories(parameters)
	if err != nil {
		return chainModelInputs(), []workflow.Port{{Name: "0", DisplayName: "Category 1", Kind: workflow.ConnectionMain}}
	}
	return chainModelInputs(), sentimentOutputs(names)
}

// sentimentV2Schema holds the answer to one of the categories, and asks for
// the two estimates only when the author wants them.
func sentimentV2Schema(names []string, detailed bool) map[string]any {
	allowed := make([]any, 0, len(names))
	for _, name := range names {
		allowed = append(allowed, name)
	}
	properties := map[string]any{
		"sentiment": map[string]any{
			"type": "string", "enum": allowed,
			"description": "The one category the text's sentiment belongs to.",
		},
	}
	required := []string{"sentiment"}
	if detailed {
		properties[sentimentStrengthKey] = map[string]any{
			"type": "number", "minimum": float64(0), "maximum": float64(1),
			"description": "How strongly the text expresses that sentiment, from 0 to 1.",
		}
		properties[sentimentConfidence] = map[string]any{
			"type": "number", "minimum": float64(0), "maximum": float64(1),
			"description": "How confident the classification is, from 0 to 1.",
		}
		required = append(required, sentimentStrengthKey, sentimentConfidence)
	}
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

// sentimentV2SystemTurn fills the template's {categories} with the list. A
// template that is blank, or resolves to blank, sends the default: n8n would
// send an empty system turn, which leaves the model nothing that names the
// categories but the user turn.
func sentimentV2SystemTurn(resolved map[string]any, names []string) string {
	return strings.ReplaceAll(chainSystemPrompt(resolved, sentimentV2SystemPrompt), sentimentCategoriesPlaceholder, strings.Join(names, ", "))
}

// executeSentimentAnalysisV2 runs version 2: one call per item, the answer
// held to the categories, and the item routed to its category's output with
// the result beside its own fields. Every declared output gets a stream, empty
// where no item landed, which tells the runner not to run the branch below it.
func (executor *RootChainExecutor) executeSentimentAnalysisV2(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	names, err := sentimentCategories(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// The outputs the executor fills are the categories. Under
	// continueErrorOutput the compiler adds an `error` port after them, which
	// the runner fills, so it is left out of the count, as the engine's own
	// expectedPorts leaves it out.
	if declared := executorOutputCount(ir); declared != len(names) {
		// The compiler resolves the ports from these same parameters, so a
		// mismatch is a document whose wiring was built for another list.
		return nil, fmt.Errorf("node %q: the analyser declares %d outputs for its %d categories", ir.Name, declared, len(names))
	}
	model, err := executor.resolveChainModel(ctx, ir, input, request)
	if err != nil {
		return nil, err
	}
	options := mapValue(ir.Parameters[modelOptionsKey])
	detailed, _ := options["includeDetailedResults"].(bool)
	retries := ai.DefaultOutputMaxRetries
	if autoFix, set := options["enableAutoFixing"].(bool); set && !autoFix {
		retries = 0
	}
	schema := sentimentV2Schema(names, detailed)
	ports := make(map[string]int, len(names))
	for index, name := range names {
		ports[strings.ToLower(name)] = index
	}

	output := make(workflow.NodeOutput, len(names))
	for index := range output {
		output[index] = []workflow.Item{}
	}
	calls := chainCallLog(request)
	for index, item := range input["main"] {
		calls.BeginItem(index)
		scope := expressionContext(item, input, request, index)
		resolved, err := expression.Resolve(ir.Parameters, scope)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		answering, err := model.forItem(scope)
		if err != nil {
			return nil, err
		}
		text := chainInputText(resolved, "inputText", item)
		if text == "" {
			return nil, fmt.Errorf("node %q: the text to analyse is empty; set inputText or give the item a %s field", ir.Name, defaultChainInputField)
		}
		messages := withFormatInstructions(
			[]ai.Message{
				{Role: ai.RoleSystem, Content: sentimentV2SystemTurn(resolved, names)},
				{Role: ai.RoleUser, Content: "Place the sentiment of the text below in one of these categories: " +
					strings.Join(names, ", ") + ".\n\nText:\n" + text},
			},
			ai.FormatInstructions(schema),
		)
		answer, err := executor.chain.completeChainItem(ctx, ir, request, calls, answering,
			chainModelRequest(answering, messages), schema, retries, true)
		if err != nil {
			return nil, err
		}
		parsed, isObject := answer.JSON["output"].(map[string]any)
		category, isText := parsed["sentiment"].(string)
		if !isObject || !isText {
			return nil, fmt.Errorf("node %q: the analyser's answer carried no sentiment", ir.Name)
		}
		port, known := ports[strings.ToLower(category)]
		if !known {
			// The schema's enum held the model to the categories, so a name
			// outside them is a bug rather than an answer; naming it beats
			// dropping the item.
			return nil, fmt.Errorf("node %q: the model answered %q, which is not one of this node's categories", ir.Name, category)
		}
		result := map[string]any{sentimentCategoryKey: names[port]}
		if detailed {
			result[sentimentStrengthKey] = parsed[sentimentStrengthKey]
			result[sentimentConfidence] = parsed[sentimentConfidence]
		}
		routed := routedItem(ir, item, index)
		// Into fields of its own: the next item's expressions read this one.
		fields := make(map[string]any, len(routed.JSON)+1)
		maps.Copy(fields, routed.JSON)
		fields[sentimentResultField] = result
		routed.JSON = fields
		output[port] = append(output[port], routed)
	}
	return output, nil
}
