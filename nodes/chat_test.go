package nodes_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestChatTriggerIsRegisteredAndBound(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.ChatTriggerNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.ChatTriggerNodeType)
	}
	if definition.ExecutorID != nodes.ChatTriggerExecutorID {
		t.Errorf("executor = %q, want %q", definition.ExecutorID, nodes.ChatTriggerExecutorID)
	}
	if len(definition.Inputs) != 0 || len(definition.Outputs) != 1 {
		t.Errorf("ports = %d in / %d out, want a trigger with one output", len(definition.Inputs), len(definition.Outputs))
	}
	declaration := definition.Webhook
	if declaration == nil {
		t.Fatal("the chat trigger declares no webhook, so a public chat would have no address")
	}
	if declaration.Method != http.MethodPost || declaration.HandshakeMethod != http.MethodGet || declaration.StaticPath == "" {
		t.Errorf("webhook = %+v, want POST for messages and GET for the page on a static label", declaration)
	}
	if declaration.BindWhen == nil {
		t.Fatal("the chat trigger binds whatever its configuration; a private chat must have no address")
	}
	for _, c := range []struct {
		parameters map[string]any
		binds      bool
	}{
		{nil, false},
		{map[string]any{}, false},
		{map[string]any{"public": false}, false},
		{map[string]any{"public": "true"}, false},
		{map[string]any{"public": map[string]any{"mode": "expression", "value": "{{ true }}"}}, false},
		{map[string]any{"public": true}, true},
		{map[string]any{"public": true, "mode": "webhook"}, true},
	} {
		if got := declaration.BindWhen(c.parameters); got != c.binds {
			t.Errorf("BindWhen(%v) = %v, want %v", c.parameters, got, c.binds)
		}
	}
	flowExecutor(t, nodes.ChatTriggerExecutorID)
}

func TestChatTriggerEmitsTheRunInput(t *testing.T) {
	t.Parallel()

	executor := flowExecutor(t, nodes.ChatTriggerExecutorID)
	input := workflow.Item{JSON: map[string]any{
		"action": "sendMessage", "sessionId": "s-1", "chatInput": "hello",
	}}

	output, err := executor.Execute(context.Background(),
		flowNode(t, nodes.ChatTriggerNodeType, nil), nil, engine.Request{Input: input})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 1 {
		t.Fatalf("output = %#v, want one stream with one item", output)
	}
	if !reflect.DeepEqual(output[0][0].JSON, input.JSON) {
		t.Errorf("item = %#v, want the run input", output[0][0].JSON)
	}
}

func TestAgentPromptDefaultIsAnExpressionMarker(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.AgentNodeType, workflow.V(1))
	if !found {
		t.Fatal("the AI Agent node is not registered")
	}
	var prompt node.PropertyDefinition
	for _, parameter := range definition.Parameters {
		if parameter.Key == "prompt" {
			prompt = parameter
			break
		}
	}
	if prompt.Key == "" {
		t.Fatal("the AI Agent has no prompt parameter")
	}
	got, _ := prompt.Default.(map[string]any)
	if got["mode"] != "expression" || got["value"] != "{{ $json.chatInput }}" {
		t.Errorf("prompt default = %#v, want the expression marker for $json.chatInput", prompt.Default)
	}
}

func TestMemorySessionKeyDefaultIsAnExpressionMarker(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.MemoryNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Simple Memory node is not registered")
	}
	var sessionKey node.PropertyDefinition
	for _, parameter := range definition.Parameters {
		if parameter.Key == "sessionKey" {
			sessionKey = parameter
			break
		}
	}
	if sessionKey.Key == "" {
		t.Fatal("Simple Memory has no sessionKey parameter")
	}
	got, _ := sessionKey.Default.(map[string]any)
	if got["mode"] != "expression" || got["value"] != "{{ $json.sessionId }}" {
		t.Errorf("sessionKey default = %#v, want the expression marker for $json.sessionId", sessionKey.Default)
	}
}

// chatTriggerDefinition is the registered Chat Trigger.
func chatTriggerDefinition(t *testing.T) node.Definition {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Get(nodes.ChatTriggerNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.ChatTriggerNodeType)
	}
	return definition
}

// A configuration the chat cannot serve is refused when it is saved, naming
// what is wrong, and every configuration it can serve is accepted — today's
// editor-only trigger included, unchanged.
func TestChatTriggerValidation(t *testing.T) {
	t.Parallel()
	definition := chatTriggerDefinition(t)
	expression := map[string]any{"mode": "expression", "value": "{{ $json.x }}"}
	basic := map[string]string{"httpBasicAuth": "cred-basic"}

	for _, c := range []struct {
		name        string
		parameters  map[string]any
		credentials map[string]string
		refused     string // a fragment of the refusal; empty when accepted
	}{
		{name: "today's trigger", parameters: nil},
		{name: "private with options", parameters: map[string]any{"options": map[string]any{"responseMode": "streaming"}}},
		{name: "hosted page", parameters: map[string]any{
			"public": true, "mode": "hostedChat", "authentication": "none", "initialMessages": "Hi\nHow can I help?",
			"options": map[string]any{
				"allowFileUploads": true, "allowedFilesMimeTypes": "image/*,application/pdf", "allowedOrigins": "https://shop.example",
				"inputPlaceholder": "Ask", "loadPreviousSession": "memory", "responseMode": "lastNode",
				"showWelcomeScreen": true, "getStarted": "Go", "subtitle": "s", "title": "t", "customCss": ".x{}",
			},
		}},
		{name: "embedded widget", parameters: map[string]any{"public": true, "mode": "webhook", "authentication": "kilasflowUserAuth",
			"options": map[string]any{"responseMode": "responseNode", "loadPreviousSession": "manually"}}},
		{name: "basic auth with its credential", parameters: map[string]any{"public": true, "authentication": "basicAuth"}, credentials: basic},
		// A private chat asks no one to sign in, and the editor hides its
		// authentication, so basic auth left over from when it was public
		// needs no credential.
		{name: "private with basic auth left over", parameters: map[string]any{"public": false, "authentication": "basicAuth"}},
		{name: "public unset with basic auth left over", parameters: map[string]any{"authentication": "basicAuth"}},

		{name: "public as text", parameters: map[string]any{"public": "true"}, refused: "public must be true or false"},
		{name: "public as an expression", parameters: map[string]any{"public": expression}, refused: "public cannot be an expression"},
		{name: "unknown mode", parameters: map[string]any{"public": true, "mode": "popup"}, refused: `mode "popup"`},
		{name: "mode as an expression", parameters: map[string]any{"mode": expression}, refused: "mode cannot be an expression"},
		{name: "unknown authentication", parameters: map[string]any{"public": true, "authentication": "jwtAuth"}, refused: `authentication "jwtAuth"`},
		{name: "basic auth without a credential", parameters: map[string]any{"public": true, "authentication": "basicAuth"}, refused: "httpBasicAuth credential"},
		{name: "initial messages not text", parameters: map[string]any{"initialMessages": []any{"hi"}}, refused: "initialMessages must be text"},
		{name: "options not a collection", parameters: map[string]any{"options": "streaming"}, refused: "options must be a collection"},
		{name: "a switch as text", parameters: map[string]any{"options": map[string]any{"allowFileUploads": "yes"}}, refused: "options.allowFileUploads must be true or false"},
		{name: "a label not text", parameters: map[string]any{"options": map[string]any{"title": float64(3)}}, refused: "options.title must be text"},
		{name: "an option as an expression", parameters: map[string]any{"options": map[string]any{"allowedOrigins": expression}}, refused: "options.allowedOrigins cannot be an expression"},
		// An expression is a map; read as options it holds none, and the
		// chat would serve its defaults.
		{name: "the options as one expression", parameters: map[string]any{"options": expression}, refused: "options cannot be an expression"},
		{name: "Respond to Chat answers", parameters: map[string]any{"options": map[string]any{"responseMode": "responseNodes"}}},
		{name: "unknown response mode", parameters: map[string]any{"options": map[string]any{"responseMode": "eventually"}}, refused: `options.responseMode "eventually"`},
		{name: "unknown history source", parameters: map[string]any{"options": map[string]any{"loadPreviousSession": "cookies"}}, refused: `options.loadPreviousSession "cookies"`},
	} {
		err := definition.Validate(workflow.Node{Parameters: c.parameters, Credentials: c.credentials})
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%s: refused with %v, want accepted", c.name, err)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
		}
	}
}

// chatFile is one file as an input queued before the boundary stored files
// holds it.
func chatFile(name, mimeType, contents string) map[string]any {
	return map[string]any{"fileName": name, "mimeType": mimeType, "data": base64.StdEncoding.EncodeToString([]byte(contents))}
}

// The files the boundary stored under the run reach the workflow as n8n shapes
// them: binary data0, data1, … beside a files list describing each. A run
// started over by another worker names the same files and stores no more, and
// one whose files are gone says which rather than going on without them.
func TestChatTriggerNamesTheFilesStoredForItsRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	backing, err := binary.NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	scope := binary.Scope{TenantID: "tenant-a", ExecutionID: "exec-1"}
	entries, err := chatfiles.Store(backing, scope, []chatfiles.File{{Name: "notes.txt", MimeType: "text/plain", Data: []byte("remember the milk")}})
	if err != nil {
		t.Fatal(err)
	}
	run := func(store engine.BinaryStore) (workflow.Item, error) {
		input := workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "see attached", webhook.ChatFilesKey: entries}}
		output, err := flowExecutor(t, nodes.ChatTriggerExecutorID).Execute(context.Background(), flowNode(t, nodes.ChatTriggerNodeType, nil), nil,
			engine.Request{Input: input, Binaries: store, Execution: chatBoundaryRun})
		if err != nil {
			return workflow.Item{}, err
		}
		return output[0][0], nil
	}
	first, err := run(binary.For(backing, scope.TenantID, scope.ExecutionID))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	stored := entries[0].(map[string]any)["id"]
	if want := (workflow.BinaryRef{ID: stored.(string), FileName: "notes.txt", MediaType: "text/plain", Size: 17}); first.Binary["data0"] != want {
		t.Errorf("data0 = %+v, want %+v", first.Binary["data0"], want)
	}
	wantFiles := []any{map[string]any{"fileName": "notes.txt", "fileSize": float64(17), "mimeType": "text/plain", "fileExtension": "txt", "binaryKey": "data0"}}
	if _, kept := first.JSON[webhook.ChatFilesKey]; kept || !reflect.DeepEqual(first.JSON["files"], wantFiles) {
		t.Errorf("item = %v, want the files described and the reserved key gone", first.JSON)
	}
	if again, err := run(binary.For(backing, scope.TenantID, scope.ExecutionID)); err != nil || !reflect.DeepEqual(again, first) {
		t.Errorf("run again = %v, %v, want the first item %v", again, err, first)
	}
	if held, _ := os.ReadDir(filepath.Join(root, scope.TenantID, scope.ExecutionID)); len(held) != 1 {
		t.Errorf("the run holds %d files after two attempts, want 1", len(held))
	}
	// The same reference under another run or another tenant opens nothing.
	for _, other := range []*binary.Scoped{binary.For(backing, "tenant-a", "exec-2"), binary.For(backing, "tenant-b", "exec-1")} {
		if _, err := run(other); err == nil || !strings.Contains(err.Error(), `"notes.txt" is not in this worker's binary storage`) {
			t.Errorf("a file of another run: error = %v, want it named as missing", err)
		}
	}
}

// A message queued before the boundary stored files holds their contents. Its
// run still stores them and reaches the workflow in the same shape, with the
// encoded bytes gone from the item.
func TestChatTriggerStoresTheFilesOfAMessageQueuedBeforeTheUpgrade(t *testing.T) {
	t.Parallel()
	backing, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(backing, "tenant-a", "exec-1")
	executor := flowExecutor(t, nodes.ChatTriggerExecutorID)
	input := workflow.Item{JSON: map[string]any{
		"action": "sendMessage", "sessionId": "s-1", "chatInput": "see attached",
		webhook.ChatFilesKey: []any{chatFile("notes.txt", "text/plain", "remember the milk"), chatFile("scan.final.pdf", "application/pdf", "%PDF-1.7")},
	}}

	output, err := executor.Execute(context.Background(), flowNode(t, nodes.ChatTriggerNodeType, nil), nil,
		engine.Request{Input: input, Binaries: store, Execution: chatBoundaryRun})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	item := output[0][0]
	if _, kept := item.JSON[webhook.ChatFilesKey]; kept {
		t.Error("the encoded files are still in the item")
	}
	if item.JSON["chatInput"] != "see attached" || item.JSON["sessionId"] != "s-1" {
		t.Errorf("item = %v, want the message's fields kept", item.JSON)
	}
	wantFiles := []any{
		map[string]any{"fileName": "notes.txt", "fileSize": float64(17), "mimeType": "text/plain", "fileExtension": "txt", "binaryKey": "data0"},
		map[string]any{"fileName": "scan.final.pdf", "fileSize": float64(8), "mimeType": "application/pdf", "fileExtension": "pdf", "binaryKey": "data1"},
	}
	if !reflect.DeepEqual(item.JSON["files"], wantFiles) {
		t.Errorf("files = %#v, want %#v", item.JSON["files"], wantFiles)
	}
	for key, want := range map[string]string{"data0": "remember the milk", "data1": "%PDF-1.7"} {
		reference, found := item.Binary[key]
		if !found {
			t.Fatalf("binary %s is missing; binaries = %v", key, item.Binary)
		}
		body, _, err := store.Get(reference.ID)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", key, err)
		}
		contents, _ := io.ReadAll(body)
		_ = body.Close()
		if string(contents) != want {
			t.Errorf("binary %s = %q, want %q", key, contents, want)
		}
	}
}

// chatBoundaryRun is the execution a public chat's boundary queues: a webhook
// run, the only kind whose trigger item may carry files.
var chatBoundaryRun = engine.ExecutionContext{ID: "exec-1", Mode: string(execution.TriggerWebhook), TenantID: "tenant-a"}

// Files reach a run only through the chat boundary. A manual run, a
// sub-workflow call or any other run whose input names the reserved key has
// the key dropped and nothing stored: the caller skipped the boundary that
// reads and checks them.
func TestChatTriggerHonoursFilesOnlyFromTheChatBoundary(t *testing.T) {
	t.Parallel()
	backing, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(backing, "tenant-a", "exec-1")
	executor := flowExecutor(t, nodes.ChatTriggerExecutorID)
	for _, mode := range []execution.Trigger{execution.TriggerManual, execution.TriggerSubworkflow, execution.TriggerHostEvent} {
		input := workflow.Item{JSON: map[string]any{
			"action": "sendMessage", "sessionId": "s-1", "chatInput": "hi",
			webhook.ChatFilesKey: []any{chatFile("payload.html", "text/html", "<script>alert(1)</script>")},
		}}
		output, err := executor.Execute(context.Background(), flowNode(t, nodes.ChatTriggerNodeType, nil), nil,
			engine.Request{Input: input, Binaries: store, Execution: engine.ExecutionContext{ID: "exec-1", Mode: string(mode), TenantID: "tenant-a"}})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", mode, err)
		}
		item := output[0][0]
		if _, kept := item.JSON[webhook.ChatFilesKey]; kept {
			t.Errorf("%s: the reserved key reached the workflow", mode)
		}
		if item.JSON["files"] != nil || len(item.Binary) != 0 || item.JSON["chatInput"] != "hi" {
			t.Errorf("%s: item = %v (binaries %v), want the message without files", mode, item.JSON, item.Binary)
		}
	}
}

// A message whose files cannot be kept fails its run, saying why, rather than
// reaching the workflow without them.
func TestChatTriggerRefusesFilesItCannotKeep(t *testing.T) {
	t.Parallel()
	backing, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	store := binary.For(backing, "tenant-a", "exec-1")
	executor := flowExecutor(t, nodes.ChatTriggerExecutorID)
	for _, c := range []struct {
		name    string
		files   any
		store   engine.BinaryStore
		refused string
	}{
		{"no storage", []any{chatFile("a.txt", "text/plain", "x")}, nil, "no binary storage"},
		{"not a list", map[string]any{"a.txt": "x"}, store, "shape this trigger cannot read"},
		{"not base64", []any{map[string]any{"fileName": "a.txt", "mimeType": "text/plain", "data": "%%%"}}, store, "file 1 of the message could not be read"},
		{"not a file", []any{chatFile("a.txt", "text/plain", "x"), "b.txt"}, store, "file 2 of the message could not be read"},
	} {
		input := workflow.Item{JSON: map[string]any{"action": "sendMessage", "sessionId": "s", "chatInput": "x", webhook.ChatFilesKey: c.files}}
		_, err := executor.Execute(context.Background(), flowNode(t, nodes.ChatTriggerNodeType, nil), nil,
			engine.Request{Input: input, Binaries: c.store, Execution: chatBoundaryRun})
		if err == nil || !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: error = %v, want one saying %q", c.name, err, c.refused)
		}
	}
}

// chatMemoryDocument is a chat set to load its earlier messages as load says,
// with a Simple Memory wired into the trigger when wired is true, and a Set
// node after the trigger.
func chatMemoryDocument(load string, wired bool) workflow.Document {
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_chat", Name: "Chat",
		Nodes: []workflow.Node{
			{ID: "chat", Name: "When chat message received", Type: nodes.ChatTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"public": true, "options": map[string]any{"loadPreviousSession": load}}},
			{ID: "echo", Name: "Echo", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"answer": "ok"}}},
		},
		Connections: []workflow.Connection{
			{ID: "c-main", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "chat", Port: "main"}, Target: workflow.Endpoint{NodeID: "echo", Port: "main"}},
		},
		Settings: map[string]any{},
	}
	if wired {
		document.Nodes = append(document.Nodes, workflow.Node{
			ID: "memory", Name: "Simple Memory", Type: nodes.MemoryNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"sessionIdType": "customKey", "sessionKey": "k"},
		})
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "c-memory", Kind: workflow.ConnectionMemory,
			Source: workflow.Endpoint{NodeID: "memory", Port: "memory"}, Target: workflow.Endpoint{NodeID: "chat", Port: "memory"},
		})
	}
	return document
}

// A trigger that loads earlier messages from memory takes that memory on an
// input of its own and is still where its runs start: the workflow compiles
// and a message runs through it. The input is required while the option asks
// for it, and absent otherwise.
func TestChatTriggerWithItsMemoryIsStillARoot(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)

	ir, err := workflow.Compile(chatMemoryDocument(webhook.ChatLoadMemory, true), registry)
	if err != nil {
		t.Fatalf("Compile() error = %v, want a chat with its memory wired to compile", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	message := map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "hello"}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: message}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := result.Output["echo"]; len(got) != 1 || len(got[0]) != 1 || got[0][0].JSON["chatInput"] != "hello" || got[0][0].JSON["answer"] != "ok" {
		t.Errorf("echo output = %#v, want the message carried through", got)
	}

	if _, err := workflow.Compile(chatMemoryDocument(webhook.ChatLoadMemory, false), registry); err == nil ||
		!strings.Contains(err.Error(), `port "Memory"`) {
		t.Errorf("Compile() without the memory = %v, want the missing memory port named", err)
	}
	if _, err := workflow.Compile(chatMemoryDocument(webhook.ChatLoadManually, true), registry); err == nil {
		t.Error("a memory wired into a trigger that does not load from memory compiled")
	}
	if _, err := workflow.Compile(chatMemoryDocument(webhook.ChatLoadManually, false), registry); err != nil {
		t.Errorf("Compile() of a chat that loads by hand = %v, want it to compile with the memory left unwired", err)
	}
}
