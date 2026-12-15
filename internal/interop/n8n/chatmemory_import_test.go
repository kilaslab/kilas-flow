package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// chatMemoryFixture is a chat agent with each of n8n's durable memories, in
// n8n's own shape: the Postgres memory saved with every parameter at its
// default (so the export left them all out), the Redis one with a defined
// key, a TTL and a window, and a Chat Memory Manager reading the Postgres
// conversation back. Only one memory reaches the agent; the Redis one feeds a
// second manager, which is how n8n lets a workflow edit a conversation.
const chatMemoryFixture = `{
  "name": "Support chat",
  "nodes": [
    {"id": "t", "name": "When chat message received", "type": "@n8n/n8n-nodes-langchain.chatTrigger", "typeVersion": 1.1, "position": [0, 0], "parameters": {}},
    {"id": "a", "name": "AI Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [300, 0], "parameters": {"options": {}}},
    {"id": "c", "name": "OpenAI Chat Model", "type": "@n8n/n8n-nodes-langchain.lmChatOpenAi", "typeVersion": 1.2, "position": [200, 200], "parameters": {"options": {}}},
    {"id": "p", "name": "Postgres Chat Memory", "type": "@n8n/n8n-nodes-langchain.memoryPostgresChat", "typeVersion": 1.3, "position": [300, 200], "parameters": {},
     "credentials": {"postgres": {"id": "1", "name": "Postgres account"}}},
    {"id": "r", "name": "Redis Chat Memory", "type": "@n8n/n8n-nodes-langchain.memoryRedisChat", "typeVersion": 1.5, "position": [700, 200],
     "parameters": {"sessionIdType": "customKey", "sessionKey": "=support-{{ $json.userId }}", "sessionTTL": 3600, "contextWindowLength": 12},
     "credentials": {"redis": {"id": "2", "name": "Redis account"}}},
    {"id": "m", "name": "Chat Memory Manager", "type": "@n8n/n8n-nodes-langchain.memoryManager", "typeVersion": 1.1, "position": [600, 0],
     "parameters": {"options": {}}},
    {"id": "m2", "name": "Clear Redis Memory", "type": "@n8n/n8n-nodes-langchain.memoryManager", "typeVersion": 1.1, "position": [800, 0],
     "parameters": {"mode": "delete", "deleteMode": "all"}}
  ],
  "connections": {
    "When chat message received": {"main": [[{"node": "AI Agent", "type": "main", "index": 0}]]},
    "AI Agent": {"main": [[{"node": "Chat Memory Manager", "type": "main", "index": 0}]]},
    "Chat Memory Manager": {"main": [[{"node": "Clear Redis Memory", "type": "main", "index": 0}]]},
    "OpenAI Chat Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]},
    "Postgres Chat Memory": {"ai_memory": [[{"node": "AI Agent", "type": "ai_memory", "index": 0}, {"node": "Chat Memory Manager", "type": "ai_memory", "index": 0}]]},
    "Redis Chat Memory": {"ai_memory": [[{"node": "Clear Redis Memory", "type": "ai_memory", "index": 0}]]}
  }
}`

func TestChatMemoriesImportAsTheirNativeNodes(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chatMemoryFixture)
	postgres := nodeByName(result.Document, "Postgres Chat Memory")
	if postgres.Type != n8n.MemoryPostgresChatNodeType {
		t.Fatalf("Postgres Chat Memory imported as %q", postgres.Type)
	}
	// Every default n8n left out is written down: the table n8n reads, the
	// chat's own session id, and five interactions.
	wantPostgres := map[string]any{
		"sessionIdType":       "fromInput",
		"sessionKey":          map[string]any{"mode": "expression", "value": "{{ $json.sessionId }}"},
		"tableName":           "n8n_chat_histories",
		"contextWindowLength": float64(5),
	}
	if !reflect.DeepEqual(postgres.Parameters, wantPostgres) {
		t.Errorf("Postgres parameters = %#v, want %#v", postgres.Parameters, wantPostgres)
	}

	redis := nodeByName(result.Document, "Redis Chat Memory")
	if redis.Type != n8n.MemoryRedisChatNodeType {
		t.Fatalf("Redis Chat Memory imported as %q", redis.Type)
	}
	wantRedis := map[string]any{
		"sessionIdType":       "customKey",
		"sessionKey":          map[string]any{"mode": "expression", "value": "support-{{ $json.userId }}"},
		"sessionTTL":          float64(3600),
		"contextWindowLength": float64(12),
	}
	if !reflect.DeepEqual(redis.Parameters, wantRedis) {
		t.Errorf("Redis parameters = %#v, want %#v", redis.Parameters, wantRedis)
	}

	manager := nodeByName(result.Document, "Chat Memory Manager")
	if manager.Type != n8n.MemoryManagerNodeType || manager.Parameters["mode"] != "load" {
		t.Errorf("manager = %s %#v, want the native manager in n8n's default load mode", manager.Type, manager.Parameters)
	}
	clearing := nodeByName(result.Document, "Clear Redis Memory")
	if clearing.Parameters["mode"] != "delete" || clearing.Parameters["deleteMode"] != "all" {
		t.Errorf("delete manager parameters = %#v", clearing.Parameters)
	}

	// With local credentials attached — an import carries none, as for every
	// node — the whole workflow compiles: none of it is a placeholder.
	document := result.Document
	document.ID = "wf_imported"
	for index, imported := range document.Nodes {
		switch imported.Type {
		case "kilasflow.lmChatOpenAi":
			document.Nodes[index].Credentials = map[string]string{"openAiApi": "cred-openai"}
		case n8n.MemoryPostgresChatNodeType:
			document.Nodes[index].Credentials = map[string]string{"postgres": "cred-pg"}
		case n8n.MemoryRedisChatNodeType:
			document.Nodes[index].Credentials = map[string]string{"redis": "cred-redis"}
		}
	}
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v, want the imported chat memories to activate", err)
	}
}

func TestChatMemoriesRoundTripToN8N(t *testing.T) {
	t.Parallel()

	imported := importFixture(t, chatMemoryFixture)
	exported, err := n8n.Export(imported.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for name, want := range map[string]struct {
		nodeType string
		version  float64
	}{
		"Postgres Chat Memory": {"@n8n/n8n-nodes-langchain.memoryPostgresChat", 1.3},
		"Redis Chat Memory":    {"@n8n/n8n-nodes-langchain.memoryRedisChat", 1.5},
		"Chat Memory Manager":  {"@n8n/n8n-nodes-langchain.memoryManager", 1.1},
	} {
		node := exportedNode(t, exported.Document, name)
		if node.Type != want.nodeType || node.TypeVersion != want.version {
			t.Errorf("%s exported as %s@%v, want %s@%v", name, node.Type, node.TypeVersion, want.nodeType, want.version)
		}
	}

	redis := exportedNode(t, exported.Document, "Redis Chat Memory")
	wantRedis := map[string]any{
		"sessionIdType": "customKey", "sessionKey": "=support-{{ $json.userId }}",
		"sessionTTL": float64(3600), "contextWindowLength": float64(12),
	}
	if !reflect.DeepEqual(redis.Parameters, wantRedis) {
		t.Errorf("Redis export = %#v, want %#v", redis.Parameters, wantRedis)
	}
	postgres := exportedNode(t, exported.Document, "Postgres Chat Memory")
	if postgres.Parameters["tableName"] != "n8n_chat_histories" || postgres.Parameters["sessionIdType"] != "fromInput" {
		t.Errorf("Postgres export = %#v", postgres.Parameters)
	}

	// The memory still reaches both the agent and the manager over ai_memory.
	targets := exported.Document.Connections["Postgres Chat Memory"]["ai_memory"]
	if len(targets) != 1 || len(targets[0]) != 2 {
		t.Fatalf("Postgres Chat Memory connections = %#v, want the agent and the manager", targets)
	}

	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("marshal = %v", err)
	}
	second, err := n8n.Import(encoded, registry(t))
	if err != nil {
		t.Fatalf("re-import error = %v", err)
	}
	for _, name := range []string{"Postgres Chat Memory", "Redis Chat Memory", "Chat Memory Manager", "Clear Redis Memory"} {
		first, again := nodeByName(imported.Document, name), nodeByName(second.Document, name)
		if !reflect.DeepEqual(first.Parameters, again.Parameters) || first.Type != again.Type {
			t.Errorf("%s changed across the round trip: %#v → %#v", name, first.Parameters, again.Parameters)
		}
	}
	for _, issue := range exported.Lossy {
		if strings.Contains(issue.NodeName, "Memory") {
			t.Errorf("export reported %#v for a memory, want it carried whole", issue)
		}
	}
}
