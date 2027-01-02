package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Coding Agent node hands a task to Claude Code or OpenCode, working on a
// folder, and goes on with what it answers. It is the one node whose work is a
// program on a machine, so it is off until an operator says where that may
// happen (codingagent.mode); internal/codingagent holds the run.
//
// The agents are named in plain text and drawn with a glyph of this editor's
// own: neither's terms lend out its logo, and Anthropic's do not lend its name
// to a feature either, which is why the node is called what it is.
const (
	CodingAgentExecutorID = "ai.codingAgent"
	CodingAgentNodeType   = "kilasflow.codingAgent"
)

// CodingAgentOff is why the node cannot run on a server that never switched it
// on. The catalogue and the run say the same.
const CodingAgentOff = "the Coding Agent node is switched off on this server; its operator switches it on with codingagent.mode"

// The provider parameter's values.
const (
	codingAgentAnthropic  = "anthropic"
	codingAgentOpenAI     = "openAi"
	codingAgentOpenRouter = "openRouter"
)

// The authentication and subscription parameters' values.
const (
	codingAgentAPIKey       = "apiKey"
	codingAgentSubscription = "subscription"
	codingAgentChatGPT      = "chatGpt"
	codingAgentCopilot      = "githubCopilot"
)

// codingAgentProviders are the credentials OpenCode can run on.
var codingAgentProviders = map[string]struct {
	credential string
	kind       codingagent.ProviderKind
	baseURL    string
}{
	codingAgentAnthropic:  {AnthropicCredentialType, codingagent.ProviderAnthropic, "https://api.anthropic.com"},
	codingAgentOpenAI:     {OpenAICredentialType, codingagent.ProviderOpenAI, "https://api.openai.com/v1"},
	codingAgentOpenRouter: {OpenRouterCredentialType, codingagent.ProviderOpenRouter, "https://openrouter.ai/api/v1"},
}

func codingAgentNode(ceilings *codingagent.Ceilings) node.Definition {
	claude := node.VisibilityCondition{Key: "agent", Equals: string(codingagent.ClaudeCode)}
	openCode := node.VisibilityCondition{Key: "agent", Equals: string(codingagent.OpenCode)}
	withKey := node.VisibilityCondition{Key: "authentication", Equals: codingAgentAPIKey}
	provider := func(value string) []node.VisibilityCondition {
		return []node.VisibilityCondition{openCode, withKey, {Key: "provider", Equals: value}}
	}
	return node.Definition{
		Type:        CodingAgentNodeType,
		Version:     workflow.V(1),
		DisplayName: "Coding Agent",
		Description: "Gives Claude Code or OpenCode a task to do in a folder, and returns its answer and the files it changed.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:code-bot"},
		IconColor:   "#0f766e",
		Inputs: []workflow.Port{
			{Name: "main", Kind: workflow.ConnectionMain},
			{Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory, MaxConnections: 1},
			{Name: "tools", DisplayName: "Tools", Kind: workflow.ConnectionTool},
			{Name: "skills", DisplayName: "Skills", Kind: workflow.ConnectionSkill},
			{Name: "outputParser", DisplayName: "Output Parser", Kind: workflow.ConnectionOutputParser, MaxConnections: 1},
		},
		Outputs: mainOutput(),
		Credentials: []node.CredentialRequirement{
			{Type: AnthropicCredentialType, VisibleWhen: []node.VisibilityCondition{claude, withKey}},
			{Type: AnthropicCredentialType, VisibleWhen: provider(codingAgentAnthropic)},
			{Type: OpenAICredentialType, VisibleWhen: provider(codingAgentOpenAI)},
			{Type: OpenRouterCredentialType, VisibleWhen: provider(codingAgentOpenRouter)},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "notice", Label: "The agent acts on what it reads", Kind: node.PropertyNotice,
				Description: "Text from an item, a web page or a file in the folder can tell the agent to do something else. " +
					"Give it the narrowest permission that does the job, and look at what it changed before you use it.",
			},
			{
				Key: "agent", Label: "Agent", Kind: node.PropertyOptions, Default: string(codingagent.ClaudeCode),
				Options: []node.PropertyOption{
					{Label: "Claude Code", Value: string(codingagent.ClaudeCode)},
					{Label: "OpenCode", Value: string(codingagent.OpenCode)},
				},
				Description: "The program that does the work. The server's operator installs it.",
			},
			{
				Key: "prompt", Label: "Prompt", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 6},
				Description: "The task, such as: fix the failing test in src/cart.test.ts and say what was wrong. Runs once for each incoming item.",
			},
			{
				Key: "authentication", Label: "Sign in with", Kind: node.PropertyOptions, Default: codingAgentAPIKey,
				Options: []node.PropertyOption{
					{Label: "API key", Value: codingAgentAPIKey},
					{Label: "Subscription on the server", Value: codingAgentSubscription},
				},
				Description: "A subscription is the server owner's own, signed in to with the agent's program on the machine that runs it, and only their workspace may use it. A shared server uses API keys.",
			},
			{
				Key: "subscription", Label: "Subscription", Kind: node.PropertyOptions, Default: codingAgentChatGPT,
				Options: []node.PropertyOption{
					{Label: "ChatGPT", Value: codingAgentChatGPT},
					{Label: "GitHub Copilot", Value: codingAgentCopilot},
				},
				VisibleWhen: []node.VisibilityCondition{openCode, {Key: "authentication", Equals: codingAgentSubscription}},
			},
			{
				Key: "provider", Label: "Model provider", Kind: node.PropertyOptions, Default: codingAgentAnthropic,
				Options: []node.PropertyOption{
					{Label: "Anthropic", Value: codingAgentAnthropic},
					{Label: "OpenAI or compatible", Value: codingAgentOpenAI},
					{Label: "OpenRouter", Value: codingAgentOpenRouter},
				},
				VisibleWhen: []node.VisibilityCondition{openCode, withKey},
			},
			{
				Key: "model", Label: "Model", Kind: node.PropertyString, Default: "",
				Description: "A model name of the provider's, such as claude-sonnet-5-6. Claude Code also takes sonnet, opus or haiku, and picks its own when this is empty. OpenCode needs one.",
			},
			{
				Key: "folder", Label: "Folder", Kind: node.PropertyString, Required: true, Default: "workspace",
				Description: "The folder the agent works in, inside this workspace's own directory on the machine that runs it. It is made when it does not exist and kept between runs.",
			},
			{
				Key: "permission", Label: "Permission", Kind: node.PropertyOptions, Default: string(codingagent.PermissionReadOnly),
				Options: []node.PropertyOption{
					{Label: "Read files", Value: string(codingagent.PermissionReadOnly)},
					{Label: "Edit files", Value: string(codingagent.PermissionEdit)},
					{Label: "Edit files and run listed commands", Value: string(codingagent.PermissionCommands)},
					{Label: "Edit files and run any command", Value: string(codingagent.PermissionFull)},
				},
				Description: "What the agent may do in the folder. Any command means any program, with the reach of the user the agent runs as. The server's operator sets the most it allows.",
			},
			{
				Key: "commands", Label: "Allowed commands", Kind: node.PropertyString, Default: "",
				TypeOptions: &node.TypeOptions{Rows: 3},
				VisibleWhen: []node.VisibilityCondition{{Key: "permission", Equals: string(codingagent.PermissionCommands)}},
				Description: "One command to a line, such as npm test or go test *; end it with a space and * to allow any arguments. A test or build command runs code the agent can edit, so allowing one is allowing any program inside the folder.",
			},
			{
				Key: "sessionId", Label: "Continue session", Kind: node.PropertyString, Default: "",
				Description: "The sessionId an earlier run returned, to go on with that conversation in the same folder. Empty starts a new one, or goes on with what a connected memory holds.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection, Default: map[string]any{},
				Fields: []node.PropertyDefinition{
					{
						Key: "instructions", Label: "Instructions", Kind: node.PropertyString, Default: "",
						TypeOptions: &node.TypeOptions{Rows: 4},
						Description: "Standing rules added to the agent's own, such as how to write code here.",
					},
					{
						Key: "repositoryUrl", Label: "Clone repository", Kind: node.PropertyString, Default: "",
						Description: "A public repository, as https://github.com/owner/repository, to clone when the folder is empty. A folder that already holds something is used as it is.",
					},
					{Key: "branch", Label: "Branch", Kind: node.PropertyString, Default: "", Description: "The branch to clone. Empty is the repository's default."},
					{
						Key: "outputSchema", Label: "Output schema", Kind: node.PropertyJSON, Default: "",
						Description: "A JSON Schema the answer has to fit, returned as `structured`. An Output Parser connected to the node says the same and is used in its place.",
					},
					{Key: "maxTurns", Label: "Maximum turns", Kind: node.PropertyNumber, Default: codingAgentTurns, Description: "How many times the agent may call the model. It can lower the server's limit, never raise it."},
					{Key: "maxBudgetUsd", Label: "Maximum cost (USD)", Kind: node.PropertyNumber, Default: codingAgentBudget, Description: "Stops the agent once its own estimate of the cost passes this. OpenCode cannot estimate a model whose price it does not know."},
					{Key: "runTimeoutSeconds", Label: "Time limit (seconds)", Kind: node.PropertyNumber, Default: codingAgentSeconds},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     CodingAgentExecutorID,
		Validate:       validateCodingAgent,
		ValidateNew:    checkCodingAgent(ceilings),
	}
}

// validateCodingAgent checks what is written out in the document. A value given
// by an expression is checked when it is known, by the run.
func validateCodingAgent(n workflow.Node) error {
	literal := func(key string) (string, bool) {
		if n.Parameters[key] == nil {
			return "", true
		}
		text, isText := n.Parameters[key].(string)
		return strings.TrimSpace(text), isText && !strings.Contains(text, "{{") && !strings.HasPrefix(text, "=")
	}
	if statementText(n.Parameters, "prompt") == "" {
		return errors.New("prompt is required")
	}
	if folder, known := literal("folder"); known && n.Parameters["folder"] != nil {
		if err := codingagent.CheckFolder(folder); err != nil {
			return err
		}
	}
	model, known := literal("model")
	if known {
		if err := codingagent.CheckModel(model); err != nil {
			return err
		}
	}
	agent, agentKnown := literal("agent")
	if agentKnown && agent == string(codingagent.OpenCode) && model == "" && known {
		return errors.New("model is required for OpenCode")
	}
	// An item's data may word the task. What the agent is allowed is the
	// author's to say, and is not read out of one.
	if _, known := literal("authentication"); !known {
		return errors.New("choose how the agent signs in from the list; it cannot be an expression")
	}
	permission, permissionKnown := literal("permission")
	if !permissionKnown {
		return errors.New("choose the permission from the list; it cannot be an expression")
	}
	if permission != string(codingagent.PermissionCommands) {
		return nil
	}
	if _, known := literal("commands"); !known {
		return errors.New("write the allowed commands out; they cannot be an expression")
	}
	commands := codingAgentCommands(textParameter(n.Parameters, "commands"))
	if len(commands) == 0 {
		return errors.New("list at least one allowed command, or choose a permission without commands")
	}
	for _, command := range commands {
		if err := codingagent.CheckCommand(command); err != nil {
			return err
		}
	}
	return nil
}

// checkCodingAgent refuses what every run would: a permission over the
// operator's ceiling, a word no list offers, and a limit that is none. Not in
// validateCodingAgent, which an active version goes through too: after the
// operator lowered the ceiling its runs fail with the same words, and the rest
// of the workflow goes on.
func checkCodingAgent(ceilings *codingagent.Ceilings) workflow.ConfigValidator {
	return func(n workflow.Node) error {
		how := textValue(n.Parameters["authentication"], codingAgentAPIKey)
		if how != codingAgentAPIKey && how != codingAgentSubscription {
			return fmt.Errorf("authentication must be %q or %q, got %q", codingAgentAPIKey, codingAgentSubscription, how)
		}
		permission := codingagent.Permission(textValue(n.Parameters["permission"], string(codingagent.PermissionReadOnly)))
		if !permission.Valid() {
			return fmt.Errorf("permission must be one of %v, got %q", codingagent.Permissions(), permission)
		}
		if ceilings != nil {
			if err := ceilings.Check(permission, how == codingAgentSubscription); err != nil {
				return fmt.Errorf("%w; choose that one or less, or have the server's operator raise the setting", err)
			}
		}
		options := maps.Clone(mapValue(n.Parameters["options"]))
		maps.DeleteFunc(options, func(_ string, value any) bool { return holdsExpressionMarker(value) })
		_, err := codingAgentLimits(options)
		return err
	}
}

func codingAgentCommands(text string) []string {
	var commands []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			commands = append(commands, line)
		}
	}
	return commands
}

// CodingAgentIssues names each Coding Agent node of a document that a caller
// with less than the tenant's whole authority brings. The node starts a program
// on the operator's machine, which no embed session's or scoped key's grant
// says anything about, and a run carries no caller to ask later.
func CodingAgentIssues(document workflow.Document, caller string) []string {
	var issues []string
	for _, n := range document.Nodes {
		if n.Type == CodingAgentNodeType {
			issues = append(issues, fmt.Sprintf(
				"node %s is a Coding Agent node, which starts a program on the server's machine, and %s cannot use one", embedNodeLabel(n), caller))
		}
	}
	return issues
}

// CodingAgentExecutor runs the Coding Agent node on the deployment's runner.
type CodingAgentExecutor struct {
	runner codingagent.Runner
	policy safehttp.Policy
	// agent is the AI Agent node's executor: what is connected to this node is
	// resolved and run by the code that does it for that one, under the same
	// rules.
	agent *AgentExecutor
}

// NewCodingAgentExecutor binds the node to a runner, or to none, which refuses
// every run saying so.
func NewCodingAgentExecutor(runner codingagent.Runner, policy safehttp.Policy, agent *AgentExecutor) *CodingAgentExecutor {
	if agent == nil {
		agent = NewAgentExecutor(nil, policy, nil)
	}
	return &CodingAgentExecutor{runner: runner, policy: policy, agent: agent}
}

// WithCodingAgents hands the Coding Agent node the runner the operator switched
// on. Without it the node refuses every run.
func WithCodingAgents(runner codingagent.Runner) ExecutorOption {
	return func(settings *executorSettings) { settings.codingAgents = runner }
}

// Execute implements engine.Executor.
func (executor *CodingAgentExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if executor.runner == nil {
		return nil, fmt.Errorf("node %q: %s", ir.Name, CodingAgentOff)
	}
	attached, err := executor.attached(ctx, ir, input, request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	index := -1
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		index++
		fail := func(err error) ([]workflow.Item, error) {
			return nil, fmt.Errorf("node %q: %s", ir.Name, request.Scrub(err.Error()))
		}
		asked, err := executor.request(ctx, resolved, request)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if err := attached.shape(ctx, &asked, request, expressionContext(item, input, request, index)); err != nil {
			return fail(err)
		}
		ctx, err := enterFolder(ctx, &asked)
		if err != nil {
			return fail(err)
		}
		memory, err := executor.remember(ctx, ir, input, request, item, index, attached.memory, &asked)
		if err != nil {
			return fail(err)
		}
		asked.Skills = attached.skills
		sessions := attached.tools.sessions()
		defer sessions.close(ctx)
		if err := attached.offer(ctx, &asked, ir, request, item, input, index, sessions); err != nil {
			return fail(err)
		}
		// What the node adds is checked where the parameters were.
		if err := asked.Check(); err != nil {
			return fail(err)
		}
		asked.RunKey = fmt.Sprintf("%s/%s/%d/%d", request.Execution.ID, ir.ID, request.RunIndex, request.ItemOffset+index)
		console := newAgentConsole(ir, request)
		result, err := executor.runner.Run(ctx, asked, console.line)
		console.flush()
		if err != nil {
			return fail(err)
		}
		// A run that is a kept one of an earlier try may have been remembered by
		// that try.
		if memory != nil && !(result.Replayed && asked.Conversation.Holds(asked.Prompt, result.Text)) {
			if err := ai.AppendMemory(ctx, memory.memory, memory.session, memory.policy,
				ai.Message{Role: ai.RoleUser, Content: asked.Prompt}, ai.Message{Role: ai.RoleAssistant, Content: result.Text}); err != nil {
				return fail(err)
			}
		}
		answer, err := codingAgentItem(asked.Agent, result)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
	})
}

// codingAgentAttached is what the node's other ports hold, read once for all of
// its items.
type codingAgentAttached struct {
	memory map[string]any
	tools  *connectedTools
	calls  *ai.CallRecorder
	skills []codingagent.Skill
	parser answerShape
}

func (executor *CodingAgentExecutor) attached(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (*codingAgentAttached, error) {
	found := &codingAgentAttached{calls: ai.NewCallRecorder(request.Scrub)}
	var err error
	if found.memory, _, err = soleDescriptor(input["memory"], "memory"); err != nil {
		return nil, err
	}
	if found.skills, err = agentSkills(input["skills"]); err != nil {
		return nil, err
	}
	if found.parser, err = parserSlot(input["outputParser"], ir.Name); err != nil {
		return nil, err
	}
	if found.tools, err = executor.agent.connectTools(ctx, ir, input["tools"], request, executor.agent.toolFrom); err != nil {
		return nil, err
	}
	return found, nil
}

// shape asks for the answer the connected parser describes, or without one the
// node's own option.
func (found *codingAgentAttached) shape(ctx context.Context, asked *codingagent.Request, request engine.Request, scope expression.Context) error {
	shape, err := found.parser.forItem(ctx, request, scope)
	if err != nil {
		return err
	}
	if !shape.present {
		if len(asked.OutputSchema) > 0 {
			asked.OutputRetries = ai.DefaultOutputMaxRetries
		}
		return nil
	}
	encoded, err := json.Marshal(shape.schema)
	if err != nil {
		return err
	}
	asked.OutputSchema, asked.OutputRetries = encoded, min(max(shape.retries, 0), 10)
	return nil
}

// offer gives the run the connected tools. The agent's process is told what they
// are called and take; each call comes back here, to the tool the AI Agent node
// would run, so a credential, an outbound address or another workflow is held to
// the same rules and never leaves the server.
func (found *codingAgentAttached) offer(ctx context.Context, asked *codingagent.Request, ir workflow.IRNode, request engine.Request, item workflow.Item, input workflow.NodeInput, index int, sessions *mcpSessions) error {
	tools, sources, err := found.tools.forItem(ctx, item, input, index, sessions)
	if err != nil {
		return err
	}
	nameSources(found.calls, sources)
	bound := map[string]ai.Tool{}
	for _, tool := range tools {
		definition := tool.Definition()
		schema, _ := json.Marshal(definition.Parameters)
		if definition.Parameters == nil {
			schema = nil
		}
		bound[definition.Name] = tool
		asked.Tools = append(asked.Tools, codingagent.Tool{Name: definition.Name, Description: definition.Description, Schema: schema})
	}
	found.calls.BeginItem(index)
	// One at a time, as the AI Agent makes them.
	var turn sync.Mutex
	made := 0
	asked.CallTool = func(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
		tool, known := bound[name]
		if !known {
			return "", fmt.Errorf("there is no tool %q", name)
		}
		turn.Lock()
		defer turn.Unlock()
		made++
		output, err := ai.InvokeTool(ctx, found.calls, made, tool, arguments, func(event ai.Event) {
			request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: string(event.Kind), Detail: eventDetail(event)})
		})
		if err != nil {
			return "", errors.New(request.Scrub(err.Error()))
		}
		return output, nil
	}
	return nil
}

// remember loads the conversation the connected memory holds for this item. It
// answers nil when there is none to keep, as the AI Agent does on a server with
// no store for Simple Memory.
func (executor *CodingAgentExecutor) remember(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, item workflow.Item, index int, descriptor map[string]any, asked *codingagent.Request) (*memoryBinding, error) {
	if descriptor == nil {
		return nil, nil
	}
	sources := memorySources{builtin: executor.agent.memory, sqlGuard: executor.agent.sqlGuard, policy: executor.policy}
	binding, bound, err := sources.bind(ir.Name, descriptor, item, input, request, index)
	if err != nil || !bound {
		return nil, err
	}
	history, err := ai.LoadMemory(ctx, binding.memory, binding.session, binding.policy)
	if err != nil {
		return nil, fmt.Errorf("load memory: %w", err)
	}
	talk := &codingagent.Conversation{Key: codingagent.ConversationKey(binding.session.WorkflowID, binding.session.SessionID)}
	for _, message := range history {
		turn := codingagent.Turn{Role: codingagent.TurnUser, Text: message.Content}
		switch {
		case message.Role == ai.RoleAssistant && len(message.ToolCalls) == 0:
			turn.Role = codingagent.TurnAgent
		case message.Role != ai.RoleUser:
			continue
		}
		talk.Turns = append(talk.Turns, turn)
	}
	talk.Turns = codingagent.NewestTurns(talk.Turns)
	asked.Conversation = talk
	return &binding, nil
}

// codingAgentFolders are the folders the runs a context is inside of hold.
type codingAgentFolders struct{}

// enterFolder notes the folder a run is about to hold, and refuses one that a
// run waiting for this one holds: a tool that starts a workflow with a Coding
// Agent in the same folder would wait for its caller, which waits for it.
func enterFolder(ctx context.Context, asked *codingagent.Request) (context.Context, error) {
	held, _ := ctx.Value(codingAgentFolders{}).([]string)
	top, _, _ := strings.Cut(asked.Folder, "/")
	if slices.Contains(held, top) {
		return nil, fmt.Errorf("the folder %q is held by the Coding Agent that called this workflow as a tool; give this one a folder of its own", top)
	}
	asked.Nested = len(held) > 0
	return context.WithValue(ctx, codingAgentFolders{}, append(slices.Clone(held), top)), nil
}

// request reads one item's resolved parameters.
func (executor *CodingAgentExecutor) request(ctx context.Context, ir workflow.IRNode, request engine.Request) (codingagent.Request, error) {
	options, _ := ir.Parameters["options"].(map[string]any)
	asked := codingagent.Request{
		Tenant:       request.Execution.TenantID,
		Agent:        codingagent.Agent(textValue(ir.Parameters["agent"], string(codingagent.ClaudeCode))),
		Model:        strings.TrimSpace(textValue(ir.Parameters["model"], "")),
		Prompt:       textValue(ir.Parameters["prompt"], ""),
		Instructions: textValue(options["instructions"], ""),
		Folder:       strings.TrimSpace(textValue(ir.Parameters["folder"], "")),
		Permission:   codingagent.Permission(textValue(ir.Parameters["permission"], string(codingagent.PermissionReadOnly))),
		SessionID:    strings.TrimSpace(textValue(ir.Parameters["sessionId"], "")),
	}
	var err error
	if asked.Limits, err = codingAgentLimits(options); err != nil {
		return asked, err
	}
	if asked.Permission == codingagent.PermissionCommands {
		asked.Commands = codingAgentCommands(textValue(ir.Parameters["commands"], ""))
	}
	if address := strings.TrimSpace(textValue(options["repositoryUrl"], "")); address != "" {
		asked.Repository = &codingagent.Repository{URL: address, Branch: strings.TrimSpace(textValue(options["branch"], ""))}
	}
	switch schema := options["outputSchema"].(type) {
	case nil:
	case string:
		asked.OutputSchema = json.RawMessage(strings.TrimSpace(schema))
	default:
		encoded, err := json.Marshal(schema)
		if err != nil {
			return asked, fmt.Errorf("the output schema could not be read: %w", err)
		}
		asked.OutputSchema = encoded
	}
	if len(asked.OutputSchema) == 0 {
		asked.OutputSchema = nil
	}

	switch how := textValue(ir.Parameters["authentication"], codingAgentAPIKey); how {
	case codingAgentAPIKey:
	case codingAgentSubscription:
		// The server's own sign-in: no credential is read, or sent anywhere.
		kind := codingagent.ProviderClaude
		if asked.Agent == codingagent.OpenCode {
			switch choice := textValue(ir.Parameters["subscription"], codingAgentChatGPT); choice {
			case codingAgentChatGPT:
				kind = codingagent.ProviderChatGPT
			case codingAgentCopilot:
				kind = codingagent.ProviderCopilot
			default:
				return asked, fmt.Errorf("the subscription %q is not one this node knows", choice)
			}
		}
		asked.Provider = codingagent.Provider{Kind: kind}
		return asked, asked.Check()
	default:
		return asked, fmt.Errorf("%q is not a way to sign in that this node knows", how)
	}

	choice := codingAgentAnthropic
	if asked.Agent == codingagent.OpenCode {
		choice = textValue(ir.Parameters["provider"], codingAgentAnthropic)
	}
	provider, known := codingAgentProviders[choice]
	if !known {
		return asked, fmt.Errorf("the model provider %q is not one this node knows", choice)
	}
	credentialID := strings.TrimSpace(ir.Credentials[provider.credential])
	if credentialID == "" {
		return asked, fmt.Errorf("choose an API key credential (%s) for the agent to use", provider.credential)
	}
	if request.Credentials == nil {
		return asked, errors.New("credentials are not available in this runtime")
	}
	credential, err := request.Credentials.ResolveCredential(ctx, credentialID)
	if err != nil {
		return asked, err
	}
	if err := credential.CheckType(provider.credential); err != nil {
		return asked, err
	}
	asked.Provider = codingagent.Provider{Kind: provider.kind, BaseURL: provider.baseURL, APIKey: codingagent.Secret(credential.Fields["apiKey"])}
	if field, carries := credentialBaseURLFields[provider.credential]; carries {
		if own := strings.TrimRight(strings.TrimSpace(credential.Fields[field]), "/"); own != "" && own != provider.baseURL {
			asked.Provider.BaseURL = own
			if provider.kind == codingagent.ProviderOpenAI {
				asked.Provider.Kind = codingagent.ProviderOpenAICompatible
			}
		}
	}
	// The proxy that signs the calls sends them nowhere else, so the scope and
	// the policy are asked once, here, where the credential is.
	target, err := url.Parse(asked.Provider.BaseURL)
	if err != nil || target.Hostname() == "" {
		return asked, errors.New("the credential's base URL is not a valid address")
	}
	if !credential.AllowsHost(target.Hostname()) {
		return asked, fmt.Errorf("credential %q may not be sent to %s", credential.Name, target.Hostname())
	}
	if err := executor.policy.CheckURL(target); err != nil {
		return asked, err
	}
	return asked, asked.Check()
}

// The limits of a node that names none, which its fields show.
const (
	codingAgentTurns   = 20
	codingAgentBudget  = 1
	codingAgentSeconds = 600
)

// codingAgentLimits reads the limits. One that cannot be read is refused: taken
// as absent, it would let the run spend up to the server's own ceiling.
func codingAgentLimits(options map[string]any) (codingagent.Limits, error) {
	read := func(key, label string, absent, most float64) (float64, error) {
		value := options[key]
		if text, isText := value.(string); isText {
			if text = strings.TrimSpace(text); text == "" {
				return absent, nil
			}
			value = json.Number(text)
		}
		if value == nil {
			return absent, nil
		}
		if number := numberValue(value); number > 0 {
			return min(number, most), nil
		}
		return 0, fmt.Errorf("%s must be a number above zero, and is %.40q", label, fmt.Sprint(options[key]))
	}
	turns, err := read("maxTurns", "the maximum turns", codingAgentTurns, 1e6)
	if err != nil {
		return codingagent.Limits{}, err
	}
	budget, err := read("maxBudgetUsd", "the maximum cost", codingAgentBudget, 1e6)
	if err != nil {
		return codingagent.Limits{}, err
	}
	seconds, err := read("runTimeoutSeconds", "the time limit", codingAgentSeconds, 1e6)
	if err != nil {
		return codingagent.Limits{}, err
	}
	return codingagent.Limits{MaxTurns: int(math.Ceil(turns)), MaxBudgetUSD: budget, Timeout: time.Duration(seconds * float64(time.Second))}, nil
}

func codingAgentItem(agent codingagent.Agent, result codingagent.Result) (map[string]any, error) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var answer map[string]any
	if err := json.Unmarshal(encoded, &answer); err != nil {
		return nil, err
	}
	delete(answer, "replayed")
	answer["agent"] = string(agent)
	return answer, nil
}

// agentConsole shows what the agent does as console lines of the node's run,
// live and in its history. Lines go out in groups, since a run of an hour is
// thousands and each event is stored.
type agentConsole struct {
	node    workflow.IRNode
	request engine.Request

	mu        sync.Mutex
	pending   []engine.ConsoleLine
	bytes     int
	truncated bool
	sentAt    time.Time
}

const (
	agentConsoleEvery = time.Second
	agentConsoleBytes = 64 << 10
)

func newAgentConsole(ir workflow.IRNode, request engine.Request) *agentConsole {
	return &agentConsole{node: ir, request: request}
}

func (console *agentConsole) line(text string) {
	console.mu.Lock()
	defer console.mu.Unlock()
	text = console.request.Scrub(text)
	if console.bytes += len(text); console.bytes > agentConsoleBytes {
		if console.truncated {
			return
		}
		console.truncated = true
	} else {
		console.pending = append(console.pending, engine.ConsoleLine{Level: "log", Text: text, At: time.Now().UTC()})
	}
	if time.Since(console.sentAt) >= agentConsoleEvery || console.truncated {
		console.send()
	}
}

func (console *agentConsole) flush() {
	console.mu.Lock()
	defer console.mu.Unlock()
	if len(console.pending) > 0 {
		console.send()
	}
}

func (console *agentConsole) send() {
	encoded, err := json.Marshal(engine.ConsoleDetail{Lines: console.pending, Truncated: console.truncated})
	console.pending, console.sentAt = nil, time.Now()
	if err != nil {
		return
	}
	console.request.Events.Emit(engine.NodeEvent{NodeID: console.node.ID, Name: engine.ConsoleEventName, Detail: encoded})
}
