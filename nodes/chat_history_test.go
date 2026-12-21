package nodes_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// historyOf summarises a read conversation as role:content.
func historyOf(messages []webhook.ChatMessage) []string {
	summary := make([]string, 0, len(messages))
	for _, message := range messages {
		summary = append(summary, message.Role+":"+message.Content)
	}
	return summary
}

func chatHistoryRequest(memory map[string]any, sessionID string) webhook.ChatHistoryRequest {
	return webhook.ChatHistoryRequest{
		TenantID: chatMemoryExecution.TenantID, WorkflowID: chatMemoryExecution.WorkflowID,
		Memory: memory, Limit: 200,
		Item: map[string]any{"action": webhook.ChatActionLoad, "sessionId": sessionID},
	}
}

// The conversation a visitor is shown is the one the agent keeps: a Simple
// Memory whose key reads the chat's sessionId, written through the same
// binding the agent and the Chat Memory Manager use (its per-node suffix
// included), reads back for that visitor and no other.
func TestAChatReadsTheConversationItsMemoryKeeps(t *testing.T) {
	t.Parallel()
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	parameters := map[string]any{
		"sessionIdType": "fromInput",
		"sessionKey":    map[string]any{"mode": "expression", "value": "{{ $json.sessionId }}"},
	}
	manager := nodes.NewMemoryManagerExecutor(memory, sqlGuard(), localPolicy())
	mustRunManager(t, manager, map[string]any{"kind": "memory", "nodeName": "Simple Memory", "parameters": parameters},
		insertMessages("insert", [2]string{"user", "Do you ship to Bali?"}, [2]string{"system", "be brief"}, [2]string{"ai", "Yes, in three days."}),
		nil, workflow.Item{JSON: map[string]any{"sessionId": "visitor-1"}})

	reader := nodes.NewChatHistoryReader(memory, sqlGuard(), localPolicy(), nil)
	carried := map[string]any{"id": "memory", "name": "Simple Memory", "type": nodes.MemoryNodeType, "parameters": parameters}
	messages, err := reader.ChatHistory(context.Background(), chatHistoryRequest(carried, "visitor-1"))
	if err != nil {
		t.Fatalf("ChatHistory() error = %v", err)
	}
	if got, want := historyOf(messages), []string{"human:Do you ship to Bali?", "ai:Yes, in three days."}; !reflect.DeepEqual(got, want) {
		t.Errorf("history = %v, want %v (the system prompt is not part of the conversation)", got, want)
	}

	for name, request := range map[string]webhook.ChatHistoryRequest{
		"another visitor": chatHistoryRequest(carried, "visitor-2"),
		"another workflow": func() webhook.ChatHistoryRequest {
			request := chatHistoryRequest(carried, "visitor-1")
			request.WorkflowID = "wf-other"
			return request
		}(),
		"another tenant": func() webhook.ChatHistoryRequest {
			request := chatHistoryRequest(carried, "visitor-1")
			request.TenantID = "tenant-b"
			return request
		}(),
		"a memory node of another name": func() webhook.ChatHistoryRequest {
			renamed := map[string]any{"name": "Other Memory", "type": nodes.MemoryNodeType, "parameters": parameters}
			return chatHistoryRequest(renamed, "visitor-1")
		}(),
	} {
		if messages, err := reader.ChatHistory(context.Background(), request); err != nil || len(messages) != 0 {
			t.Errorf("%s read %v (%v), want nothing", name, historyOf(messages), err)
		}
	}
}

// What a run says, and only that: tool calls, tool results, system prompts
// and an answer turn with no text are left out, and the newest messages are
// kept within the limit.
func TestAChatHistoryShowsOnlyWhatWasSaid(t *testing.T) {
	t.Parallel()
	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatalf("NewBufferMemory() error = %v", err)
	}
	session := ai.SessionKey{TenantID: chatMemoryExecution.TenantID, WorkflowID: chatMemoryExecution.WorkflowID, SessionID: "fixed"}
	if err := memory.Append(context.Background(), session, []ai.Message{
		{Role: ai.RoleUser, Content: "weather in Ubud?"},
		{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{ID: "call-1", Name: "weather"}}},
		{Role: ai.RoleTool, ToolCallID: "call-1", Name: "weather", Content: `{"temp":29}`},
		{Role: ai.RoleAssistant, Content: "29 degrees and sunny."},
		{Role: ai.RoleUser, Content: "thanks"},
		{Role: ai.RoleAssistant, Content: "Any time."},
	}); err != nil {
		t.Fatalf("Append() error = %v", err)
	}
	reader := nodes.NewChatHistoryReader(memory, sqlGuard(), localPolicy(), nil)
	carried := map[string]any{"name": "Memory", "type": nodes.MemoryNodeType, "parameters": map[string]any{"sessionIdType": "customKey", "sessionKey": "fixed"}}

	messages, err := reader.ChatHistory(context.Background(), chatHistoryRequest(carried, "ignored"))
	if err != nil {
		t.Fatalf("ChatHistory() error = %v", err)
	}
	want := []string{"human:weather in Ubud?", "ai:29 degrees and sunny.", "human:thanks", "ai:Any time."}
	if got := historyOf(messages); !reflect.DeepEqual(got, want) {
		t.Errorf("history = %v, want %v", got, want)
	}

	limited := chatHistoryRequest(carried, "ignored")
	limited.Limit = 2
	messages, err = reader.ChatHistory(context.Background(), limited)
	if err != nil {
		t.Fatalf("ChatHistory() error = %v", err)
	}
	if got := historyOf(messages); !reflect.DeepEqual(got, want[2:]) {
		t.Errorf("limited history = %v, want the newest two %v", got, want[2:])
	}
}

// A Redis Chat Memory is read with the chat's own tenant's credential, as the
// run would read it; a conversation n8n wrote there reads the same, and a
// tenant whose resolver does not hold the credential reads nothing.
func TestAChatReadsAnExternalMemoryWithItsTenantsCredential(t *testing.T) {
	t.Parallel()
	server := redistest.Start(t)
	server.Put("visitor-7", []string{
		`{"type":"ai","data":{"content":"Hello Ada","tool_calls":[],"invalid_tool_calls":[],"additional_kwargs":{},"response_metadata":{}}}`,
		`{"type":"tool","data":{"content":"lookup result","tool_call_id":"t1"}}`,
		`{"type":"human","data":{"content":"I am Ada","additional_kwargs":{},"response_metadata":{}}}`,
	})
	carried := map[string]any{
		"name": "Redis Chat Memory", "type": nodes.MemoryRedisChatNodeType,
		"parameters": map[string]any{
			"sessionIdType": "fromInput",
			"sessionKey":    map[string]any{"mode": "expression", "value": "{{ $json.sessionId }}"},
		},
		"credentials": map[string]any{nodes.RedisCredentialType: "cred-redis"},
	}
	owners := redisChatCredentials(server)
	reader := nodes.NewChatHistoryReader(nil, sqlGuard(), redisPolicy(server), func(tenant repository.TenantScope) engine.CredentialResolver {
		if tenant.ID != chatMemoryExecution.TenantID {
			return credentialMap{}
		}
		return owners
	})

	messages, err := reader.ChatHistory(context.Background(), chatHistoryRequest(carried, "visitor-7"))
	if err != nil {
		t.Fatalf("ChatHistory() error = %v", err)
	}
	if got, want := historyOf(messages), []string{"human:I am Ada", "ai:Hello Ada"}; !reflect.DeepEqual(got, want) {
		t.Errorf("history = %v, want %v", got, want)
	}

	foreign := chatHistoryRequest(carried, "visitor-7")
	foreign.TenantID = "tenant-b"
	if messages, err := reader.ChatHistory(context.Background(), foreign); err == nil {
		t.Errorf("another tenant read %v through a credential it does not hold", historyOf(messages))
	}
}

// A memory a chat cannot read is named, and a deployment that keeps no Simple
// Memory conversations has none to show.
func TestAChatHistoryOfAnUnreadableMemory(t *testing.T) {
	t.Parallel()
	reader := nodes.NewChatHistoryReader(nil, sqlGuard(), localPolicy(), nil)
	if _, err := reader.ChatHistory(context.Background(), chatHistoryRequest(map[string]any{"name": "Vectors", "type": nodes.VectorStoreNodeType}, "s")); err == nil ||
		!strings.Contains(err.Error(), "Vectors") {
		t.Errorf("error = %v, want the node named", err)
	}
	simple := map[string]any{"name": "Memory", "type": nodes.MemoryNodeType, "parameters": map[string]any{"sessionIdType": "customKey", "sessionKey": "k"}}
	if messages, err := reader.ChatHistory(context.Background(), chatHistoryRequest(simple, "s")); err != nil || len(messages) != 0 {
		t.Errorf("with no Simple Memory store: %v, %v; want nothing", messages, err)
	}
}

// redisHistoryMemory is a Redis Chat Memory as a chat carries it, keyed by
// the visitor's session id.
func redisHistoryMemory() map[string]any {
	return map[string]any{
		"name": "Redis Chat Memory", "type": nodes.MemoryRedisChatNodeType,
		"parameters": map[string]any{
			"sessionIdType": "fromInput",
			"sessionKey":    map[string]any{"mode": "expression", "value": "{{ $json.sessionId }}"},
		},
		"credentials": map[string]any{nodes.RedisCredentialType: "cred-redis"},
	}
}

// A visitor names the Redis key a chat reads, so the read must not tell keys
// apart: a key holding another type (WRONGTYPE) and a list whose entries are
// not stored chat messages read as no conversation, exactly as a missing key
// does, never as an error the boundary would answer 500 to.
func TestAChatHistoryFromRedisIsNoOracle(t *testing.T) {
	t.Parallel()
	read := func(t *testing.T, server *redistest.Server, sessionID string) []webhook.ChatMessage {
		t.Helper()
		reader := nodes.NewChatHistoryReader(nil, sqlGuard(), redisPolicy(server), func(repository.TenantScope) engine.CredentialResolver {
			return redisChatCredentials(server)
		})
		messages, err := reader.ChatHistory(context.Background(), chatHistoryRequest(redisHistoryMemory(), sessionID))
		if err != nil {
			t.Fatalf("ChatHistory(%q) error = %v, want an empty conversation", sessionID, err)
		}
		return messages
	}
	t.Run("a key of another type", func(t *testing.T) {
		t.Parallel()
		server := redistest.Start(t)
		server.AnswerRaw("LRANGE", "-WRONGTYPE Operation against a key holding the wrong kind of value\r\n")
		if messages := read(t, server, "session:profile"); len(messages) != 0 {
			t.Errorf("history = %v, want none", historyOf(messages))
		}
	})
	t.Run("a list that is not a conversation", func(t *testing.T) {
		t.Parallel()
		server := redistest.Start(t)
		server.Put("queue:jobs", []string{"job-1", `{"id":7}`, `{"type":"human"}`, "not json"})
		// Not even an empty message: one would tell this key from a missing
		// one.
		if messages := read(t, server, "queue:jobs"); len(messages) != 0 {
			t.Errorf("history = %v, want none from a foreign list", historyOf(messages))
		}
	})
	t.Run("a missing key", func(t *testing.T) {
		t.Parallel()
		if messages := read(t, redistest.Start(t), "nobody"); len(messages) != 0 {
			t.Errorf("history = %v, want none", historyOf(messages))
		}
	})
}
