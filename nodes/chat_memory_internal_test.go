package nodes

// FEAT-mj2nek review: how a Postgres or Redis Chat Memory descriptor binds to
// a store, checked below the wire so it holds without a live PostgreSQL.

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func bindExternalMemory(t *testing.T, backend string, parameters map[string]any) memoryBinding {
	t.Helper()
	descriptor := map[string]any{
		"kind": "memory", "backend": backend, "nodeName": "Chat Memory",
		"credentialId": "cred", "parameters": parameters,
	}
	request := engine.Request{Execution: engine.ExecutionContext{TenantID: "tenant-a", WorkflowID: "wf-1"}}
	item := workflow.Item{JSON: map[string]any{"sessionId": "chat-1", "window": float64(1e9)}}
	binding, ok, err := memorySources{}.bind("AI Agent", descriptor, item, workflow.NodeInput{}, request, 0)
	if err != nil {
		t.Fatalf("bind() error = %v", err)
	}
	if !ok {
		t.Fatal("bind() bound nothing")
	}
	return binding
}

// n8n's table name reaches PostgreSQL unquoted, so a mixed-case name is the
// lower-case table there. Quoting it as written would address a different
// table, and the conversations n8n kept would not carry over.
func TestPostgresChatMemoryFoldsTheTableNameAsPostgresDoesForN8n(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Chat_Histories", "CHAT_HISTORIES", " chat_histories "} {
		binding := bindExternalMemory(t, memoryBackendPostgresChat, map[string]any{
			"sessionIdType": "customKey", "sessionKey": "chat-1", "tableName": name,
		})
		memory, ok := binding.memory.(*postgresChatMemory)
		if !ok {
			t.Fatalf("bound %T, want the Postgres chat memory", binding.memory)
		}
		if memory.table != "chat_histories" {
			t.Errorf("tableName %q addresses %q, want chat_histories", name, memory.table)
		}
	}
}

// contextWindowLength may be an expression over the incoming item, so the
// caller of a webhook could otherwise pick how many rows each turn buffers.
func TestExternalChatMemoryWindowIsBounded(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		window any
		want   int
	}{
		{"from the item", map[string]any{"mode": "expression", "value": "{{ $json.window }}"}, managerReadCeiling},
		{"far past an int", float64(1e300), managerReadCeiling},
		{"at the bound", float64(maxChatMemoryWindow), managerReadCeiling},
		{"an ordinary window", float64(7), 14},
		{"unset", nil, defaultChatMemoryWindow * 2},
		{"below one", float64(0.5), defaultChatMemoryWindow * 2},
		{"negative", float64(-3), defaultChatMemoryWindow * 2},
	}
	for _, backend := range []string{memoryBackendPostgresChat, memoryBackendRedisChat} {
		for _, tc := range cases {
			parameters := map[string]any{"sessionIdType": "customKey", "sessionKey": "chat-1"}
			if tc.window != nil {
				parameters["contextWindowLength"] = tc.window
			}
			binding := bindExternalMemory(t, backend, parameters)
			if binding.policy.MaxMessages != tc.want {
				t.Errorf("%s, %s: MaxMessages = %d, want %d", backend, tc.name, binding.policy.MaxMessages, tc.want)
			}
		}
	}
}

func TestChatHistoryReadLimit(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ asked, want int }{
		{0, defaultChatMemoryWindow * 2},
		{-1, defaultChatMemoryWindow * 2},
		{1, 1},
		{managerReadCeiling, managerReadCeiling},
		{managerReadCeiling + 1, managerReadCeiling},
		{1 << 40, managerReadCeiling},
	} {
		if got := chatHistoryReadLimit(ai.Retention{MaxMessages: tc.asked}); got != tc.want {
			t.Errorf("chatHistoryReadLimit(%d) = %d, want %d", tc.asked, got, tc.want)
		}
	}
}
