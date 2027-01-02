package nodes_test

// FEAT-mj2nek: the Postgres and Redis Chat Memory nodes and the Chat Memory
// Manager. Redis runs against the in-process server the Redis node's tests
// use; Postgres against a live server when KILASFLOW_TEST_POSTGRES_DSN is set,
// as the customer PGVector tests do.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

var chatMemoryExecution = engine.ExecutionContext{TenantID: "tenant-a", WorkflowID: "wf-1"}

// simpleMemoryDescriptor is what Simple Memory emits for one fixed session.
func simpleMemoryDescriptor(sessionKey string) map[string]any {
	return map[string]any{
		"kind": "memory", "nodeName": "Memory",
		"parameters": map[string]any{
			"sessionIdType": "customKey", "sessionKey": sessionKey,
			"maxMessages": float64(40), "maxAgeMinutes": float64(60),
		},
	}
}

// externalMemoryDescriptor runs a Postgres or Redis Chat Memory node and
// returns the descriptor it hands the agent.
func externalMemoryDescriptor(t *testing.T, nodeType, executorID, credentialType, credentialID string, parameters map[string]any) map[string]any {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := aiRegistry(t).Lookup(nodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodeType)
	}
	ir := workflow.IRNode{
		ID: "memory", Name: "Chat Memory", Type: nodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
		Credentials: map[string]string{credentialType: credentialID},
	}
	output, err := runExecutor(t, executors, executorID, ir, workflow.NodeInput{}, engine.Request{})
	if err != nil {
		t.Fatalf("memory node error = %v", err)
	}
	descriptor, ok := output[0][0].JSON["$ai"].(map[string]any)
	if !ok {
		t.Fatalf("memory node emitted %#v, want a descriptor", output[0][0].JSON)
	}
	return descriptor
}

// runManager runs the Chat Memory Manager once against a memory descriptor.
func runManager(t *testing.T, executor *nodes.MemoryManagerExecutor, descriptor map[string]any, parameters map[string]any, credentials engine.CredentialResolver, items ...workflow.Item) ([]map[string]any, error) {
	t.Helper()
	definition, _ := aiRegistry(t).Lookup(nodes.MemoryManagerNodeType, workflow.V(1))
	ir := workflow.IRNode{
		ID: "manager", Name: "Chat Memory Manager", Type: nodes.MemoryManagerNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}
	input := workflow.NodeInput{"main": items}
	if descriptor != nil {
		input["memory"] = []workflow.Item{{JSON: map[string]any{"$ai": descriptor}}}
	}
	output, err := executor.Execute(context.Background(), ir, input,
		engine.Request{Credentials: credentials, Execution: chatMemoryExecution})
	if err != nil {
		return nil, err
	}
	documents := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		documents = append(documents, item.JSON)
	}
	return documents, nil
}

func mustRunManager(t *testing.T, executor *nodes.MemoryManagerExecutor, descriptor map[string]any, parameters map[string]any, credentials engine.CredentialResolver, items ...workflow.Item) []map[string]any {
	t.Helper()
	documents, err := runManager(t, executor, descriptor, parameters, credentials, items...)
	if err != nil {
		t.Fatalf("manager %v error = %v", parameters["mode"], err)
	}
	return documents
}

func insertMessages(insertMode string, messages ...[2]string) map[string]any {
	values := make([]any, 0, len(messages))
	for _, message := range messages {
		values = append(values, map[string]any{"type": message[0], "message": message[1]})
	}
	return map[string]any{
		"mode": "insert", "insertMode": insertMode,
		"messages": map[string]any{"messageValues": values},
	}
}

func groupedExchanges(t *testing.T, documents []map[string]any) []any {
	t.Helper()
	if len(documents) != 1 {
		t.Fatalf("manager returned %d items, want one grouped item", len(documents))
	}
	messages, ok := documents[0]["messages"].([]any)
	if !ok {
		t.Fatalf("manager returned %#v, want a messages list", documents[0])
	}
	return messages
}

func TestChatMemoryManagerEditsSimpleMemory(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewMemoryManagerExecutor(memory, sqlGuard(), localPolicy())
	descriptor := simpleMemoryDescriptor("chat-1")

	inserted := mustRunManager(t, executor, descriptor,
		insertMessages("insert", [2]string{"user", "hello"}, [2]string{"ai", "hi there"}, [2]string{"user", "bye"}), nil)
	want := []any{
		map[string]any{"human": "hello", "ai": "hi there"},
		map[string]any{"human": "bye"},
	}
	if got := groupedExchanges(t, inserted); !reflect.DeepEqual(got, want) {
		t.Fatalf("after insert = %#v, want %#v", got, want)
	}

	// The agent reads the same conversation: the manager edits what the
	// agent will load, not a copy.
	stored, err := memory.Load(context.Background(), ai.SessionKey{TenantID: "tenant-a", WorkflowID: "wf-1", SessionID: "chat-1"})
	if err != nil || len(stored) != 3 {
		t.Fatalf("stored = %#v, %v; want the three inserted messages", stored, err)
	}

	unsimplified := mustRunManager(t, executor, descriptor, map[string]any{
		"mode": "load", "simplifyOutput": false, "options": map[string]any{"groupMessages": false},
	}, nil)
	if len(unsimplified) != 3 {
		t.Fatalf("ungrouped load returned %d items, want one per message", len(unsimplified))
	}
	first := unsimplified[0]
	if first["type"] != "constructor" || !reflect.DeepEqual(first["id"], []any{"langchain_core", "messages", "HumanMessage"}) {
		t.Fatalf("first message = %#v, want LangChain's serialised HumanMessage", first)
	}
	if kwargs, _ := first["kwargs"].(map[string]any); kwargs["content"] != "hello" {
		t.Fatalf("first message kwargs = %#v", first["kwargs"])
	}

	deleted := mustRunManager(t, executor, descriptor, map[string]any{
		"mode": "delete", "deleteMode": "lastN", "lastMessagesCount": float64(1),
	}, nil)
	if got := groupedExchanges(t, deleted); !reflect.DeepEqual(got, want[:1]) {
		t.Fatalf("after deleting one = %#v, want %#v", got, want[:1])
	}

	overridden := mustRunManager(t, executor, descriptor,
		insertMessages("override", [2]string{"system", "be brief"}), nil)
	if got := groupedExchanges(t, overridden); !reflect.DeepEqual(got, []any{map[string]any{"system": "be brief"}}) {
		t.Fatalf("after override = %#v, want only the new message", got)
	}

	cleared := mustRunManager(t, executor, descriptor, map[string]any{"mode": "delete", "deleteMode": "all"}, nil)
	if got := groupedExchanges(t, cleared); len(got) != 0 {
		t.Fatalf("after delete all = %#v, want an empty conversation", got)
	}
}

// TestChatMemoryManagerRunsOncePerBatch: a manager after a trigger that
// emitted three items edits one conversation once, as n8n's node does.
func TestChatMemoryManagerRunsOncePerBatch(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewMemoryManagerExecutor(memory, sqlGuard(), localPolicy())
	items := []workflow.Item{{JSON: map[string]any{"n": 1}}, {JSON: map[string]any{"n": 2}}, {JSON: map[string]any{"n": 3}}}
	documents := mustRunManager(t, executor, simpleMemoryDescriptor("chat-1"),
		insertMessages("insert", [2]string{"user", "once"}), nil, items...)
	if got := groupedExchanges(t, documents); len(got) != 1 {
		t.Fatalf("conversation = %#v, want the message inserted once", got)
	}
}

func TestChatMemoryManagerRefusals(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	executor := nodes.NewMemoryManagerExecutor(memory, sqlGuard(), localPolicy())
	if _, err := runManager(t, executor, nil, map[string]any{"mode": "load"}, nil); err == nil || !strings.Contains(err.Error(), "memory port") {
		t.Fatalf("no memory error = %v, want a request to connect one", err)
	}
	if _, err := runManager(t, executor, simpleMemoryDescriptor("chat-1"),
		insertMessages("insert", [2]string{"tool", "x"}), nil); err == nil || !strings.Contains(err.Error(), "ai, system or user") {
		t.Fatalf("bad message type error = %v", err)
	}

	// Overriding with a message that cannot be stored, or is empty, and a count
	// that is no number leave the conversation as it was.
	descriptor := simpleMemoryDescriptor("kept")
	mustRunManager(t, executor, descriptor, insertMessages("insert", [2]string{"user", "q1"}, [2]string{"user", "q2"}, [2]string{"ai", "a2"}), nil)
	for want, parameters := range map[string]map[string]any{
		"ai, system or user": insertMessages("override", [2]string{"tool", "x"}),
		"message 2 is empty": insertMessages("override", [2]string{"system", "Summary"}, [2]string{"user", " "}),
		"lastMessagesCount":  {"mode": "delete", "deleteMode": "lastN", "lastMessagesCount": "all"},
	} {
		if _, err := runManager(t, executor, descriptor, parameters, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
	// Two questions in a row are both shown.
	kept := groupedExchanges(t, mustRunManager(t, executor, descriptor, map[string]any{"mode": "load"}, nil))
	if want := []any{map[string]any{"human": "q1"}, map[string]any{"human": "q2", "ai": "a2"}}; !reflect.DeepEqual(kept, want) {
		t.Errorf("conversation = %#v, want %#v", kept, want)
	}

	stateless := nodes.NewMemoryManagerExecutor(nil, sqlGuard(), localPolicy())
	if _, err := runManager(t, stateless, simpleMemoryDescriptor("chat-1"), map[string]any{"mode": "load"}, nil); err == nil {
		t.Fatal("a deployment with no Simple Memory store answered a load")
	}
}

func TestChatMemoryManagerValidation(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Lookup(nodes.MemoryManagerNodeType, workflow.V(1))
	if definition.Validate == nil {
		t.Fatal("the manager has no validator")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"mode": "purge"}}); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"mode": "load"}}); err != nil {
		t.Fatalf("load error = %v", err)
	}
}

// redisChatCredentials resolves the model's credential and the Redis one by
// id, so an agent can use both in one run.
func redisChatCredentials(server *redistest.Server) credentialMap {
	return credentialMap{
		"cred-key": {ID: "cred-key", Name: "Provider", Type: "httpBearerAuth", Fields: map[string]string{"token": "sk-live-secret"}},
		"cred-redis": {
			ID: "cred-redis", Name: "Cache", Type: nodes.RedisCredentialType,
			Fields: map[string]string{"host": server.Host(), "port": server.Port()},
		},
	}
}

func redisChatDescriptor(t *testing.T, parameters map[string]any) map[string]any {
	t.Helper()
	return externalMemoryDescriptor(t, nodes.MemoryRedisChatNodeType, nodes.MemoryRedisChatExecutorID,
		nodes.RedisCredentialType, "cred-redis", parameters)
}

// runAgentWithMemory runs the agent once with a memory descriptor and returns the
// request body the provider received.
func runAgentWithMemory(t *testing.T, policy safehttp.Policy, descriptor map[string]any, credentials engine.CredentialResolver, prompt string) (map[string]any, error) {
	t.Helper()
	var received map[string]any
	provider := answerOnce(&received, 0)
	defer provider.Close()
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), policy, nil)
	definition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
	ir := workflow.IRNode{
		ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"prompt": prompt}, Definition: definition,
	}
	input := agentModelInput(provider.URL)
	input["memory"] = []workflow.Item{{JSON: map[string]any{"$ai": descriptor}}}
	_, err := executor.Execute(context.Background(), ir, input,
		engine.Request{Credentials: credentials, Execution: chatMemoryExecution})
	return received, err
}

func providerMessages(t *testing.T, received map[string]any) []string {
	t.Helper()
	messages, _ := received["messages"].([]any)
	contents := make([]string, 0, len(messages))
	for _, message := range messages {
		record, _ := message.(map[string]any)
		contents = append(contents, fmt.Sprintf("%v:%v", record["role"], record["content"]))
	}
	return contents
}

// TestRedisChatMemoryKeepsAnAgentsConversationTheWayN8nDoes: the history is a
// list under the session id itself, newest first, each entry a LangChain
// stored message, with the TTL refreshed on write — so n8n and this server
// read one another's conversations.
func TestRedisChatMemoryKeepsAnAgentsConversationTheWayN8nDoes(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	// A conversation n8n already wrote: LPUSH put the newest first.
	server.Put("chat-1", []string{
		`{"type":"ai","data":{"content":"Hello Ada","tool_calls":[],"invalid_tool_calls":[],"additional_kwargs":{},"response_metadata":{}}}`,
		`{"type":"human","data":{"content":"I am Ada","additional_kwargs":{},"response_metadata":{}}}`,
	})
	descriptor := redisChatDescriptor(t, map[string]any{
		"sessionIdType": "customKey", "sessionKey": "chat-1",
		"sessionTTL": float64(3600), "contextWindowLength": float64(5),
	})
	if descriptor["backend"] != "redisChat" || descriptor["credentialId"] != "cred-redis" {
		t.Fatalf("descriptor = %#v, want the redis backend and its credential", descriptor)
	}
	credentials := redisChatCredentials(server)

	received, err := runAgentWithMemory(t, localPolicy(), descriptor, credentials, "what is my name?")
	if err != nil {
		t.Fatalf("agent error = %v", err)
	}
	got := providerMessages(t, received)
	want := []string{"user:I am Ada", "assistant:Hello Ada", "user:what is my name?"}
	if len(got) < len(want) || !reflect.DeepEqual(got[len(got)-len(want):], want) {
		t.Fatalf("provider messages = %#v, want the stored history before the prompt %#v", got, want)
	}

	list, _ := server.Value("chat-1").([]string)
	if len(list) != 4 {
		t.Fatalf("list = %#v, want the new exchange pushed on the old one", list)
	}
	var newest, prompt map[string]any
	if err := json.Unmarshal([]byte(list[0]), &newest); err != nil {
		t.Fatalf("newest entry %q: %v", list[0], err)
	}
	if err := json.Unmarshal([]byte(list[1]), &prompt); err != nil {
		t.Fatalf("second entry %q: %v", list[1], err)
	}
	if newest["type"] != "ai" || prompt["type"] != "human" {
		t.Fatalf("entries = %s, %s; want the answer at the head and the prompt under it", list[0], list[1])
	}
	if data, _ := prompt["data"].(map[string]any); data["content"] != "what is my name?" {
		t.Fatalf("prompt entry = %s", list[1])
	}
	if ttl := server.TTL("chat-1"); ttl != "3600" {
		t.Fatalf("TTL = %q, want the node's 3600 seconds", ttl)
	}

	// The manager edits the same list: delete the newest exchange.
	manager := nodes.NewMemoryManagerExecutor(nil, sqlGuard(), redisPolicy(server))
	documents := mustRunManager(t, manager, descriptor, map[string]any{
		"mode": "delete", "deleteMode": "lastN", "lastMessagesCount": float64(2),
	}, credentials)
	if got := groupedExchanges(t, documents); !reflect.DeepEqual(got, []any{map[string]any{"human": "I am Ada", "ai": "Hello Ada"}}) {
		t.Fatalf("after deleting the last exchange = %#v", got)
	}
	if !server.Sent("LTRIM") {
		t.Fatal("the manager did not trim the list")
	}
	mustRunManager(t, manager, descriptor, map[string]any{"mode": "delete", "deleteMode": "all"}, credentials)
	if server.Value("chat-1") != nil {
		t.Fatalf("after delete all the key holds %#v", server.Value("chat-1"))
	}
}

// TestRedisChatMemoryWindowsTheHistory: contextWindowLength counts exchanges,
// two messages each, as n8n's does.
func TestRedisChatMemoryWindowsTheHistory(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	entries := make([]string, 0, 10)
	for index := 10; index >= 1; index-- {
		kind := "human"
		if index%2 == 0 {
			kind = "ai"
		}
		entries = append(entries, fmt.Sprintf(`{"type":%q,"data":{"content":"m%d"}}`, kind, index))
	}
	server.Put("chat-1", entries)
	descriptor := redisChatDescriptor(t, map[string]any{
		"sessionIdType": "customKey", "sessionKey": "chat-1", "contextWindowLength": float64(2),
	})
	received, err := runAgentWithMemory(t, localPolicy(), descriptor, redisChatCredentials(server), "next")
	if err != nil {
		t.Fatalf("agent error = %v", err)
	}
	got := providerMessages(t, received)
	want := []string{"user:m7", "assistant:m8", "user:m9", "assistant:m10", "user:next"}
	if len(got) < len(want) || !reflect.DeepEqual(got[len(got)-len(want):], want) {
		t.Fatalf("provider messages = %#v, want the last two exchanges %#v", got, want)
	}
	for _, message := range got {
		if strings.HasSuffix(message, ":m6") {
			t.Fatalf("provider messages = %#v, want nothing older than the window", got)
		}
	}
}

// TestRedisChatMemoryReadsNoMoreThanTheCeiling: a window far beyond any
// conversation still asks Redis for at most the ceiling's worth of entries, so
// the size of one read is the deployment's decision, not the document's.
func TestRedisChatMemoryReadsNoMoreThanTheCeiling(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("chat-1", []string{`{"type":"ai","data":{"content":"a1"}}`, `{"type":"human","data":{"content":"q1"}}`})
	descriptor := redisChatDescriptor(t, map[string]any{
		"sessionIdType": "customKey", "sessionKey": "chat-1", "contextWindowLength": float64(1e12),
	})
	received, err := runAgentWithMemory(t, localPolicy(), descriptor, redisChatCredentials(server), "next")
	if err != nil {
		t.Fatalf("agent error = %v", err)
	}
	if got := providerMessages(t, received); len(got) < 3 || !reflect.DeepEqual(got[len(got)-3:], []string{"user:q1", "assistant:a1", "user:next"}) {
		t.Fatalf("provider messages = %#v, want the stored exchange before the prompt", got)
	}
	var ranges [][]string
	for _, command := range server.Commands() {
		if len(command) > 0 && strings.EqualFold(command[0], "LRANGE") {
			ranges = append(ranges, command)
		}
	}
	if want := [][]string{{"LRANGE", "chat-1", "0", "9999"}}; !reflect.DeepEqual(ranges, want) {
		t.Fatalf("LRANGE commands = %v, want %v", ranges, want)
	}
}

// TestRedisChatMemoryKeepsTheOutboundGuard: the customer's Redis is reached
// through the same policy as the Redis node, so a private address that is
// not listed is refused before a byte is sent.
func TestRedisChatMemoryKeepsTheOutboundGuard(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	descriptor := redisChatDescriptor(t, map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1"})
	manager := nodes.NewMemoryManagerExecutor(nil, sqlGuard(), safehttp.DefaultPolicy())
	if _, err := runManager(t, manager, descriptor, map[string]any{"mode": "load"}, redisChatCredentials(server)); err == nil {
		t.Fatal("an unlisted private Redis was reached")
	}
	if len(server.Commands()) != 0 {
		t.Fatalf("the server received %v", server.Commands())
	}
}

func TestExternalChatMemoryValidation(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	for _, nodeType := range []string{nodes.MemoryPostgresChatNodeType, nodes.MemoryRedisChatNodeType} {
		definition, found := registry.Lookup(nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		if definition.Validate == nil {
			t.Fatalf("%s has no validator", nodeType)
		}
		credentials := map[string]string{"postgres": "cred", nodes.RedisCredentialType: "cred"}
		if err := definition.Validate(workflow.Node{Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1"}}); err == nil {
			t.Errorf("%s accepted a node with no credential", nodeType)
		}
		if err := definition.Validate(workflow.Node{Credentials: credentials, Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "  "}}); err == nil {
			t.Errorf("%s accepted an empty custom key", nodeType)
		}
		if err := definition.Validate(workflow.Node{Credentials: credentials, Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1", "contextWindowLength": float64(0)}}); err == nil {
			t.Errorf("%s accepted a window of zero", nodeType)
		}
		if err := definition.Validate(workflow.Node{Credentials: credentials, Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1"}}); err != nil {
			t.Errorf("%s refused a custom key: %v", nodeType, err)
		}
	}
	// A number the run would replace by its default is refused on the way in.
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		refused    string
	}{
		{nodes.MemoryNodeType, map[string]any{"maxMessages": float64(0)}, "maxMessages must be a whole number from 2"},
		{nodes.MemoryNodeType, map[string]any{"maxMessages": float64(1)}, "maxMessages"},
		{nodes.MemoryNodeType, map[string]any{"maxMessages": "twenty"}, "maxMessages"},
		{nodes.MemoryNodeType, map[string]any{"maxMessages": "20", "maxAgeMinutes": float64(1440)}, ""},
		{nodes.MemoryNodeType, map[string]any{"maxAgeMinutes": 0.5}, "maxAgeMinutes must be a whole number from 1"},
		{nodes.MemoryNodeType, map[string]any{"maxAgeMinutes": float64(9999999999)}, "maxAgeMinutes"},
		{nodes.MemoryRedisChatNodeType, map[string]any{"sessionTTL": 0.5}, "sessionTTL must be a whole number from 0"},
		{nodes.MemoryRedisChatNodeType, map[string]any{"sessionTTL": float64(0)}, ""},
		{nodes.MemoryPostgresChatNodeType, map[string]any{"contextWindowLength": "0"}, "contextWindowLength must be a whole number from 1 to 5000"},
		{nodes.MemoryPostgresChatNodeType, map[string]any{"contextWindowLength": map[string]any{"mode": "expression", "value": "{{ 0 }}"}}, ""},
		{nodes.MemoryManagerNodeType, map[string]any{"mode": "delete", "lastMessagesCount": float64(-1)}, "lastMessagesCount must be a whole number from 1"},
		{nodes.MemoryManagerNodeType, map[string]any{"mode": "delete", "deleteMode": "all", "lastMessagesCount": float64(-1)}, ""},
		{nodes.MemoryManagerNodeType, map[string]any{"mode": "delete", "deleteMode": "every"}, "deleteMode must be"},
		{nodes.MemoryManagerNodeType, map[string]any{"mode": "insert", "insertMode": "replace"}, "insertMode must be"},
	} {
		definition, _ := registry.Lookup(test.nodeType, workflow.V(1))
		err := definition.ValidateNew(workflow.Node{Parameters: test.parameters})
		if (test.refused == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.refused)) {
			t.Errorf("%s %v: %v, want %q", test.nodeType, test.parameters, err, test.refused)
		}
	}
	postgres, _ := registry.Lookup(nodes.MemoryPostgresChatNodeType, workflow.V(1))
	if err := postgres.Validate(workflow.Node{Credentials: map[string]string{"postgres": "cred"}, Parameters: map[string]any{
		"sessionIdType": "customKey", "sessionKey": "chat-1", "tableName": "x; drop table y",
	}}); err == nil {
		t.Error("an unsafe table name was accepted")
	}
}

// TestPostgresChatMemoryRefusesAnUnlistedPrivateHost: the customer's database
// goes through the same guard as the Postgres node.
func TestPostgresChatMemoryRefusesAnUnlistedPrivateHost(t *testing.T) {
	t.Parallel()

	descriptor := externalMemoryDescriptor(t, nodes.MemoryPostgresChatNodeType, nodes.MemoryPostgresChatExecutorID,
		"postgres", "cred-pg", map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1"})
	manager := nodes.NewMemoryManagerExecutor(nil, sqlnode.Guard{Policy: safehttp.DefaultPolicy()}, safehttp.DefaultPolicy())
	_, err := runManager(t, manager, descriptor, map[string]any{"mode": "load"}, credentialMap{
		"cred-pg": {ID: "cred-pg", Name: "Customer Postgres", Type: "postgres", Fields: map[string]string{
			"host": "127.0.0.1", "port": "5432", "database": "other", "user": "u", "password": "p",
		}},
	})
	if err == nil {
		t.Fatal("an unlisted private Postgres was reached")
	}
}

// TestPostgresChatMemoryOnLivePostgres: an n8n_chat_histories table, created
// the way LangChain creates it, holds the agent's turns as JSONB LangChain
// messages, and a history n8n wrote is read back.
func TestPostgresChatMemoryOnLivePostgres(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the Postgres Chat Memory coverage")
	}
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	table := "kf_chat_histories_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP TABLE IF EXISTS `+table) })

	policy := localPolicy()
	policy.AllowPrivateNetworks = false
	policy.AllowedPrivateEndpoints = []string{parsed.Host + ":" + strconv.Itoa(int(parsed.Port))}
	credentials := credentialMap{
		"cred-key": {ID: "cred-key", Name: "Provider", Type: "httpBearerAuth", Fields: map[string]string{"token": "sk-live-secret"}},
		"cred-pg": {ID: "cred-pg", Name: "Customer Postgres", Type: "postgres", Fields: map[string]string{
			"host": parsed.Host, "port": strconv.Itoa(int(parsed.Port)),
			"database": parsed.Database, "user": parsed.User, "password": parsed.Password, "sslMode": "disable",
		}},
	}
	descriptor := externalMemoryDescriptor(t, nodes.MemoryPostgresChatNodeType, nodes.MemoryPostgresChatExecutorID,
		"postgres", "cred-pg", map[string]any{
			"sessionIdType": "customKey", "sessionKey": "chat-1", "tableName": table, "contextWindowLength": float64(5),
		})
	manager := nodes.NewMemoryManagerExecutor(nil, sqlnode.Guard{Policy: policy}, policy)

	// The first use creates the table, as LangChain does.
	mustRunManager(t, manager, descriptor,
		insertMessages("insert", [2]string{"user", "I am Ada"}, [2]string{"ai", "Hello Ada"}), credentials)
	var columns []string
	rows, err := admin.Query(ctx, `SELECT column_name || ':' || data_type FROM information_schema.columns WHERE table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		t.Fatalf("columns: %v", err)
	}
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatalf("scan: %v", err)
		}
		columns = append(columns, column)
	}
	rows.Close()
	if want := []string{"id:integer", "session_id:character varying", "message:jsonb"}; !reflect.DeepEqual(columns, want) {
		t.Fatalf("columns = %v, want n8n's %v", columns, want)
	}

	// A row n8n wrote for another session must stay out of this one.
	if _, err := admin.Exec(ctx, `INSERT INTO `+table+` (session_id, message) VALUES ('chat-2', '{"type":"human","content":"other"}')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// What n8n's agent wrote, tool steps and all, and what this server wrote
	// before it kept to n8n's shape.
	if _, err := admin.Exec(ctx, `INSERT INTO `+table+` (session_id, message) VALUES
		('chat-1', '{"type":"human","content":"I live in Solo","additional_kwargs":{},"response_metadata":{}}'),
		('chat-1', '{"type":"ai","content":"","tool_calls":[{"id":"c1","name":"look_up","args":{}}],"additional_kwargs":{}}'),
		('chat-1', '{"type":"tool","content":"[]","tool_call_id":"c1"}'),
		('chat-1', '{"type":"ai","content":[{"type":"text","text":"Noted"}],"tool_calls":[]}'),
		('chat-1', '{"type":"human","data":{"content":"Thanks"}}'),
		('chat-1', '{"type":"ai","data":{"content":"Gladly"}}')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	agentDescriptor := descriptor
	var received map[string]any
	provider := answerOnce(&received, 0)
	defer provider.Close()
	agentPolicy := policy
	agentPolicy.AllowPrivateNetworks = true
	executor := nodes.NewAgentExecutor(ai.NewLoopRuntime(), agentPolicy, nil, nodes.WithAgentSQLGuard(sqlnode.Guard{Policy: policy}))
	definition, _ := aiRegistry(t).Lookup(nodes.AgentNodeType, workflow.V(1))
	input := agentModelInput(provider.URL)
	input["memory"] = []workflow.Item{{JSON: map[string]any{"$ai": agentDescriptor}}}
	if _, err := executor.Execute(ctx, workflow.IRNode{
		ID: "agent", Name: "AI Agent", Type: nodes.AgentNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"prompt": "what is my name?"}, Definition: definition,
	}, input, engine.Request{Credentials: credentials, Execution: chatMemoryExecution}); err != nil {
		t.Fatalf("agent error = %v", err)
	}
	got := providerMessages(t, received)
	want := []string{"user:I am Ada", "assistant:Hello Ada", "user:I live in Solo", "assistant:Noted", "user:Thanks", "assistant:Gladly", "user:what is my name?"}
	if len(got) < len(want) || !reflect.DeepEqual(got[len(got)-len(want):], want) {
		t.Fatalf("provider messages = %#v, want %#v at the end", got, want)
	}

	var stored []string
	rows, err = admin.Query(ctx, `SELECT message->>'type' || ':' || (message->>'content') FROM `+table+` WHERE session_id = 'chat-1' AND (id <= 2 OR id > 9) ORDER BY id`)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	for rows.Next() {
		var entry string
		if err := rows.Scan(&entry); err != nil {
			t.Fatalf("scan: %v", err)
		}
		stored = append(stored, entry)
	}
	rows.Close()
	if want := []string{"human:I am Ada", "ai:Hello Ada", "human:what is my name?", "ai:42"}; !reflect.DeepEqual(stored, want) {
		t.Fatalf("stored = %v, want %v", stored, want)
	}

	documents := mustRunManager(t, manager, descriptor, map[string]any{"mode": "delete", "deleteMode": "lastN", "lastMessagesCount": float64(2)}, credentials)
	if got := groupedExchanges(t, documents); !reflect.DeepEqual(got, []any{
		map[string]any{"human": "I am Ada", "ai": "Hello Ada"}, map[string]any{"human": "I live in Solo", "ai": "Noted"}, map[string]any{"human": "Thanks", "ai": "Gladly"},
	}) {
		t.Fatalf("after deleting the last exchange = %#v", got)
	}
	mustRunManager(t, manager, descriptor, map[string]any{"mode": "delete", "deleteMode": "all"}, credentials)
	var remaining int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE session_id = 'chat-2'`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("other session rows = %d, %v; want its one row left alone", remaining, err)
	}
}

// TestExternalChatMemoryFromInputReadsTheChatSessionID: "Connected Chat
// Trigger Node" keys the conversation by the trigger's own sessionId, with no
// node-name suffix, so a history n8n wrote under that id is the same one.
func TestExternalChatMemoryFromInputReadsTheChatSessionID(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("visitor-7", []string{`{"type":"human","data":{"content":"earlier"}}`})
	descriptor := redisChatDescriptor(t, map[string]any{"sessionIdType": "fromInput"})
	manager := nodes.NewMemoryManagerExecutor(nil, sqlGuard(), redisPolicy(server))
	documents := mustRunManager(t, manager, descriptor, map[string]any{"mode": "load"}, redisChatCredentials(server),
		workflow.Item{JSON: map[string]any{"sessionId": "visitor-7", "chatInput": "hi"}})
	if got := groupedExchanges(t, documents); !reflect.DeepEqual(got, []any{map[string]any{"human": "earlier"}}) {
		t.Fatalf("conversation = %#v, want the one stored under the chat's session id", got)
	}
}

// TestRedisChatMemoryKeysAreTheSessionKeyAsResolved: neither this node nor
// n8n's has a key-prefix option, so the Redis key is the session key exactly
// as its expression resolves. The isolation the docs prescribe for tenants
// sharing a Redis server is therefore the credential's database (selected
// before any list command) and a prefix written into the Session Key
// expression, and both reach Redis untouched: the list lands under the
// prefixed key, never under the bare id a chat client sent.
func TestRedisChatMemoryKeysAreTheSessionKeyAsResolved(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	credentials := credentialMap{
		"cred-redis": {
			ID: "cred-redis", Name: "Shared cache, database 3", Type: nodes.RedisCredentialType,
			Fields: map[string]string{"host": server.Host(), "port": server.Port(), "database": "3"},
		},
	}
	descriptor := redisChatDescriptor(t, map[string]any{
		"sessionIdType": "customKey", "sessionKey": map[string]any{"mode": "expression", "value": "acme:chat:{{ $json.sessionId }}"},
	})
	manager := nodes.NewMemoryManagerExecutor(nil, sqlGuard(), redisPolicy(server))
	visitor := workflow.Item{JSON: map[string]any{"sessionId": "visitor-7", "chatInput": "hi"}}
	mustRunManager(t, manager, descriptor, insertMessages("insert", [2]string{"user", "hello"}), credentials, visitor)

	if list, _ := server.Value("acme:chat:visitor-7").([]string); len(list) != 1 {
		t.Fatalf("prefixed key holds %#v, want the one message", server.Value("acme:chat:visitor-7"))
	}
	if bare := server.Value("visitor-7"); bare != nil {
		t.Fatalf("the bare session id holds %#v, want nothing written there", bare)
	}
	selected := false
	for _, command := range server.Commands() {
		switch strings.ToUpper(command[0]) {
		case "SELECT":
			selected = selected || (len(command) == 2 && command[1] == "3")
		case "LPUSH", "LRANGE", "LTRIM", "DEL", "EXPIRE":
			if !selected {
				t.Fatalf("%v was sent before SELECT 3; commands = %v", command, server.Commands())
			}
			if command[1] != "acme:chat:visitor-7" {
				t.Fatalf("%v names key %q, want the prefixed acme:chat:visitor-7", command, command[1])
			}
		}
	}
	if !selected {
		t.Fatalf("the credential's database was never selected; commands = %v", server.Commands())
	}
}

// A new node names a table of ours; a node stored or imported without the value
// has its conversations in the old one, and has to go on finding them there.
func TestANewPostgresChatMemoryNamesItsOwnTableAndAStoredOneKeepsItsOld(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, found := registry.Resolve(nodes.MemoryPostgresChatNodeType, workflow.V(1))
	if !found {
		t.Fatal("Postgres Chat Memory is not registered")
	}
	for _, parameter := range definition.Parameters {
		if parameter.Key != "tableName" {
			continue
		}
		if parameter.Default != "n8n_chat_histories" {
			t.Errorf("a node that stores no table reads %v, want n8n_chat_histories: its conversations are there", parameter.Default)
		}
		if parameter.Initial != "kilasflow_chat_histories" {
			t.Errorf("a new node starts with %v, want kilasflow_chat_histories", parameter.Initial)
		}
		return
	}
	t.Fatal("Postgres Chat Memory has no tableName")
}

// Runs of one conversation at the same moment: the first ones all find no
// table, and each has to keep its question beside its answer. Not part of
// TestPostgresChatMemoryOnLivePostgres, whose steps read rows by their place.
func TestPostgresChatMemoryTakesSeveralRunsAtOnce(t *testing.T) {
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the Postgres Chat Memory coverage")
	}
	admin, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	config := admin.Config()
	table := "kf_chat_histories_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	role := "r_" + table
	policy := localPolicy()
	policy.AllowPrivateNetworks = false
	policy.AllowedPrivateEndpoints = []string{config.Host + ":" + strconv.Itoa(int(config.Port))}
	credentials := credentialMap{}
	for id, user := range map[string]string{"cred-pg": config.User, "cred-limited": role} {
		credentials[id] = engine.Credential{ID: id, Name: id, Type: "postgres", Fields: map[string]string{
			"host": config.Host, "port": strconv.Itoa(int(config.Port)),
			"database": config.Database, "user": user, "password": config.Password, "sslMode": "disable",
		}}
	}
	manager := nodes.NewMemoryManagerExecutor(nil, sqlnode.Guard{Policy: policy}, policy)
	memoryOf := func(credential string) map[string]any {
		return externalMemoryDescriptor(t, nodes.MemoryPostgresChatNodeType, nodes.MemoryPostgresChatExecutorID,
			"postgres", credential, map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1", "tableName": table})
	}
	descriptor := memoryOf("cred-pg")
	const runs = 12
	for round := range 5 {
		if _, err := admin.Exec(t.Context(), `DROP TABLE IF EXISTS `+table); err != nil {
			t.Fatal(err)
		}
		failures := make(chan error, runs)
		for run := range runs {
			go func() {
				_, err := runManager(t, manager, descriptor,
					insertMessages("insert", [2]string{"user", fmt.Sprint("q", run)}, [2]string{"ai", fmt.Sprint("a", run)}), credentials)
				failures <- err
			}()
		}
		for range runs {
			if err := <-failures; err != nil {
				t.Errorf("round %d: %v", round, err)
			}
		}
		var apart int
		if err := admin.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` q JOIN `+table+` a ON a.message->>'content' = 'a' || substr(q.message->>'content', 2)
			WHERE q.message->>'type' = 'human' AND (SELECT min(n.id) FROM `+table+` n WHERE n.id > q.id) <> a.id`).Scan(&apart); err != nil {
			t.Fatal(err)
		}
		if apart > 0 {
			t.Errorf("round %d: %d of %d questions are followed by another run's row", round, apart, runs)
		}
	}

	// A user who may write the table but not create one is enough for it.
	if _, err := admin.Exec(t.Context(), `CREATE ROLE `+role+` LOGIN PASSWORD '`+strings.ReplaceAll(config.Password, "'", "''")+`';
		GRANT USAGE ON SCHEMA public TO `+role+`; GRANT SELECT, INSERT, DELETE ON `+table+` TO `+role+`; GRANT USAGE ON SEQUENCE `+table+`_id_seq TO `+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), `DROP OWNED BY `+role+`; DROP ROLE `+role+`; DROP TABLE IF EXISTS `+table)
	})
	if _, err := runManager(t, manager, memoryOf("cred-limited"), insertMessages("insert", [2]string{"user", "hello"}), credentials); err != nil {
		t.Errorf("with a user who may not create tables: %v", err)
	}
}
