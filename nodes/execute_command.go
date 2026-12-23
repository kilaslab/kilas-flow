package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Execute Command runs a program where KilasFlow runs. It is HomeOnly: there for
// the server's owner, in the server's own workspace, and for nobody else until the
// operator grants it to a tenant. internal/hostcommand says what a command may do
// and how it is held.
const (
	ExecuteCommandExecutorID = "core.executeCommand"
	ExecuteCommandNodeType   = "kilasflow.executeCommand"
)

// The run parameter's values.
const (
	executeCommandShell   = "shell"
	executeCommandProgram = "program"
)

const (
	maxCommandArguments = 1000
	maxCommandVariables = 200
)

func executeCommandNode() node.Definition {
	inShell := []node.VisibilityCondition{{Key: "run", Equals: executeCommandShell}}
	asProgram := []node.VisibilityCondition{{Key: "run", Equals: executeCommandProgram}}
	return node.Definition{
		Type:        ExecuteCommandNodeType,
		Version:     workflow.V(1),
		DisplayName: "Execute Command",
		Description: "Runs a command on the server, or in the container, that KilasFlow itself runs in, and returns what it printed.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:terminal"},
		IconColor:   "#334155",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		HomeOnly:    true,
		Parameters: []node.PropertyDefinition{
			{
				Key: "notice", Label: "Runs on KilasFlow's own server", Kind: node.PropertyNotice,
				Description: "Whoever can edit this workflow can run commands there. Never put text from a webhook, a form or a chat into the command with an expression: " +
					"it can hold a command of its own. Add it under Variables and write \"$NAME\", quotes included, in the command.",
			},
			{
				Key: "run", Label: "Run", Kind: node.PropertyOptions, Default: executeCommandShell,
				Options: []node.PropertyOption{
					{Label: "Shell command", Value: executeCommandShell},
					{Label: "Program and arguments", Value: executeCommandProgram},
				},
				Description: "A program gets its arguments as they are, so an argument may hold any text. A shell reads the whole command, and quotes, $, ; and | mean something in it.",
			},
			{
				Key: "command", Label: "Command", Kind: node.PropertyString, Required: true, VisibleWhen: inShell,
				TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "Given to /bin/sh, such as: ffmpeg -y -i in.mp4 out.mp3. It starts in this workspace's files folder, the one Read/Write Files from Disk uses.",
			},
			{
				Key: "program", Label: "Program", Kind: node.PropertyString, Required: true, VisibleWhen: asProgram,
				Description: "A program's name, such as ffmpeg, or its path. It cannot be an expression.",
			},
			{
				Key: "arguments", Label: "Arguments", Kind: node.PropertyFixedCollection, VisibleWhen: asProgram,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add argument"},
				Description: "One argument to a row, without quotes around it. Many programs read an argument that starts with - as an option of theirs.",
				Groups: []node.PropertyGroup{{Key: "values", Label: "Argument", Fields: []node.PropertyDefinition{
					{Key: "value", Label: "Value", Kind: node.PropertyString},
				}}},
			},
			{
				Key: "variables", Label: "Variables", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add variable"},
				Description: "Environment variables for the command. A value may be any text: the shell does not read it, as long as the command has the name in quotes, as in \"$TITLE\".",
				Groups: []node.PropertyGroup{{Key: "values", Label: "Variable", Fields: []node.PropertyDefinition{
					{Key: "name", Label: "Name", Kind: node.PropertyString, Required: true, Description: "Letters, digits and _, such as TITLE."},
					{Key: "value", Label: "Value", Kind: node.PropertyString},
				}}},
			},
			{
				Key: "executeOnce", Label: "Execute once", Kind: node.PropertyBoolean, Default: true,
				Description: "Runs the command for the first item only. Off, it runs for each item, one after another.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection, Default: map[string]any{},
				Fields: []node.PropertyDefinition{
					{
						Key: "input", Label: "Standard input", Kind: node.PropertyString, Default: "",
						TypeOptions: &node.TypeOptions{Rows: 3},
						Description: "Text the command reads as if it was typed in.",
					},
					{
						Key: "timeoutSeconds", Label: "Time limit (seconds)", Kind: node.PropertyNumber,
						Description: "Ends the command, and everything it started, after this long. It can lower the server's limit, never raise it. The workflow's own time limit, two minutes unless its settings say otherwise, ends it too.",
					},
					{
						Key: "neverError", Label: "Never error", Kind: node.PropertyBoolean, Default: false,
						Description: "Go on when the command ends with an exit code other than 0, and return the code.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ExecuteCommandExecutorID,
		Validate:       validateExecuteCommand,
		// Execute Once is about the whole batch.
		WholeBatch: true,
	}
}

func validateExecuteCommand(n workflow.Node) error {
	for key, label := range map[string]string{"run": "how it runs", "executeOnce": "Execute once", "program": "the program"} {
		if expression.IsExpression(n.Parameters[key]) {
			return fmt.Errorf("choose %s; it cannot be an expression", label)
		}
	}
	switch how := textValue(n.Parameters["run"], executeCommandShell); how {
	case executeCommandShell:
		if value := n.Parameters["command"]; !expression.IsExpression(value) && strings.TrimSpace(textOf(value)) == "" {
			return errors.New("command is required")
		}
	case executeCommandProgram:
		if strings.TrimSpace(textOf(n.Parameters["program"])) == "" {
			return errors.New("program is required")
		}
		arguments, err := fixedCollectionRows(n.Parameters["arguments"], "arguments", "argument")
		if err != nil {
			return err
		}
		if len(arguments) > maxCommandArguments {
			return fmt.Errorf("a command takes at most %d arguments", maxCommandArguments)
		}
	default:
		return fmt.Errorf("%q is not a way to run a command that this node knows", how)
	}
	variables, err := fixedCollectionRows(n.Parameters["variables"], "variables", "variable")
	if err != nil {
		return err
	}
	if len(variables) > maxCommandVariables {
		return fmt.Errorf("a command takes at most %d variables", maxCommandVariables)
	}
	for _, row := range variables {
		// The name decides what a program does with the value, as PATH and
		// LD_PRELOAD show, so it is the author's to write.
		if expression.IsExpression(row["name"]) {
			return errors.New("write each variable's name out; it cannot be an expression")
		}
		if err := hostcommand.CheckVariableName(strings.TrimSpace(textOf(row["name"]))); err != nil {
			return err
		}
	}
	return nil
}

// ExecuteCommandIssues names each Execute Command node of a document that a caller
// with less than the tenant's whole authority brings, as CodingAgentIssues does and
// for its reason: no embed session's or scoped key's grant says anything about the
// server's machine, and a run carries no caller to ask later.
func ExecuteCommandIssues(document workflow.Document, caller string) []string {
	var issues []string
	for _, n := range document.Nodes {
		if n.Type == ExecuteCommandNodeType {
			issues = append(issues, fmt.Sprintf(
				"node %s is an Execute Command node, which runs programs on the server's machine, and %s cannot use one", embedNodeLabel(n), caller))
		}
	}
	return issues
}

// ExecuteCommandExecutor runs the Execute Command node.
type ExecuteCommandExecutor struct{ runner *hostcommand.Runner }

// NewExecuteCommandExecutor binds the node to a runner, or to none, which refuses
// every run saying so.
func NewExecuteCommandExecutor(runner *hostcommand.Runner) ExecuteCommandExecutor {
	return ExecuteCommandExecutor{runner: runner}
}

// WithCommands hands the Execute Command node what the operator allows. Without it
// the node refuses every run.
func WithCommands(runner *hostcommand.Runner) ExecutorOption {
	return func(settings *executorSettings) { settings.commands = runner }
}

// Execute implements engine.Executor.
func (executor ExecuteCommandExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if refusal := executor.runner.Refusal(ctx); refusal != "" {
		return nil, fmt.Errorf("node %q: %s", ir.Name, refusal)
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	if boolParameter(ir.Parameters["executeOnce"], true) {
		answer, err := executor.run(ctx, ir, input, request, 0)
		if err != nil {
			// One command for the batch: tolerated, it is one failed item.
			return nil, &engine.BatchFailure{Err: err}
		}
		return workflow.NodeOutput{[]workflow.Item{answer}}, nil
	}
	outcomes := make(engine.ItemOutcomes, len(items))
	output := make([]workflow.Item, 0, len(items))
	failed := false
	for index := range items {
		answer, err := executor.run(ctx, ir, input, request, index)
		if err != nil {
			if !request.TolerateItemFailures || ctx.Err() != nil {
				return nil, err
			}
			outcomes[index].Err, failed = err, true
			continue
		}
		outcomes[index].Items = []workflow.Item{answer}
		output = append(output, answer)
	}
	if failed {
		return nil, outcomes
	}
	return workflow.NodeOutput{output}, nil
}

func (executor ExecuteCommandExecutor) run(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, index int) (workflow.Item, error) {
	item := input["main"][index]
	fail := func(err error) (workflow.Item, error) {
		return workflow.Item{}, fmt.Errorf("node %q: %w", ir.Name, scrubbed{request.Scrub(err.Error()), err})
	}
	// A plain text that holds {{ is left as it is: it means something to many
	// programs, and an expression is marked as one.
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
	if err != nil {
		return fail(err)
	}
	command, err := hostCommand(parameters)
	if err != nil {
		return fail(err)
	}
	command.Tenant = request.Execution.TenantID
	result, err := executor.runner.Run(ctx, command)
	if err != nil {
		return fail(err)
	}
	options, _ := parameters["options"].(map[string]any)
	if result.ExitCode != 0 && !boolParameter(options["neverError"], false) {
		last := hostcommand.LastWords(result.Stderr)
		if last == "" {
			last = hostcommand.LastWords(result.Stdout)
		}
		if last == "" {
			last = "it printed nothing"
		}
		return fail(fmt.Errorf("the command failed with exit code %d: %s", result.ExitCode, last))
	}
	answer := map[string]any{
		"exitCode": float64(result.ExitCode),
		"stdout":   strings.TrimSpace(strings.ToValidUTF8(result.Stdout, "�")),
		"stderr":   strings.TrimSpace(strings.ToValidUTF8(result.Stderr, "�")),
	}
	if result.StderrCut {
		answer["stderrTruncated"] = true
	}
	return workflow.Item{JSON: answer, Paired: clonePaired(item.Paired)}, nil
}

// scrubbed is an error whose text had the run's secrets taken out, and that still
// is what it was, such as the end of its context.
type scrubbed struct {
	text string
	err  error
}

func (failure scrubbed) Error() string { return failure.text }
func (failure scrubbed) Unwrap() error { return failure.err }

// hostCommand reads one item's resolved parameters.
func hostCommand(parameters map[string]any) (hostcommand.Command, error) {
	var command hostcommand.Command
	text := func(value any, what string) (string, error) {
		switch value.(type) {
		case map[string]any, []any:
			return "", fmt.Errorf("%s must be text, and is a list or an object; write it as text with toJsonString()", what)
		}
		return customDataText(value)
	}
	var err error
	if textValue(parameters["run"], executeCommandShell) == executeCommandProgram {
		if command.Program, err = text(parameters["program"], "the program"); err != nil {
			return command, err
		}
		command.Program = strings.TrimSpace(command.Program)
		if command.Program == "" {
			return command, errors.New("the program is empty")
		}
		rows, err := fixedCollectionRows(parameters["arguments"], "arguments", "argument")
		if err != nil {
			return command, err
		}
		for index, row := range rows {
			argument, err := text(row["value"], fmt.Sprintf("argument %d", index+1))
			if err != nil {
				return command, err
			}
			command.Arguments = append(command.Arguments, argument)
		}
	} else {
		if command.Line, err = text(parameters["command"], "the command"); err != nil {
			return command, err
		}
		if strings.TrimSpace(command.Line) == "" {
			return command, errors.New("the command is empty")
		}
	}
	rows, err := fixedCollectionRows(parameters["variables"], "variables", "variable")
	if err != nil {
		return command, err
	}
	for _, row := range rows {
		name := strings.TrimSpace(textOf(row["name"]))
		value, err := text(row["value"], "the variable "+name)
		if err != nil {
			return command, err
		}
		command.Variables = append(command.Variables, hostcommand.Variable{Name: name, Value: value})
	}
	options, _ := parameters["options"].(map[string]any)
	if command.Stdin, err = text(options["input"], "the standard input"); err != nil {
		return command, err
	}
	limit, err := text(options["timeoutSeconds"], "the time limit")
	if err != nil {
		return command, err
	}
	if limit = strings.TrimSpace(limit); limit != "" {
		seconds := numberValue(json.Number(limit))
		if !(seconds > 0) || math.IsInf(seconds, 0) {
			return command, fmt.Errorf("the time limit must be a number of seconds above zero, and is %.40q", limit)
		}
		// The operator's own is less than a day's worth of seconds.
		command.Timeout = time.Duration(min(seconds, 1e6) * float64(time.Second))
	}
	return command, nil
}
