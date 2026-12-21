package nodes

import (
	"context"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ChatHistoryReader reads a public chat's earlier messages from the memory
// wired into its trigger, for a returning visitor, with no run.
//
// It is built over the same pieces the agent and the Chat Memory Manager use —
// the deployment's Simple Memory store, the outbound guards a customer's
// database or Redis is reached through, and a credential resolver confined
// to the chat's own tenant — and it resolves the memory as a run does: the
// same descriptor and the same session key rules (Simple Memory's per-node
// suffix included), with key expressions evaluated over the trigger item the
// run would start with. What it cannot give an expression is what only a run
// has: there is no execution (no $execution.id or mode), no other node has
// run (no $('Name') or $node output), and nothing the workflow computes
// exists yet. A session key read from the trigger item ($json.sessionId,
// $json.user.id) therefore resolves as in the run; one that reads anything
// else does not, and the chat shows that key's conversation, not the
// agent's. Nothing another tenant's credential or session could name is
// reached either way.
type ChatHistoryReader struct {
	sources     memorySources
	credentials func(repository.TenantScope) engine.CredentialResolver
}

var _ webhook.ChatHistory = (*ChatHistoryReader)(nil)

// NewChatHistoryReader builds the reader. credentials returns a resolver
// confined to one tenant (engine.NewTenantCredentials over the credential
// store); nil leaves the external memories unreadable, as a run without
// credentials would find them.
func NewChatHistoryReader(builtin ai.Memory, guard sqlnode.Guard, policy safehttp.Policy, credentials func(repository.TenantScope) engine.CredentialResolver) *ChatHistoryReader {
	return &ChatHistoryReader{
		sources:     memorySources{builtin: builtin, sqlGuard: guard, policy: policy},
		credentials: credentials,
	}
}

// ChatHistory implements webhook.ChatHistory.
//
// The messages come back oldest first, the newest request.Limit of them, as
// a visitor reads a conversation. Only what was said is returned: the human
// turns and the agent's answers. A tool call, a tool's result and a system
// prompt are how the agent reached an answer, not part of the conversation,
// and an answer turn with no text (one that only asked for tools) is left out
// with them.
func (reader *ChatHistoryReader) ChatHistory(ctx context.Context, request webhook.ChatHistoryRequest) ([]webhook.ChatMessage, error) {
	descriptor, name, err := chatMemoryDescriptor(request.Memory)
	if err != nil {
		return nil, err
	}
	tenant := repository.TenantScope{ID: request.TenantID}
	run := engine.Request{
		Input:     workflow.Item{JSON: request.Item},
		Execution: engine.ExecutionContext{TenantID: request.TenantID, WorkflowID: request.WorkflowID},
	}
	if reader.credentials != nil {
		run.Credentials = reader.credentials(tenant)
	}
	binding, kept, err := reader.sources.bind(name, descriptor, run.Input, nil, run, 0)
	if err != nil {
		return nil, err
	}
	if !kept {
		// This deployment keeps no Simple Memory conversations, so there is
		// none to show: the agent would have answered statelessly too.
		return nil, nil
	}
	if !binding.session.Valid() {
		return nil, fmt.Errorf("memory node %q: the conversation needs a tenant, a workflow and a session", name)
	}

	// The memory's own age bound still applies — a conversation it has let
	// lapse is not brought back for a visitor — but its message window does
	// not: that is how much an agent is given, and a visitor sees the
	// conversation up to the chat's own bound.
	retention := binding.policy
	retention.MaxMessages = request.Limit
	var stored []ai.Message
	switch memory := binding.memory.(type) {
	case chatHistorySource:
		// A customer's database or Redis: read without creating anything,
		// and without telling a missing table or a key of another type from
		// an empty conversation.
		stored, err = memory.ReadHistory(ctx, binding.session, retention)
	case ai.PolicyMemory:
		stored, err = memory.LoadWithPolicy(ctx, binding.session, retention)
	default:
		stored, err = memory.Load(ctx, binding.session)
	}
	if err != nil {
		return nil, fmt.Errorf("memory node %q: %w", name, err)
	}
	messages := make([]webhook.ChatMessage, 0, len(stored))
	for _, message := range stored {
		// An entry with no text is dropped, whoever it claims to be from: a
		// visitor has nothing to read in it, and showing it would tell a
		// foreign list (a `{"type":"human"}` that some other program wrote
		// under the key the visitor named) from a missing key.
		if strings.TrimSpace(message.Content) == "" {
			continue
		}
		switch message.Role {
		case ai.RoleUser:
			messages = append(messages, webhook.ChatMessage{Role: webhook.ChatRoleHuman, Content: message.Content})
		case ai.RoleAssistant:
			messages = append(messages, webhook.ChatMessage{Role: webhook.ChatRoleAI, Content: message.Content})
		}
	}
	if request.Limit > 0 && len(messages) > request.Limit {
		messages = messages[len(messages)-request.Limit:]
	}
	return messages, nil
}

// chatMemoryDescriptor rebuilds, from the memory node the binding carries,
// the descriptor that node's own executor emits in a run, and returns the
// node's name with it. One function per memory type would drift from the
// executors; this one reads the same fields they write.
func chatMemoryDescriptor(memory map[string]any) (map[string]any, string, error) {
	nodeType, _ := memory["type"].(string)
	name, _ := memory["name"].(string)
	parameters, _ := memory["parameters"].(map[string]any)
	credentials, _ := memory["credentials"].(map[string]any)
	credential := func(credentialType string) string {
		id, _ := credentials[credentialType].(string)
		return strings.TrimSpace(id)
	}
	descriptor := map[string]any{"kind": "memory", "nodeName": name, "parameters": parameters}
	switch nodeType {
	case MemoryNodeType:
	case MemoryPostgresChatNodeType:
		descriptor["backend"] = memoryBackendPostgresChat
		descriptor["credentialId"] = credential("postgres")
	case MemoryRedisChatNodeType:
		descriptor["backend"] = memoryBackendRedisChat
		descriptor["credentialId"] = credential(RedisCredentialType)
	default:
		return nil, "", fmt.Errorf("memory node %q is a %s, which a chat cannot read earlier messages from", name, nodeType)
	}
	return descriptor, name, nil
}
