package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Code Tool: JavaScript an AI Agent calls as a tool, the way n8n's Code
// Tool works. The code reads what the model sent as `query` and returns the
// tool's answer. It runs on the same runtime the Code (JavaScript) node runs
// on, through that node's own executor, so it gets the same sandbox, the same
// limits, the same worker confinement and the same egress policy for
// this.helpers.httpRequest; nothing about it is a second runtime.
const (
	CodeToolExecutorID = "core.codeTool"
	CodeToolNodeType   = "kilasflow.codeTool"

	toolKindCode = "code"
)

// The Code Tool's parameter values, in n8n's own spelling, so an imported
// node's parameters are a copy.
const (
	CodeToolLanguageJavaScript = "javaScript"
	CodeToolLanguagePython     = "python"

	CodeToolSchemaFromExample = "fromJson"
	CodeToolSchemaManual      = "manual"
)

// DefaultCodeToolJS is n8n's default body. n8n leaves a parameter holding its
// default out of an export, so an imported Code Tool without jsCode ran this.
const DefaultCodeToolJS = "// Example: convert the incoming query to uppercase and return it\nreturn query.toUpperCase()"

// DefaultCodeToolPython is n8n's default Python body, kept so a Python tool
// without pythonCode exports back as it came.
const DefaultCodeToolPython = "# Example: convert the incoming query to uppercase and return it\nreturn _query.upper()"

// DefaultCodeToolSchemaExample and DefaultCodeToolInputSchema are n8n's
// defaults for the two schema fields, applied when an imported node turned
// the input schema on and left the field at its default (and so out of the
// export).
const (
	DefaultCodeToolSchemaExample = "{\n\t\"some_input\": \"some_value\"\n}"
	DefaultCodeToolInputSchema   = "{\n\"type\": \"object\",\n\"properties\": {\n\t\"some_input\": {\n\t\t\"type\": \"string\",\n\t\t\"description\": \"Some input to the function\"\n\t\t}\n\t}\n}"
)

// codeToolPythonAdvice is what a Python Code Tool is told, by validation, a
// run and the importer alike.
const codeToolPythonAdvice = "Rewrite the tool's code in JavaScript, which this server runs with the same `query` input, " +
	"or replace it with an HTTP Request Tool or a Workflow Tool."

// CodeToolPythonRefusal is the one sentence for a Python Code Tool. Exported
// so the importer says exactly what the node's validation says.
func CodeToolPythonRefusal() string {
	return jsrun.Refusal("is written in Python", codeToolPythonAdvice)
}

// The wrapper the tool's code runs in, as the body of a "Run once for all
// items" Code node over one item that carries the query.
//
// Wrapping rather than a runtime mode of its own is what keeps the tool on
// exactly the Code node's runtime: the same analysis, the same globals, the
// same limits and the same return check, with nothing for the two to drift
// apart on. The user's code is an inner function, so a `const query` or
// `const items` of its own is a legal shadow rather than a redeclaration.
//
// The prelude has no newline, so the user's line N is still line N in an
// error, and inCodeTool puts the columns of line 1 right. The answer is turned
// into what the server reads in JavaScript, so a number becomes the text
// JavaScript gives it, as n8n's String coercion does.
const (
	codeToolPrelude = "let query = $input.first().json.query; const kilasflowToolValue = await (async function () {"
	codeToolTrailer = "\n}).call(this);\n" +
		"return [{ json: (typeof kilasflowToolValue === 'string' || typeof kilasflowToolValue === 'number')" +
		" ? { text: String(kilasflowToolValue) } : { type: typeof kilasflowToolValue } }];"
)

// wrapCodeTool is the body a Code Tool's source runs as.
func wrapCodeTool(source string) string {
	return codeToolPrelude + source + codeToolTrailer
}

// inCodeTool is an error of the wrapped code as one of the user's: a syntax
// error names a column, and on line 1 it counts from the prelude.
func inCodeTool(err error) error {
	var syntax *jsrun.SyntaxError
	if !errors.As(err, &syntax) || syntax.Line != 1 || syntax.Column <= len(codeToolPrelude) {
		return err
	}
	return &jsrun.SyntaxError{Message: syntax.Message, Line: 1, Column: syntax.Column - len(codeToolPrelude)}
}

// codeToolMaxResult bounds what goes back to the model, as the other tools'
// answers are bounded: a tool turn is paid for in tokens, and the runtime's
// own output cap (megabytes) is far past what a model should be handed.
const codeToolMaxResult = 64 << 10

func codeToolNode() node.Definition {
	return node.Definition{
		Type:        CodeToolNodeType,
		Version:     workflow.V(1),
		DisplayName: "Code Tool",
		Description: "Lets an AI Agent call JavaScript you write. The code reads the model's input as `query` and returns the answer as a string.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:code-xml"},
		IconColor:   "#a855f7",
		Inputs:      nil,
		Outputs:     []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Parameters: []node.PropertyDefinition{
			toolNameProperty(),
			toolDescriptionProperty(),
			{
				Key: "language", Label: "Language", Kind: node.PropertyOptions, Default: CodeToolLanguageJavaScript,
				Options: []node.PropertyOption{
					{Label: "JavaScript", Value: CodeToolLanguageJavaScript},
					{Label: "Python (not run)", Value: CodeToolLanguagePython},
				},
				Description: "JavaScript runs. Python is kept as it was imported so it can be ported; a tool written in it cannot run.",
			},
			{
				Key: "jsCode", Label: "JavaScript", Kind: node.PropertyString, Required: true, Default: DefaultCodeToolJS,
				TypeOptions: &node.TypeOptions{Rows: 12, Editor: node.EditorCode, EditorLanguage: node.EditorLanguageJavaScript},
				Description: "The body of an async function. The model's input is in `query`: a string, or an object when an input schema is set. " +
					"Return a string; a number is turned into one, anything else is an error. require() and this.helpers.httpRequest work as in the Code (JavaScript) node.",
				VisibleWhen: []node.VisibilityCondition{{Key: "language", Equals: CodeToolLanguageJavaScript}},
			},
			{
				Key: "pythonCode", Label: "Python", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 12, Editor: node.EditorCode, EditorLanguage: node.EditorLanguagePython},
				Description: "The original Python, kept exactly as it arrived. It is not run.",
				VisibleWhen: []node.VisibilityCondition{{Key: "language", Equals: CodeToolLanguagePython}},
			},
			{
				Key: "specifyInputSchema", Label: "Specify input schema", Kind: node.PropertyBoolean, Default: false,
				Description: "Ask the model for structured input. Its arguments are checked against the schema, and `query` is then the object it sent.",
			},
			{
				Key: "schemaType", Label: "Schema type", Kind: node.PropertyOptions, Default: CodeToolSchemaFromExample,
				Options: []node.PropertyOption{
					{Label: "Generate from JSON example", Value: CodeToolSchemaFromExample},
					{Label: "Define using JSON Schema", Value: CodeToolSchemaManual},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "specifyInputSchema", Equals: true}},
			},
			{
				Key: "jsonSchemaExample", Label: "JSON example", Kind: node.PropertyString, Default: DefaultCodeToolSchemaExample,
				TypeOptions: &node.TypeOptions{Rows: 6, Editor: node.EditorCode, EditorLanguage: node.EditorLanguageJSON},
				Description: "One example of the input; the schema is inferred from it. An expression is read for each item.",
				VisibleWhen: []node.VisibilityCondition{{Key: "specifyInputSchema", Equals: true}, {Key: "schemaType", Equals: CodeToolSchemaFromExample}},
			},
			{
				Key: "inputSchema", Label: "Input schema", Kind: node.PropertyString, Default: DefaultCodeToolInputSchema,
				TypeOptions: &node.TypeOptions{Rows: 8, Editor: node.EditorCode, EditorLanguage: node.EditorLanguageJSON},
				Description: "The input as a JSON Schema object. An expression is read for each item.",
				VisibleWhen: []node.VisibilityCondition{{Key: "specifyInputSchema", Equals: true}, {Key: "schemaType", Equals: CodeToolSchemaManual}},
			},
		},
		SharedSettings: settingsSince020(looseDates),
		ExecutorID:     CodeToolExecutorID,
		Validate:       validateCodeToolConfiguration,
		Codex:          toolCodex(),
	}
}

// codeToolLanguage is the node's language, JavaScript when it names none, as
// n8n's default is.
func codeToolLanguage(parameters map[string]any) string {
	language := strings.TrimSpace(textParameter(parameters, "language"))
	if language == "" {
		return CodeToolLanguageJavaScript
	}
	return language
}

// codeToolSource is the JavaScript the node runs, n8n's default body when it
// has none of its own.
func codeToolSource(parameters map[string]any) string {
	if _, present := parameters["jsCode"]; !present {
		return DefaultCodeToolJS
	}
	return textParameter(parameters, "jsCode")
}

func validateCodeToolConfiguration(n workflow.Node) error {
	if err := validateToolNameAndDescription(n); err != nil {
		return err
	}
	if !isJavaScript(codeToolLanguage(n.Parameters)) {
		return errors.New(CodeToolPythonRefusal())
	}
	source := codeToolSource(n.Parameters)
	if strings.TrimSpace(source) == "" {
		return errors.New("the code is empty")
	}
	if err := AnalyzeCodeTool(source); err != nil {
		return err
	}
	_, err := CodeToolInputSchema(n.Parameters)
	return err
}

// AnalyzeCodeTool checks a Code Tool's JavaScript without running it, in the
// wrapper it runs in, with the Code node's own analysis. Exported so the
// importer refuses what the node's validation refuses, in the same words.
func AnalyzeCodeTool(source string) error {
	_, err := jsrun.Analyze(wrapCodeTool(source), jsrun.ModeAllItems)
	return inCodeTool(err)
}

// CodeToolInputSchema reads the input schema a Code Tool asks the model for:
// nil when it asks for a plain string. The schema is held to an object,
// because a tool's arguments are one.
//
// The two schema sources read through the output parser's own reader, so an
// example infers the same shape and a schema is held to the same keywords as
// a Structured Output Parser's.
//
// One that an expression decides is nil here. It is known when the tool is read
// for an item.
func CodeToolInputSchema(parameters map[string]any) (map[string]any, error) {
	for _, key := range codeToolSchemaFields(parameters) {
		if expression.IsExpression(parameters[key]) {
			return nil, nil
		}
	}
	if specified, _ := parameters["specifyInputSchema"].(bool); !specified {
		return nil, nil
	}
	read := map[string]any{}
	switch mode := textParameter(parameters, "schemaType"); mode {
	case "", CodeToolSchemaFromExample:
		read[ai.OutputParserSchemaTypeKey] = ai.OutputSchemaExample
		read[ai.OutputParserExampleKey] = DefaultCodeToolSchemaExample
		if value, present := parameters["jsonSchemaExample"]; present && value != nil && value != "" {
			read[ai.OutputParserExampleKey] = value
		}
	case CodeToolSchemaManual:
		read[ai.OutputParserSchemaTypeKey] = ai.OutputSchemaJSONSchema
		read[ai.OutputParserSchemaKey] = DefaultCodeToolInputSchema
		if value, present := parameters["inputSchema"]; present && value != nil && value != "" {
			read[ai.OutputParserSchemaKey] = value
		}
	default:
		return nil, fmt.Errorf("schemaType must be %q or %q", CodeToolSchemaFromExample, CodeToolSchemaManual)
	}
	schema, _, err := ai.ParseOutputSchema(read)
	if err != nil {
		return nil, fmt.Errorf("the input schema: %w", err)
	}
	if kind, _ := schema["type"].(string); kind != "object" {
		return nil, errors.New("the input schema must describe an object, because a tool's arguments are one")
	}
	return schema, nil
}

// codeToolSchemaFields are the fields that say what input a Code Tool asks for, as
// its other settings have it.
func codeToolSchemaFields(parameters map[string]any) []string {
	fields := []string{"specifyInputSchema"}
	if specified := parameters["specifyInputSchema"]; specified != true && !expression.IsExpression(specified) {
		return fields
	}
	fields = append(fields, "schemaType")
	kind := parameters["schemaType"]
	if expression.IsExpression(kind) || kind != CodeToolSchemaManual {
		fields = append(fields, "jsonSchemaExample")
	}
	if expression.IsExpression(kind) || kind == CodeToolSchemaManual {
		fields = append(fields, "inputSchema")
	}
	return fields
}

// codeToolExecutor emits a Code Tool descriptor. It holds the JavaScript
// executor only to refuse at the tool node itself when the deployment turned
// JavaScript off, rather than leaving the refusal to the agent's first call.
type codeToolExecutor struct {
	javaScript *JSCodeExecutor
}

func (executor codeToolExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if executor.javaScript != nil && executor.javaScript.disabled != "" {
		return nil, fmt.Errorf("node %q: %s", ir.Name, executor.javaScript.disabled)
	}
	if err := validateCodeToolConfiguration(workflow.Node{Name: ir.Name, Parameters: ir.Parameters}); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// What the other settings hide is not read, so an expression left there is not
	// either.
	read := map[string]any{"jsCode": codeToolSource(ir.Parameters)}
	for _, key := range append([]string{"toolName", "toolDescription", "language"}, codeToolSchemaFields(ir.Parameters)...) {
		if value := ir.Parameters[key]; value != nil && value != "" {
			read[key] = value
		}
	}
	ir.Parameters = read
	return orWritten(toolKindCode, executeCodeToolDescriptor)(ctx, ir, input, request)
}

// executeCodeToolDescriptor emits the descriptor of a Code Tool whose parameters
// are values.
func executeCodeToolDescriptor(_ context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if !isJavaScript(codeToolLanguage(ir.Parameters)) {
		return nil, fmt.Errorf("node %q: %s", ir.Name, CodeToolPythonRefusal())
	}
	for _, field := range [][2]string{{"jsonSchemaExample", "JSON example"}, {"inputSchema", "Input schema"}} {
		if value, present := ir.Parameters[field[0]]; present && strings.TrimSpace(textValue(value, "")) == "" &&
			slices.Contains(codeToolSchemaFields(ir.Parameters), field[0]) {
			return nil, fmt.Errorf("node %q: the expression in %s gave nothing for this item", ir.Name, field[1])
		}
	}
	schema, err := CodeToolInputSchema(ir.Parameters)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	descriptor := map[string]any{
		"kind":        toolKindCode,
		"name":        toolNameFor(ir),
		"description": textValue(ir.Parameters["toolDescription"], ""),
		"nodeName":    ir.Name,
		"nodeId":      ir.ID,
		"jsCode":      codeToolSource(ir.Parameters),
	}
	if schema != nil {
		descriptor["inputSchema"] = schema
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: descriptor}}}}, nil
}

// WithAgentJavaScript hands the agent the deployment's JavaScript executor,
// which Code Tools run on. Without it they run on the shipped defaults in
// this process, under the agent's own egress policy.
func WithAgentJavaScript(javaScript *JSCodeExecutor) AgentOption {
	return func(executor *AgentExecutor) {
		executor.javaScript = javaScript
	}
}

// codeToolFrom wraps a Code Tool descriptor as a callable tool.
func (executor *AgentExecutor) codeToolFrom(ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error) {
	name := textValue(descriptor["name"], "")
	if name == "" {
		return nil, fmt.Errorf("node %q: a connected tool has no name", ir.Name)
	}
	javaScript := executor.javaScript
	if javaScript == nil {
		javaScript = &JSCodeExecutor{runner: defaultJSRunner(), http: newCodeHTTP(executor.httpTool.policy)}
	}
	nodeName := textValue(descriptor["nodeName"], name)
	if javaScript.disabled != "" {
		return nil, fmt.Errorf("node %q: tool %q: %s", ir.Name, nodeName, javaScript.disabled)
	}
	source, _ := descriptor["jsCode"].(string)
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("node %q: tool %q has no code", ir.Name, nodeName)
	}
	schema, _ := descriptor["inputSchema"].(map[string]any)
	return &codeTool{
		name:        name,
		description: textValue(descriptor["description"], ""),
		source:      source,
		schema:      schema,
		node:        workflow.IRNode{ID: textValue(descriptor["nodeId"], ""), Name: nodeName},
		javaScript:  javaScript,
		request:     request,
	}, nil
}

// codeTool runs a Code Tool's JavaScript once per call.
type codeTool struct {
	name        string
	description string
	source      string
	// schema is the input schema the model is asked for, or nil for n8n's
	// plain string input.
	schema map[string]any
	// node is the Code Tool node, for its console output and its static
	// data, which are its own and not the agent's.
	node       workflow.IRNode
	javaScript *JSCodeExecutor
	request    engine.Request
	// item is the agent's input item this call answers (bindToolsToItem).
	item workflow.Item
}

func (tool *codeTool) Definition() ai.ToolDefinition {
	if tool.schema != nil {
		return ai.ToolDefinition{Name: tool.name, Description: tool.description, Parameters: tool.schema}
	}
	return ai.ToolDefinition{
		Name:        tool.name,
		Description: tool.description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "The input to the tool."},
			},
			"required": []string{"query"},
		},
	}
}

// ErrCodeToolOutput is a Code Tool whose code returned something other than a
// string or a number, which n8n refuses as the wrong output type.
var ErrCodeToolOutput = errors.New("wrong output type returned")

// Invoke runs the code with the model's input as `query`.
//
// A failure goes back to the agent as the tool's error, which the model is
// shown, as n8n shows it "There was an error" — the run goes on and the model
// may try again. The answer is what the code returned when that is a string,
// the text JavaScript gives a number, and otherwise ErrCodeToolOutput.
func (tool *codeTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	query, err := tool.query(arguments)
	if err != nil {
		return "", err
	}
	item := workflow.Item{JSON: tool.itemJSON(query), Paired: tool.item.Paired}
	input := workflow.NodeInput{"main": []workflow.Item{item}}
	roots := jsRootsOf(tool.node, input, tool.request)
	roots.Helpers = &codeHelpers{ctx: ctx, http: tool.javaScript.http, request: tool.request, items: input["main"], node: tool.node.Name}
	result, err := tool.javaScript.runner.Run(ctx, jsrun.Task{
		Source:     wrapCodeTool(tool.source),
		Mode:       jsrun.ModeAllItems,
		Items:      input["main"],
		Roots:      roots,
		LooseDates: workflow.KeepsOldResults(tool.node.Settings),
		// A worker pool keeps each tenant's code on workers of its own, the
		// tool's as much as a Code node's.
		Tenant: tool.request.Execution.TenantID,
	})
	if tool.node.ID != "" {
		emitConsole(tool.request, tool.node, result)
	}
	if err == nil {
		err = keepStaticData(ctx, tool.request, tool.node.Name, result.StaticData)
	}
	if err != nil {
		return "", fmt.Errorf("tool %q: %w", tool.name, inCodeTool(err))
	}
	return codeToolAnswer(result.Items)
}

// itemJSON is the code's `$json`: the item the agent is answering, as in n8n, and in
// it the query, which is all there was before 0.2.0. The item crosses into the
// script, so code that reads no input goes without.
func (tool *codeTool) itemJSON(query any) map[string]any {
	object := map[string]any{}
	if slices.ContainsFunc([]string{"$json", "$input", "items"}, func(root string) bool { return strings.Contains(tool.source, root) }) {
		maps.Copy(object, tool.item.JSON)
	}
	object["query"] = query
	return object
}

// query is what the code sees as `query`: the object the model sent when the
// tool has a schema, checked against it, and otherwise the string.
func (tool *codeTool) query(arguments json.RawMessage) (any, error) {
	if tool.schema == nil {
		return wikipediaQueryFrom(arguments), nil
	}
	var value any
	if trimmed := strings.TrimSpace(string(arguments)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(arguments, &value); err != nil {
			return nil, fmt.Errorf("the arguments are not JSON: %w", err)
		}
	}
	if value == nil {
		value = map[string]any{}
	}
	if err := ai.ValidateValue(tool.schema, value, ""); err != nil {
		return nil, fmt.Errorf("the arguments do not match the tool's input schema: %w", err)
	}
	return value, nil
}

// codeToolAnswer reads what the wrapper returned: the text of a string or a
// number, or the type of anything else.
func codeToolAnswer(items []workflow.Item) (string, error) {
	if len(items) != 1 || items[0].JSON == nil {
		return "", jsrun.EngineFaultError("a Code Tool's run did not return its one answer")
	}
	if text, ok := items[0].JSON["text"].(string); ok {
		if len(text) > codeToolMaxResult {
			text = truncateUTF8(text, codeToolMaxResult)
		}
		return text, nil
	}
	kind, _ := items[0].JSON["type"].(string)
	return "", fmt.Errorf("%w: the code should return a string, but it returned %s", ErrCodeToolOutput, article(kind))
}

// article puts JavaScript's typeof answer in a sentence: "an object", "a
// boolean", "undefined".
func article(kind string) string {
	switch kind {
	case "":
		return "nothing"
	case "undefined":
		return "undefined"
	case "object":
		return "an object"
	default:
		return "a " + kind
	}
}
