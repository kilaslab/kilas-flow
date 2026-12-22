package nodes_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// agentSite is an installation whose Coding Agents run on agentRunner: the
// engine, its store and every node are the real ones.
type agentSite struct {
	service    *engine.Service
	workflows  repository.WorkflowRepository
	executions *repository.GORMExecutionStore
	registry   *node.Registry
	tenant     repository.TenantScope
	runner     *agentRunner
	anthropic  string
	bearer     string
}

func newAgentSite(t *testing.T) *agentSite {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "site.db")}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, log); err != nil {
		t.Fatal(err)
	}
	site := &agentSite{runner: &agentRunner{}, registry: node.NewRegistry(), tenant: repository.TenantScope{ID: repository.DefaultTenantID}}
	if err := nodes.RegisterAll(site.registry); err != nil {
		t.Fatal(err)
	}
	memory, err := ai.NewBufferMemory(ai.DefaultRetention(), nil)
	if err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), memory, nil, nodes.WithCodingAgents(site.runner)); err != nil {
		t.Fatal(err)
	}
	cipher, err := credentials.NewCipher(make([]byte, credentials.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewCredentialStore(db.DB, cipher)
	credential := func(kind, field string) string {
		made, err := store.Create(t.Context(), site.tenant, credentials.Record{Name: kind, Type: kind, Fields: map[string]string{field: agentKey}})
		if err != nil {
			t.Fatal(err)
		}
		return made.ID
	}
	site.anthropic, site.bearer = credential(nodes.AnthropicCredentialType, "apiKey"), credential(nodes.BearerCredentialType, "token")
	site.workflows, site.executions = repository.NewWorkflowStore(db.DB), repository.NewExecutionStore(db.DB)
	site.service, err = engine.NewService(engine.ServiceDeps{
		Executions: site.executions, Catalog: site.registry, Runner: engine.NewRunner(executors), Credentials: store,
		WorkerID: "test", DefaultTimeout: 20 * time.Second, SubworkflowTriggerType: nodes.ExecuteWorkflowTriggerType,
	})
	if err != nil {
		t.Fatal(err)
	}
	return site
}

func (site *agentSite) codingAgent(id string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: nodes.CodingAgentNodeType, TypeVersion: workflow.V(1), Parameters: agentParameters(parameters),
		Credentials: map[string]string{nodes.AnthropicCredentialType: site.anthropic}}
}

func subNode(id, kind string, parameters map[string]any) workflow.Node {
	return workflow.Node{ID: id, Name: id, Type: kind, TypeVersion: workflow.V(1), Parameters: parameters}
}

// wire connects one node's output to another's input. A port is "node.port".
func wire(kind workflow.ConnectionKind, from, to string) workflow.Connection {
	source, sourcePort, _ := strings.Cut(from, ".")
	target, targetPort, _ := strings.Cut(to, ".")
	return workflow.Connection{ID: from + ">" + to, Kind: kind,
		Source: workflow.Endpoint{NodeID: source, Port: sourcePort}, Target: workflow.Endpoint{NodeID: target, Port: targetPort}}
}

func (site *agentSite) save(t *testing.T, document workflow.Document) string {
	t.Helper()
	document.SchemaVersion, document.Settings = workflow.CurrentSchemaVersion, map[string]any{}
	stored, err := site.workflows.SaveDraft(t.Context(), site.tenant, document)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.workflows.Activate(t.Context(), site.tenant, stored.ID, site.registry); err != nil {
		t.Fatal(err)
	}
	return stored.ID
}

// run runs a workflow to its end and answers its record and last node's items.
func (site *agentSite) run(t *testing.T, id, input string) (execution.Record, string) {
	t.Helper()
	queued, err := site.executions.QueueManualLatest(t.Context(), site.tenant, id, site.registry, "", json.RawMessage(input))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.service.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	record, err := site.service.Get(t.Context(), site.tenant, queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	return record, string(record.Output)
}

func TestACodingAgentUsesWhatIsConnectedToIt(t *testing.T) {
	t.Parallel()
	site := newAgentSite(t)
	skill := "---\nname: bird-names\ndescription: Names birds {{ $json.x }}\n---\nSay it in Latin."
	id := site.save(t, workflow.Document{Name: "Everything", Nodes: []workflow.Node{
		subNode("start", "kilasflow.manual", nil),
		site.codingAgent("coder", nil),
		subNode("memory", nodes.MemoryNodeType, map[string]any{"sessionIdType": "customKey", "sessionKey": map[string]any{"mode": "expression", "value": "{{ $json.chat }}"}}),
		subNode("Calculator", nodes.CalculatorToolNodeType, map[string]any{"toolDescription": "Works a sum out"}),
		subNode("skill", nodes.AgentSkillNodeType, map[string]any{"source": "written", "skill": skill}),
		subNode("parser", nodes.OutputParserNodeType, map[string]any{"schemaType": "jsonSchema", "jsonSchema": `{"type":"object","properties":{"sum":{"type":"number"}},"required":["sum"]}`, "maxRetries": 4}),
	}, Connections: []workflow.Connection{
		wire(workflow.ConnectionMain, "start.main", "coder.main"),
		wire(workflow.ConnectionMemory, "memory.memory", "coder.memory"),
		wire(workflow.ConnectionTool, "Calculator.tool", "coder.tools"),
		wire(workflow.ConnectionSkill, "skill.skill", "coder.skills"),
		wire(workflow.ConnectionOutputParser, "parser.parser", "coder.outputParser"),
	}})
	var sum string
	site.runner.answer = func(asked codingagent.Request, _ codingagent.Progress) (codingagent.Result, error) {
		var err error
		if sum, err = asked.CallTool(t.Context(), "Calculator", json.RawMessage(`{"expression":"6*7"}`)); err != nil {
			return codingagent.Result{}, err
		}
		return codingagent.Result{Text: `{"sum":42}`, Structured: json.RawMessage(`{"sum":42}`)}, nil
	}
	record, output := site.run(t, id, `{"chat":"a"}`)
	if record.Status != execution.StatusSucceeded || !strings.Contains(output, `"structured":{"sum":42}`) || !strings.Contains(sum, "42") {
		t.Fatalf("status = %s, output = %s, error = %s, the tool said %q", record.Status, output, record.Error, sum)
	}
	first := site.runner.asked[0]
	if len(first.Tools) != 1 || first.Tools[0].Description != "Works a sum out" || !strings.Contains(string(first.Tools[0].Schema), "expression") {
		t.Errorf("tools = %+v", first.Tools)
	}
	if len(first.Skills) != 1 || first.Skills[0].Text != skill || first.OutputRetries != 4 || !strings.Contains(string(first.OutputSchema), `"sum"`) {
		t.Errorf("asked = %+v", first)
	}
	if first.Conversation == nil || len(first.Conversation.Turns) != 0 {
		t.Errorf("conversation = %+v", first.Conversation)
	}

	site.run(t, id, `{"chat":"a"}`)
	site.run(t, id, `{"chat":"b"}`)
	second, other := site.runner.asked[1].Conversation, site.runner.asked[2].Conversation
	if second.Key != first.Conversation.Key || len(second.Turns) != 2 || second.Turns[0] != (codingagent.Turn{Role: "user", Text: "Fix the test"}) || second.Turns[1].Text != `{"sum":42}` {
		t.Errorf("the second run was given %+v", second)
	}
	if other.Key == second.Key || len(other.Turns) != 0 {
		t.Errorf("another key was given %+v", other)
	}
}

func TestAMemoryIsNotWrittenByARunThatFailed(t *testing.T) {
	t.Parallel()
	site := newAgentSite(t)
	id := site.save(t, workflow.Document{Name: "Memory", Nodes: []workflow.Node{
		subNode("start", "kilasflow.manual", nil), site.codingAgent("coder", nil),
		subNode("memory", nodes.MemoryNodeType, map[string]any{"sessionIdType": "customKey", "sessionKey": "one"}),
	}, Connections: []workflow.Connection{
		wire(workflow.ConnectionMain, "start.main", "coder.main"), wire(workflow.ConnectionMemory, "memory.memory", "coder.memory"),
	}})
	fail := true
	site.runner.answer = func(codingagent.Request, codingagent.Progress) (codingagent.Result, error) {
		if fail {
			return codingagent.Result{}, &codingagent.Error{Code: codingagent.CodeAgent, Message: "it broke"}
		}
		return codingagent.Result{Text: "done"}, nil
	}
	if record, _ := site.run(t, id, `{}`); record.Status != execution.StatusFailed {
		t.Errorf("status = %s", record.Status)
	}
	fail = false
	site.run(t, id, `{}`)
	if turns := site.runner.asked[1].Conversation.Turns; len(turns) != 0 {
		t.Errorf("turns = %+v", turns)
	}
}

// workflowTool is a tool that runs another workflow.
func workflowTool(name, target string) workflow.Node {
	return subNode(name, nodes.WorkflowToolNodeType, map[string]any{
		"toolDescription": "Hands a job to the coder", "workflowId": map[string]any{"__rl": true, "mode": "id", "value": target},
	})
}

func (site *agentSite) called(t *testing.T, folder string) string {
	t.Helper()
	return site.save(t, workflow.Document{Name: "Coder in " + folder, Nodes: []workflow.Node{
		subNode("start", nodes.ExecuteWorkflowTriggerType, map[string]any{"inputSource": "passthrough"}),
		site.codingAgent("inner", map[string]any{"folder": folder}),
	}, Connections: []workflow.Connection{wire(workflow.ConnectionMain, "start.main", "inner.main")}})
}

func TestAnAIAgentCallsACodingAgentThroughAWorkflowTool(t *testing.T) {
	t.Parallel()
	site := newAgentSite(t)
	target := site.called(t, "shop")
	model := newRecordingModel(t, assistantToolCalls(`{"name":"coder","arguments":"{}"}`), assistantAnswer("The coder fixed it"))
	chat := subNode("model", nodes.ChatModelNodeType, map[string]any{"model": "m", "baseUrl": model.server.URL, "stream": false})
	chat.Credentials = map[string]string{nodes.BearerCredentialType: site.bearer}
	id := site.save(t, workflow.Document{Name: "Boss", Nodes: []workflow.Node{
		subNode("start", "kilasflow.manual", nil),
		subNode("boss", nodes.AgentNodeType, map[string]any{"prompt": "Have it fixed"}),
		chat, workflowTool("coder", target),
	}, Connections: []workflow.Connection{
		wire(workflow.ConnectionMain, "start.main", "boss.main"),
		wire(workflow.ConnectionLanguageModel, "model.model", "boss.model"),
		wire(workflow.ConnectionTool, "coder.tool", "boss.tools"),
	}})
	site.runner.answer = func(codingagent.Request, codingagent.Progress) (codingagent.Result, error) {
		return codingagent.Result{Text: "Fixed cart.test.ts"}, nil
	}
	record, output := site.run(t, id, `{}`)
	if record.Status != execution.StatusSucceeded || !strings.Contains(output, "The coder fixed it") {
		t.Fatalf("status = %s, output = %s, error = %s", record.Status, output, record.Error)
	}
	if len(site.runner.asked) != 1 || site.runner.asked[0].Nested {
		t.Errorf("asked = %+v", site.runner.asked)
	}
	if last := model.requests[len(model.requests)-1]; !strings.Contains(last, "Fixed cart.test.ts") {
		t.Errorf("the AI Agent was not told what the coder said: %s", last)
	}
}

func TestACodingAgentInsideAnother(t *testing.T) {
	t.Parallel()
	for folder, want := range map[string]string{"shop": "is held by the Coding Agent that called this workflow", "docs": "written"} {
		t.Run(folder, func(t *testing.T) {
			t.Parallel()
			site := newAgentSite(t)
			id := site.save(t, workflow.Document{Name: "Outer", Nodes: []workflow.Node{
				subNode("start", "kilasflow.manual", nil), site.codingAgent("outer", map[string]any{"folder": "shop/web"}), workflowTool("helper", site.called(t, folder)),
			}, Connections: []workflow.Connection{
				wire(workflow.ConnectionMain, "start.main", "outer.main"), wire(workflow.ConnectionTool, "helper.tool", "outer.tools"),
			}})
			site.runner.answer = func(asked codingagent.Request, _ codingagent.Progress) (codingagent.Result, error) {
				return codingagent.Result{Text: "written"}, nil
			}
			site.runner.within = func(ctx context.Context, asked codingagent.Request) (string, bool) {
				if len(asked.Tools) == 0 {
					return "", false
				}
				said, err := asked.CallTool(ctx, "helper", json.RawMessage(`{}`))
				if err != nil {
					said = err.Error()
				}
				return said, true
			}
			_, output := site.run(t, id, `{}`)
			if !strings.Contains(output, want) {
				t.Errorf("output = %s", output)
			}
			if nested := len(site.runner.asked) == 2 && site.runner.asked[1].Nested; nested != (folder == "docs") {
				t.Errorf("asked = %+v", site.runner.asked)
			}
		})
	}
}
