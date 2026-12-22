package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ToolTriggerNodeType is the trigger that publishes a workflow as a tool the
// host's own agent can call, through GET /api/v1/tools and
// POST /api/v1/tools/{name}/call.
const (
	ToolTriggerNodeType   = "kilasflow.toolTrigger"
	ToolTriggerExecutorID = "core.toolTrigger"
)

const (
	// maxToolInputs bounds how many inputs one tool declares. A model fills
	// them in from a conversation, and a form this long is one it gets wrong.
	maxToolInputs = 50
	// maxToolDescription bounds a tool's and an input's description, which are
	// sent to a model on every turn.
	maxToolDescription = 2000
	// maxToolChoices bounds one input's list of allowed values.
	maxToolChoices = 100
	// maxToolChoiceLength bounds one allowed value.
	maxToolChoiceLength = 200
)

// toolNamePattern is what a tool may be called. Every model API accepts it, and
// one case means no two tools differ only by a capital a model may not copy.
// toolInputPattern is an identifier, so `$json.input.<name>` always parses.
var (
	toolNamePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	toolInputPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

// The types an input can have. They are JSON Schema's own names, because they
// become one.
const (
	toolInputString  = "string"
	toolInputNumber  = "number"
	toolInputInteger = "integer"
	toolInputBoolean = "boolean"
)

// toolTrigger publishes the workflow as one tool.
//
// It is its own trigger and not a mode of the MCP Server Trigger: that one
// serves a protocol to a client that holds the workflow's URL, one workflow at
// a time, and its tools are the nodes attached to it. A host that embeds
// KilasFlow has an agent of its own and one tenant key, and asks for every
// tool of the tenant at once; here the workflow itself is the tool.
func toolTrigger() node.Definition {
	return node.Definition{
		Type:        ToolTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Tool Trigger",
		Description: "Lets the AI agent of the app KilasFlow is built into run this workflow as a tool.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:hammer"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.name }}",
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "name", Label: "Tool Name", Kind: node.PropertyString, Required: true,
				Description: "The name the agent calls, such as check_order_status. Small letters, numbers and underscores, starting with a letter, up to 64, " +
					"and no other active workflow of the workspace may use it.",
			},
			{
				Key: "description", Label: "When to Use It", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 3},
				Description: "What the tool does and when to call it, such as: Looks up a repair by its receipt number. Use it when the customer asks if their item is ready. " +
					"The agent decides from this text alone.",
			},
			{
				Key: "inputs", Label: "Inputs", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add input"},
				Description: "What the agent fills in when it calls the tool. The workflow reads each one as {{ $json.input.<name> }}. " +
					"A call that leaves out a required input, or sends the wrong type, is refused before the workflow runs.",
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Input",
					Fields: []node.PropertyDefinition{
						{
							Key: "name", Label: "Name", Kind: node.PropertyString, Required: true,
							Description: "Letters, numbers and underscores, such as receipt_number.",
						},
						{
							Key: "type", Label: "Type", Kind: node.PropertyOptions, Default: toolInputString,
							Options: []node.PropertyOption{
								{Label: "Text", Value: toolInputString},
								{Label: "Number", Value: toolInputNumber},
								{Label: "Whole Number", Value: toolInputInteger},
								{Label: "Yes or No", Value: toolInputBoolean},
							},
						},
						{Key: "required", Label: "Required", Kind: node.PropertyBoolean, Default: true},
						{
							Key: "description", Label: "Description", Kind: node.PropertyString,
							Description: "What to put here, such as: The number printed on the receipt. The agent reads it.",
						},
						{
							Key: "choices", Label: "Choices", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
							Description: "The only values allowed, separated by commas or one per line. Empty allows any.",
							VisibleWhen: []node.VisibilityCondition{
								{Key: "type", Equals: toolInputString},
								{Key: "type", Equals: toolInputNumber},
								{Key: "type", Equals: toolInputInteger},
							},
						},
					},
				}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ToolTriggerExecutorID,
		Validate:       validateToolTrigger,
	}
}

// executeToolTrigger emits the call: `input` is what the agent filled in, and
// `context` is what the host says about the call, which the agent never sees
// or chooses. Both keys are always there, so a manual run with no input does
// not break `{{ $json.context.contact }}` halfway down the workflow.
func executeToolTrigger(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	item := workflow.Item{JSON: make(map[string]any, len(request.Input.JSON)+2), Binary: request.Input.Binary}
	for key, value := range request.Input.JSON {
		item.JSON[key] = value
	}
	for _, key := range []string{"input", "context"} {
		if item.JSON[key] == nil {
			item.JSON[key] = map[string]any{}
		}
	}
	return workflow.NodeOutput{{item}}, nil
}

func validateToolTrigger(n workflow.Node) error {
	_, err := toolOf(n)
	return err
}

// ExtractTools pulls the tools out of a document. A disabled trigger publishes
// none. Activation compiles the document first, so a trigger that does not
// parse never reaches this; one that somehow did is left out rather than
// published half read.
func ExtractTools(document workflow.Document) []repository.ToolTrigger {
	var tools []repository.ToolTrigger
	for _, candidate := range document.Nodes {
		if candidate.Type != ToolTriggerNodeType || candidate.Disabled {
			continue
		}
		if tool, err := toolOf(candidate); err == nil {
			tools = append(tools, tool)
		}
	}
	return tools
}

// toolOf reads the tool a trigger declares. The validator, the extractor and
// so the published schema all go through it, so a tool that activates is the
// tool a call is checked against.
func toolOf(n workflow.Node) (repository.ToolTrigger, error) {
	name := strings.TrimSpace(textParameter(n.Parameters, "name"))
	if !toolNamePattern.MatchString(name) {
		return repository.ToolTrigger{}, fmt.Errorf("the tool name must be small letters, numbers and underscores, starting with a letter, at most 64, such as check_order_status")
	}
	description := strings.TrimSpace(textParameter(n.Parameters, "description"))
	if description == "" {
		return repository.ToolTrigger{}, fmt.Errorf("a tool needs a description that says when to use it: the agent decides from it")
	}
	if utf8.RuneCountInString(description) > maxToolDescription {
		return repository.ToolTrigger{}, fmt.Errorf("the tool's description is longer than %d characters", maxToolDescription)
	}
	schema, err := toolInputSchema(n.Parameters["inputs"])
	if err != nil {
		return repository.ToolTrigger{}, err
	}
	return repository.ToolTrigger{NodeID: n.ID, Name: name, Description: description, InputSchema: schema}, nil
}

// toolInputSchema turns the input list into the JSON Schema a call is checked
// against and a host hands to its model.
func toolInputSchema(raw any) (map[string]any, error) {
	declaration, _ := raw.(map[string]any)
	entries, _ := declaration["values"].([]any)
	if len(entries) > maxToolInputs {
		return nil, fmt.Errorf("a tool takes at most %d inputs", maxToolInputs)
	}
	properties := make(map[string]any, len(entries))
	required := []any{}
	for index, entry := range entries {
		field, _ := entry.(map[string]any)
		name := strings.TrimSpace(textValue(field["name"], ""))
		if !toolInputPattern.MatchString(name) {
			return nil, fmt.Errorf("input %d needs a name of letters, numbers and underscores, not starting with a number, at most 64", index+1)
		}
		if _, repeated := properties[name]; repeated {
			return nil, fmt.Errorf("the input %q is listed twice", name)
		}
		property, err := toolInputProperty(name, field)
		if err != nil {
			return nil, err
		}
		properties[name] = property
		// Absent means required: that is the form's default, and a document
		// written by hand should not mean something the form would not show.
		if isRequired, stated := field["required"].(bool); !stated || isRequired {
			required = append(required, name)
		}
	}
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("the tool's inputs: %w", err)
	}
	if len(encoded) > apischema.MaxSchemaBytes {
		return nil, fmt.Errorf("the tool's inputs, with their descriptions and choices, are longer than %d bytes", apischema.MaxSchemaBytes)
	}
	if _, err := apischema.Compile(schema); err != nil {
		return nil, fmt.Errorf("the tool's inputs: %w", err)
	}
	return schema, nil
}

func toolInputProperty(name string, field map[string]any) (map[string]any, error) {
	kind := textValue(field["type"], toolInputString)
	switch kind {
	case toolInputString, toolInputNumber, toolInputInteger, toolInputBoolean:
	default:
		return nil, fmt.Errorf("the input %q has the unsupported type %q", name, kind)
	}
	property := map[string]any{"type": kind}
	if description := strings.TrimSpace(textValue(field["description"], "")); description != "" {
		if utf8.RuneCountInString(description) > maxToolDescription {
			return nil, fmt.Errorf("the description of the input %q is longer than %d characters", name, maxToolDescription)
		}
		property["description"] = description
	}
	if kind == toolInputBoolean {
		// The field is hidden for a yes or no, so what an earlier type left
		// in it is not something the author can see or clear.
		return property, nil
	}
	choices, err := toolInputChoices(name, kind, textValue(field["choices"], ""))
	if err != nil {
		return nil, err
	}
	if len(choices) > 0 {
		property["enum"] = choices
	}
	return property, nil
}

func toolInputChoices(name, kind, raw string) ([]any, error) {
	var choices []any
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		text := strings.TrimSpace(part)
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		if utf8.RuneCountInString(text) > maxToolChoiceLength {
			return nil, fmt.Errorf("a choice of the input %q is longer than %d characters", name, maxToolChoiceLength)
		}
		if kind == toolInputString {
			choices = append(choices, text)
			continue
		}
		number, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || (kind == toolInputInteger && number != float64(int64(number))) {
			return nil, fmt.Errorf("the choice %q of the input %q is not a valid %s", text, name, kind)
		}
		choices = append(choices, number)
	}
	if len(choices) > maxToolChoices {
		return nil, fmt.Errorf("the input %q lists more than %d choices", name, maxToolChoices)
	}
	return choices, nil
}
