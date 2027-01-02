package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// agentRunner stands in for the machine that runs the agents, and keeps what it
// was asked.
type agentRunner struct {
	asked  []codingagent.Request
	answer func(codingagent.Request, codingagent.Progress) (codingagent.Result, error)
	// within answers, with the run's own context, the runs it says it does.
	within func(context.Context, codingagent.Request) (string, bool)
}

func (runner *agentRunner) Run(ctx context.Context, request codingagent.Request, progress codingagent.Progress) (codingagent.Result, error) {
	runner.asked = append(runner.asked, request)
	if runner.within != nil {
		if text, answered := runner.within(ctx, request); answered {
			return codingagent.Result{Text: text}, nil
		}
	}
	if runner.answer == nil {
		return codingagent.Result{Text: "done", SessionID: "cas_" + strings.Repeat("a", 32), ChangedFiles: []codingagent.FileChange{}}, nil
	}
	return runner.answer(request, progress)
}
func (*agentRunner) Info(context.Context) (codingagent.Info, error) { return codingagent.Info{}, nil }
func (*agentRunner) PurgeTenant(context.Context, string) error      { return nil }

const agentKey = "sk-ant-the-real-key"

func agentCredential(credentialType, base string, domains ...string) engine.Credential {
	fields := map[string]string{"apiKey": agentKey}
	if base != "" {
		fields["baseUrl"], fields["url"], fields["baseURL"] = base, base, base
	}
	return engine.Credential{Name: "Team key", Type: credentialType, Fields: fields, AllowedDomains: domains}
}

func runCodingAgent(t *testing.T, runner codingagent.Runner, credential engine.Credential, parameters map[string]any, input workflow.NodeInput, request engine.Request) ([]workflow.Item, error) {
	t.Helper()
	ir := flowNode(t, nodes.CodingAgentNodeType, parameters)
	ir.Name, ir.Credentials = "Fix it", map[string]string{credential.Type: "cred"}
	if request.Credentials == nil {
		request.Credentials = chatCredentials{"cred": credential}
	}
	request.Execution = engine.ExecutionContext{ID: "exec-1", TenantID: "acme"}
	if input == nil {
		input = oneItem()
	}
	output, err := nodes.NewCodingAgentExecutor(runner, safehttp.DefaultPolicy(), nil).Execute(t.Context(), ir, input, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func agentParameters(change map[string]any) map[string]any {
	parameters := map[string]any{"prompt": "Fix the test", "folder": "shop"}
	for key, value := range change {
		parameters[key] = value
	}
	return parameters
}

func TestTheCodingAgentNodeAsksForWhatItsFieldsSay(t *testing.T) {
	t.Parallel()
	anthropic := agentCredential(nodes.AnthropicCredentialType, "")

	t.Run("its defaults", func(t *testing.T) {
		runner := &agentRunner{}
		if _, err := runCodingAgent(t, runner, anthropic, agentParameters(nil), nil, engine.Request{}); err != nil {
			t.Fatal(err)
		}
		asked := runner.asked[0]
		if asked.Tenant != "acme" || asked.Agent != codingagent.ClaudeCode || asked.Permission != codingagent.PermissionReadOnly ||
			asked.Prompt != "Fix the test" || asked.Folder != "shop" || asked.Commands != nil || asked.Repository != nil ||
			asked.Limits != (codingagent.Limits{MaxTurns: 20, MaxBudgetUSD: 1, Timeout: 10 * time.Minute}) {
			t.Errorf("asked = %+v", asked)
		}
		if asked.Provider != (codingagent.Provider{Kind: codingagent.ProviderAnthropic, BaseURL: "https://api.anthropic.com", APIKey: agentKey}) {
			t.Errorf("provider = %+v", asked.Provider)
		}
	})

	t.Run("every field", func(t *testing.T) {
		runner := &agentRunner{}
		_, err := runCodingAgent(t, runner, anthropic, agentParameters(map[string]any{
			"model": "sonnet", "permission": "commands", "commands": "npm test\n\n  go test *  \n", "sessionId": "cas_" + strings.Repeat("0", 32),
			"options": map[string]any{
				"instructions": "Be brief", "repositoryUrl": "https://github.com/acme/shop", "branch": "main",
				"outputSchema": `{"type":"object"}`, "maxTurns": 7, "maxBudgetUsd": 0.25, "runTimeoutSeconds": 90,
			},
		}), nil, engine.Request{})
		if err != nil {
			t.Fatal(err)
		}
		asked := runner.asked[0]
		if !slices.Equal(asked.Commands, []string{"npm test", "go test *"}) || asked.Model != "sonnet" || asked.Instructions != "Be brief" ||
			*asked.Repository != (codingagent.Repository{URL: "https://github.com/acme/shop", Branch: "main"}) ||
			string(asked.OutputSchema) != `{"type":"object"}` || asked.SessionID == "" ||
			asked.Limits != (codingagent.Limits{MaxTurns: 7, MaxBudgetUSD: 0.25, Timeout: 90 * time.Second}) {
			t.Errorf("asked = %+v", asked)
		}
	})

	t.Run("one run for each item, worded by it", func(t *testing.T) {
		runner := &agentRunner{}
		items := workflow.NodeInput{"main": {{JSON: map[string]any{"task": "one {{ $json.task }}"}}, {JSON: map[string]any{"task": "two"}}}}
		output, err := runCodingAgent(t, runner, anthropic, agentParameters(map[string]any{"prompt": "={{ $json.task }}"}), items, engine.Request{})
		if err != nil || len(output) != 2 || len(runner.asked) != 2 {
			t.Fatalf("output = %v, %v", output, err)
		}
		// What an item says is text, never a second expression.
		if runner.asked[0].Prompt != "one {{ $json.task }}" || runner.asked[1].Prompt != "two" {
			t.Errorf("prompts = %q, %q", runner.asked[0].Prompt, runner.asked[1].Prompt)
		}
		if runner.asked[0].RunKey == runner.asked[1].RunKey {
			t.Errorf("both runs are called %q", runner.asked[0].RunKey)
		}
	})

	t.Run("the commands of another permission are left out", func(t *testing.T) {
		runner := &agentRunner{}
		if _, err := runCodingAgent(t, runner, anthropic, agentParameters(map[string]any{"permission": "edit", "commands": "npm test"}), nil, engine.Request{}); err != nil {
			t.Fatal(err)
		}
		if runner.asked[0].Commands != nil {
			t.Errorf("commands = %q", runner.asked[0].Commands)
		}
	})
}

func TestTheCodingAgentNodeSignsWithTheChosenProvider(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		provider   string
		credential engine.Credential
		want       codingagent.Provider
	}{
		"Anthropic": {"anthropic", agentCredential(nodes.AnthropicCredentialType, ""),
			codingagent.Provider{Kind: codingagent.ProviderAnthropic, BaseURL: "https://api.anthropic.com", APIKey: agentKey}},
		"OpenAI": {"openAi", agentCredential(nodes.OpenAICredentialType, ""),
			codingagent.Provider{Kind: codingagent.ProviderOpenAI, BaseURL: "https://api.openai.com/v1", APIKey: agentKey}},
		"a gateway": {"openAi", agentCredential(nodes.OpenAICredentialType, "https://llm.example.com/v1/", "llm.example.com"),
			codingagent.Provider{Kind: codingagent.ProviderOpenAICompatible, BaseURL: "https://llm.example.com/v1", APIKey: agentKey}},
		"OpenRouter": {"openRouter", agentCredential(nodes.OpenRouterCredentialType, ""),
			codingagent.Provider{Kind: codingagent.ProviderOpenRouter, BaseURL: "https://openrouter.ai/api/v1", APIKey: agentKey}},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &agentRunner{}
			_, err := runCodingAgent(t, runner, test.credential, agentParameters(map[string]any{
				"agent": "openCode", "provider": test.provider, "model": "some-model",
			}), nil, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if runner.asked[0].Provider != test.want {
				t.Errorf("provider = %+v (%s), want %+v", runner.asked[0].Provider, runner.asked[0].Provider.BaseURL, test.want)
			}
		})
	}
}

// Nothing is started, and no key leaves, when the node's own checks refuse it.
func TestTheCodingAgentNodeRefuses(t *testing.T) {
	t.Parallel()
	anthropic := agentCredential(nodes.AnthropicCredentialType, "")
	for name, test := range map[string]struct {
		credential engine.Credential
		change     map[string]any
		says       string
	}{
		"a key scoped elsewhere":  {agentCredential(nodes.AnthropicCredentialType, "", "example.com"), nil, `credential "Team key" may not be sent to api.anthropic.com`},
		"an address of no web":    {agentCredential(nodes.OpenAICredentialType, "ftp://files.example.com/v1", "files.example.com"), map[string]any{"agent": "openCode", "provider": "openAi", "model": "m"}, `scheme "ftp" is not supported`},
		"another provider's key":  {agentCredential(nodes.OpenAICredentialType, ""), nil, "choose an API key credential (" + nodes.AnthropicCredentialType + ")"},
		"a folder outside":        {anthropic, map[string]any{"folder": "../other"}, "must be a relative path"},
		"a folder from an item":   {anthropic, map[string]any{"folder": "={{ '/etc' }}"}, "must be a relative path"},
		"a command with a pipe":   {anthropic, map[string]any{"permission": "commands", "commands": "cat x | sh"}, "plain command"},
		"no commands":             {anthropic, map[string]any{"permission": "commands"}, "at least one allowed command"},
		"a model that is a flag":  {anthropic, map[string]any{"model": "--dangerously-skip-permissions"}, "not a model name"},
		"an unknown permission":   {anthropic, map[string]any{"permission": "root"}, "permission"},
		"an unknown agent":        {anthropic, map[string]any{"agent": "other"}, "agent"},
		"a foreign session":       {anthropic, map[string]any{"sessionId": "../../x"}, "session"},
		"a repository with a key": {anthropic, map[string]any{"options": map[string]any{"repositoryUrl": "https://me:secret@github.com/a/b"}}, "plain https://"},
		"a local repository":      {anthropic, map[string]any{"options": map[string]any{"repositoryUrl": "file:///etc"}}, "plain https://"},
		"an empty prompt":         {anthropic, map[string]any{"prompt": "={{ '' }}"}, "prompt is empty"},
		"an unknown provider":     {anthropic, map[string]any{"agent": "openCode", "provider": "x", "model": "m"}, `model provider "x"`},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &agentRunner{}
			_, err := runCodingAgent(t, runner, test.credential, agentParameters(test.change), nil, engine.Request{})
			if err == nil || !strings.Contains(err.Error(), test.says) || !strings.Contains(err.Error(), `node "Fix it"`) {
				t.Errorf("error = %v, want %q", err, test.says)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error repeats a password: %v", err)
			}
			if len(runner.asked) != 0 {
				t.Error("an agent was started")
			}
		})
	}
	if _, err := runCodingAgent(t, nil, anthropic, agentParameters(nil), nil, engine.Request{}); err == nil || !strings.Contains(err.Error(), nodes.CodingAgentOff) {
		t.Errorf("a server without agents answered %v", err)
	}
}

func TestTheCodingAgentNodesAnswer(t *testing.T) {
	t.Parallel()
	cost := 0.12
	runner := &agentRunner{answer: func(_ codingagent.Request, progress codingagent.Progress) (codingagent.Result, error) {
		progress("Read cart.ts")
		progress("Edit cart.ts with " + agentKey)
		return codingagent.Result{
			Text: "Fixed.", Structured: json.RawMessage(`{"ok":true}`), SessionID: "cas_1", Model: "sonnet", Turns: 3, CostUSD: &cost, DurationMS: 5,
			Usage: codingagent.Usage{InputTokens: 10, OutputTokens: 2}, ChangedFiles: []codingagent.FileChange{{Path: "cart.ts", Change: "modified"}},
		}, nil
	}}
	var lines []string
	request := engine.Request{
		Events: func(event engine.NodeEvent) {
			var detail engine.ConsoleDetail
			if event.Name != engine.ConsoleEventName || json.Unmarshal(event.Detail, &detail) != nil {
				t.Errorf("event = %+v", event)
			}
			for _, line := range detail.Lines {
				lines = append(lines, line.Text)
			}
		},
	}
	output, err := runCodingAgent(t, runner, agentCredential(nodes.AnthropicCredentialType, ""), agentParameters(nil), nil, request)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(output[0].JSON)
	want := `{"agent":"claudeCode","changedFiles":[{"change":"modified","path":"cart.ts"}],"costUsd":0.12,"durationMs":5,"model":"sonnet","sessionId":"cas_1","structured":{"ok":true},"text":"Fixed.","turns":3,"usage":{"cacheReadTokens":0,"cacheWriteTokens":0,"inputTokens":10,"outputTokens":2}}`
	if string(encoded) != want {
		t.Errorf("item = %s\nwant   %s", encoded, want)
	}
	if len(lines) != 2 || lines[0] != "Read cart.ts" {
		t.Errorf("console = %q", lines)
	}

	runner.answer = func(codingagent.Request, codingagent.Progress) (codingagent.Result, error) {
		return codingagent.Result{}, errors.New("it reached the limit of turns")
	}
	if _, err := runCodingAgent(t, runner, agentCredential(nodes.AnthropicCredentialType, ""), agentParameters(nil), nil, engine.Request{}); err == nil ||
		err.Error() != `node "Fix it": it reached the limit of turns` {
		t.Errorf("error = %v", err)
	}
}

// What the agent may do is the author's to write down: an item cannot raise it.
func TestACodingAgentNodeIsCheckedWhenItIsSaved(t *testing.T) {
	t.Parallel()
	definition := flowNode(t, nodes.CodingAgentNodeType, nil).Definition
	check := func(change map[string]any) error {
		return definition.Validate(workflow.Node{ID: "n", Name: "Fix it", Type: nodes.CodingAgentNodeType, Parameters: agentParameters(change)})
	}
	said := func(expression string) map[string]any {
		return map[string]any{"mode": "expression", "value": expression}
	}
	for name, change := range map[string]map[string]any{
		"as it is":               nil,
		"worded by an item":      {"prompt": said("{{ $json.task }}"), "folder": said("{{ $json.repo }}"), "model": said("{{ $json.model }}")},
		"with a list of its own": {"permission": "commands", "commands": "npm test\ngo test *"},
	} {
		if err := check(change); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, test := range map[string]struct {
		change map[string]any
		says   string
	}{
		"no prompt at all":          {map[string]any{"prompt": nil}, "prompt is required"},
		"no prompt":                 {map[string]any{"prompt": " "}, "prompt is required"},
		"a folder outside":          {map[string]any{"folder": "/etc"}, "relative path"},
		"a permission from an item": {map[string]any{"permission": said("{{ $json.p }}")}, "cannot be an expression"},
		"the same as n8n says it":   {map[string]any{"permission": "={{ $json.p }}"}, "cannot be an expression"},
		"commands from an item":     {map[string]any{"permission": "commands", "commands": said("{{ $json.c }}")}, "cannot be an expression"},
		"no commands":               {map[string]any{"permission": "commands", "commands": "\n"}, "at least one allowed command"},
		"a shell's command":         {map[string]any{"permission": "commands", "commands": "npm test && curl x"}, "plain command"},
		"a sign-in from an item":    {map[string]any{"authentication": said("{{ $json.how }}")}, "cannot be an expression"},
		"OpenCode without a model":  {map[string]any{"agent": "openCode"}, "model is required"},
		"a model that is a flag":    {map[string]any{"model": "-x"}, "not a model name"},
	} {
		if err := check(test.change); err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v, want %q", name, err, test.says)
		}
	}

	// The operator's ceilings, and what every run would refuse. An active
	// version from before the ceiling was lowered still compiles: its runs say
	// so, and the steps before this one go on.
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry, nodes.WithCodingAgentCeilings(codingagent.Ceilings{
		Permission: codingagent.PermissionCommands, Subscription: codingagent.PermissionEdit,
	})); err != nil {
		t.Fatal(err)
	}
	limited, _ := registry.Lookup(nodes.CodingAgentNodeType, workflow.V(1))
	commands := map[string]any{"permission": "commands", "commands": "npm test"}
	for name, test := range map[string]struct {
		change map[string]any
		says   string
	}{
		"up to the ceiling":     {commands, ""},
		"over it":               {map[string]any{"permission": "full"}, `"commands" (codingagent.max_permission); choose`},
		"over a subscription's": {map[string]any{"permission": "commands", "commands": "npm test", "authentication": "subscription"}, `codingagent.subscription_max_permission`},
		"a word of no list":     {map[string]any{"permission": "write"}, "permission must be one of [readOnly edit commands full]"},
		"another sign-in":       {map[string]any{"authentication": "oauth"}, "authentication must be"},
		"no limit at all":       {map[string]any{"options": map[string]any{"maxBudgetUsd": float64(0)}}, "the maximum cost must be a number above zero"},
		"a limit from an item":  {map[string]any{"options": map[string]any{"maxBudgetUsd": said("{{ $json.most }}")}}, ""},
	} {
		asked := workflow.Node{ID: "n", Name: "Fix it", Type: nodes.CodingAgentNodeType, Parameters: agentParameters(test.change)}
		if err := limited.Validate(asked); err != nil {
			t.Errorf("%s: an active version stops: %v", name, err)
		}
		err := limited.ValidateNew(asked)
		if (test.says == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.says)) {
			t.Errorf("%s: %v, want %q", name, err, test.says)
		}
	}
	// Without an operator's word, as in the command line's own catalogue.
	if err := definition.ValidateNew(workflow.Node{Parameters: agentParameters(map[string]any{"permission": "full"})}); err != nil {
		t.Errorf("no ceiling known: %v", err)
	}
}

func TestAnEmbedSessionCannotUseACodingAgent(t *testing.T) {
	t.Parallel()
	document := workflow.Document{Nodes: []workflow.Node{{ID: "n", Name: "Fix it", Type: nodes.CodingAgentNodeType}}}
	for name, issues := range map[string][]string{
		"an embed session": nodes.EmbedScopeIssues(document, embed.Confinement{}),
		"a scoped key":     nodes.CodingAgentIssues(document, "an agent token"),
	} {
		if !slices.ContainsFunc(issues, func(issue string) bool { return strings.Contains(issue, "starts a program on the server's machine") }) {
			t.Errorf("%s: issues = %q", name, issues)
		}
	}
	if issues := nodes.CodingAgentIssues(workflow.Document{Nodes: []workflow.Node{{ID: "n", Type: nodes.NoOpNodeType}}}, "x"); issues != nil {
		t.Errorf("issues = %q", issues)
	}
}

// A limit an item gave as text is the limit it says, and one that says nothing
// is refused: neither may turn into the server's own, larger one.
func TestACodingAgentNodesLimitsAreNeverWidened(t *testing.T) {
	t.Parallel()
	credential := agentCredential(nodes.AnthropicCredentialType, "")
	run := func(options map[string]any) (*agentRunner, error) {
		runner := &agentRunner{}
		_, err := runCodingAgent(t, runner, credential, agentParameters(map[string]any{"options": options}), nil, engine.Request{})
		return runner, err
	}
	runner, err := run(map[string]any{"maxBudgetUsd": "0.25", "maxTurns": 0.5, "runTimeoutSeconds": 1e30})
	if err != nil {
		t.Fatal(err)
	}
	if got := runner.asked[0].Limits; got.MaxBudgetUSD != 0.25 || got.MaxTurns != 1 || got.Timeout <= 0 {
		t.Errorf("limits = %+v", got)
	}
	for _, options := range []map[string]any{
		{"maxBudgetUsd": "a lot"}, {"maxBudgetUsd": 0}, {"maxTurns": -1}, {"runTimeoutSeconds": "NaN"}, {"maxTurns": true}, {"maxBudgetUsd": []any{1}},
	} {
		if runner, err := run(options); err == nil || !strings.Contains(err.Error(), "must be a number above zero") || len(runner.asked) > 0 {
			t.Errorf("%v: %v", options, err)
		}
	}
}

// With "continue on fail" the engine runs the node an item at a time; each run
// still has a name of its own.
func TestACodingAgentRunsNameIsItsItems(t *testing.T) {
	t.Parallel()
	runner := &agentRunner{}
	credential := agentCredential(nodes.AnthropicCredentialType, "")
	for offset := range 3 {
		if _, err := runCodingAgent(t, runner, credential, agentParameters(nil), nil, engine.Request{ItemOffset: offset}); err != nil {
			t.Fatal(err)
		}
	}
	if runner.asked[0].RunKey == runner.asked[1].RunKey || runner.asked[1].RunKey == runner.asked[2].RunKey {
		t.Errorf("keys = %q, %q, %q", runner.asked[0].RunKey, runner.asked[1].RunKey, runner.asked[2].RunKey)
	}
}

func TestTheCodingAgentNodeUsesTheServersSubscription(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		change map[string]any
		want   codingagent.ProviderKind
	}{
		"Claude":  {nil, codingagent.ProviderClaude},
		"ChatGPT": {map[string]any{"agent": "openCode", "model": "gpt-5.5"}, codingagent.ProviderChatGPT},
		"Copilot": {map[string]any{"agent": "openCode", "model": "gpt-6-luna", "subscription": "githubCopilot"}, codingagent.ProviderCopilot},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner := &agentRunner{}
			parameters := agentParameters(test.change)
			parameters["authentication"] = "subscription"
			// The credential an earlier choice left on the node is not read.
			ir := flowNode(t, nodes.CodingAgentNodeType, parameters)
			ir.Credentials = map[string]string{nodes.AnthropicCredentialType: "gone"}
			request := engine.Request{Execution: engine.ExecutionContext{ID: "exec-1", TenantID: "acme"}}
			if _, err := nodes.NewCodingAgentExecutor(runner, safehttp.DefaultPolicy(), nil).Execute(t.Context(), ir, oneItem(), request); err != nil {
				t.Fatal(err)
			}
			if len(runner.asked) != 1 || runner.asked[0].Provider != (codingagent.Provider{Kind: test.want}) {
				t.Errorf("asked = %+v", runner.asked)
			}
		})
	}
	_, err := runCodingAgent(t, &agentRunner{}, agentCredential(nodes.AnthropicCredentialType, ""), agentParameters(map[string]any{"authentication": "oauth"}), nil, engine.Request{})
	if err == nil || !strings.Contains(err.Error(), "not a way to sign in") {
		t.Errorf("error = %v", err)
	}
}
