package nodes

// The memories an AI Agent can keep a conversation in, beside Simple Memory:
// Postgres Chat Memory and Redis Chat Memory over a database the customer
// owns, in the shapes n8n and LangChain write, and the Chat Memory Manager,
// which reads and edits any of them directly.
//
// The two external memories are compatible with n8n's on purpose. A workflow
// moved from n8n keeps reading the conversations its users already had, and a
// workflow moved back finds what this server wrote: the table, the list key
// and every stored message are the ones LangChain's PostgresChatMessageHistory
// and RedisChatMessageHistory use. That is also why their session key is the
// key exactly as resolved, without the node-name suffix Simple Memory's
// fromInput mode adds: n8n has no such suffix, and a suffixed key is a
// conversation n8n would never find.
//
// Tenant isolation comes from the credential. The connection is opened with a
// credential the execution's own tenant resolves, through the deployment's
// outbound guard scoped to that tenant, so one tenant's workflow reaches only
// the database or Redis its own credential names.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	MemoryPostgresChatExecutorID = "core.memoryPostgresChat"
	MemoryPostgresChatNodeType   = "kilasflow.memoryPostgresChat"
	MemoryRedisChatExecutorID    = "core.memoryRedisChat"
	MemoryRedisChatNodeType      = "kilasflow.memoryRedisChat"
	MemoryManagerExecutorID      = "core.memoryManager"
	MemoryManagerNodeType        = "kilasflow.memoryManager"
)

// The backends a memory descriptor names. Simple Memory's descriptor names
// none, which is how a descriptor written before this field existed still
// reads.
const (
	memoryBackendPostgresChat = "postgresChat"
	memoryBackendRedisChat    = "redisChat"
)

// DefaultChatHistoryTable is the table a Postgres Chat Memory that names none
// keeps its conversations in, which is n8n's own name for it. It cannot change:
// a stored or imported node without the value has conversations there.
const DefaultChatHistoryTable = "n8n_chat_histories"

// newChatHistoryTable is the table a newly added node is given. It is stored
// in the node, so what a node that stores nothing reads is unaffected.
const newChatHistoryTable = "kilasflow_chat_histories"

// defaultChatMemoryWindow is n8n's contextWindowLength default: five
// interactions, a human turn and an AI turn each.
const defaultChatMemoryWindow = 5

// managerReadCeiling bounds how many turns the Chat Memory Manager reads back
// from one session. A memory node's own window is far below it; a table that
// n8n filled for years is not, and one item per turn would be an execution
// record nobody can open.
const managerReadCeiling = 10000

// maxChatMemoryWindow bounds contextWindowLength, in interactions. The
// parameter may be an expression over the incoming item, so without a bound
// whoever calls the workflow's webhook would choose how many rows of the
// customer's database or Redis list this server buffers per turn, past the
// deployment's SQL row ceiling. Two messages per interaction keeps the read
// at the manager's own ceiling.
const maxChatMemoryWindow = managerReadCeiling / 2

// sessionKeyDescription is the Session key's text in every memory node.
const sessionKeyDescription = "Identifies the conversation. Supports expressions, for example {{ $json.sessionId }}. " +
	"It can have a text in front: wa-{{ $json.phone }}. The step fails when the phone is missing, so that people without one don't share a conversation."

const sharedSessionBefore = "With a text in front of an expression that comes to nothing, everyone without a value shares one conversation. " +
	"So do two memory nodes whose names are as long as each other and not in Latin letters."

// memorySessionParameters are the session-key fields every memory shares, in
// n8n's names, so a key travels across an import unchanged.
func memorySessionParameters() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			Key: "sessionIdType", Label: "Session ID", Kind: node.PropertyOptions, Default: sessionIDTypeFromInput,
			Options: []node.PropertyOption{
				{Label: "Connected Chat Trigger node", Value: sessionIDTypeFromInput},
				{Label: "Define below", Value: sessionIDTypeCustomKey},
			},
			Description: "Take the session key from the incoming item, or define it with an expression.",
		},
		{
			Key: "sessionKey", Label: "Session key", Kind: node.PropertyString,
			Description: sessionKeyDescription,
			Default:     map[string]any{"mode": "expression", "value": "{{ $json.sessionId }}"},
		},
	}
}

func contextWindowParameter() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "contextWindowLength", Label: "Context window length", Kind: node.PropertyNumber, Default: float64(defaultChatMemoryWindow),
		Description: "How many past interactions the agent is given. One interaction is a question and its answer, so 5 sends the last ten messages. At most 5000. Older messages stay stored.",
	}
}

func memoryPostgresChatNode() node.Definition {
	parameters := append(memorySessionParameters(),
		node.PropertyDefinition{
			Key: "tableName", Label: "Table name", Kind: node.PropertyString, Default: DefaultChatHistoryTable, Initial: newChatHistoryTable,
			Description: "Created if it does not exist, with the columns n8n uses (id serial, session_id, message jsonb). To go on with conversations n8n kept, name its table here: n8n_chat_histories unless you changed it. Read in lower case, as PostgreSQL reads an unquoted name.",
		},
		contextWindowParameter(),
	)
	return node.Definition{
		Type:           MemoryPostgresChatNodeType,
		Version:        workflow.V(1),
		DisplayName:    "Postgres Chat Memory",
		Description:    "Keeps an AI Agent's conversation in a PostgreSQL database you own, in the table n8n uses.",
		Category:       "AI",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: "builtin:database-backup"},
		IconColor:      "#336791",
		Credentials:    []node.CredentialRequirement{{Type: "postgres", Required: true}},
		Outputs:        []workflow.Port{{Name: "memory", Kind: workflow.ConnectionMemory}},
		Parameters:     parameters,
		SharedSettings: settingsSince020(sharedSessionBefore),
		ExecutorID:     MemoryPostgresChatExecutorID,
		Validate:       validateMemoryPostgresChat,
		ValidateNew:    checkMemoryNumbers,
		Codex:          memoryCodex(),
	}
}

func memoryRedisChatNode() node.Definition {
	session := memorySessionParameters()
	// The key is the Redis key itself, as n8n and LangChain write it, so the
	// only place a namespace can go is the key's own expression.
	session[1].Description = "Identifies the conversation, and is the Redis key itself, with no prefix added. Supports expressions. In a Redis shared with other tenants or applications, give each tenant its own credential and database, and prefix the key here: myapp:chat:{{ $json.sessionId }}. " +
		"The step fails when the session ID is missing, so that people without one don't share a conversation."
	parameters := append(session,
		node.PropertyDefinition{
			Key: "sessionTTL", Label: "Session time to live (seconds)", Kind: node.PropertyNumber, Default: float64(0),
			Description: "How long Redis keeps a conversation after its last message. 0 keeps it until it is deleted.",
		},
		contextWindowParameter(),
	)
	return node.Definition{
		Type:           MemoryRedisChatNodeType,
		Version:        workflow.V(1),
		DisplayName:    "Redis Chat Memory",
		Description:    "Keeps an AI Agent's conversation in a Redis server you own, under the list key n8n uses.",
		Category:       "AI",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: "builtin:cylinder"},
		IconColor:      "#dc382d",
		Credentials:    []node.CredentialRequirement{{Type: RedisCredentialType, Required: true}},
		Outputs:        []workflow.Port{{Name: "memory", Kind: workflow.ConnectionMemory}},
		Parameters:     parameters,
		SharedSettings: settingsSince020(sharedSessionBefore),
		ExecutorID:     MemoryRedisChatExecutorID,
		Validate:       validateMemoryRedisChat,
		ValidateNew:    checkMemoryNumbers,
		Codex:          memoryCodex(),
	}
}

func memoryCodex() *node.NodeCodex {
	return &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Memory"}}}
}

// The Chat Memory Manager's modes and sub-modes, under n8n's values.
const (
	memoryManagerLoad   = "load"
	memoryManagerInsert = "insert"
	memoryManagerDelete = "delete"

	memoryInsertAppend   = "insert"
	memoryInsertOverride = "override"

	memoryDeleteLastN = "lastN"
	memoryDeleteAll   = "all"
)

func memoryManagerNode() node.Definition {
	return node.Definition{
		Type:        MemoryManagerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Chat Memory Manager",
		Description: "Reads, adds or deletes the messages of a conversation in the memory connected to it.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:history"},
		IconColor:   "#a855f7",
		Inputs: []workflow.Port{
			{Name: "main", Kind: workflow.ConnectionMain},
			{
				Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory,
				Required: true, MaxConnections: 1,
			},
		},
		Outputs: mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "mode", Label: "Operation", Kind: node.PropertyOptions, Default: memoryManagerLoad,
				Options: []node.PropertyOption{
					{Label: "Get many messages", Value: memoryManagerLoad},
					{Label: "Insert messages", Value: memoryManagerInsert},
					{Label: "Delete messages", Value: memoryManagerDelete},
				},
			},
			{
				Key: "insertMode", Label: "Insert mode", Kind: node.PropertyOptions, Default: memoryInsertAppend,
				Options: []node.PropertyOption{
					{Label: "Insert messages", Value: memoryInsertAppend},
					{Label: "Override all messages", Value: memoryInsertOverride},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerInsert}},
			},
			{
				Key: "messages", Label: "Chat messages", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add message"},
				Description: "The messages to add, oldest first.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerInsert}},
				Groups: []node.PropertyGroup{{
					Key: "messageValues", Label: "Message",
					Fields: []node.PropertyDefinition{
						{
							Key: "type", Label: "Type", Kind: node.PropertyOptions, Default: "system",
							Options: []node.PropertyOption{
								{Label: "AI", Value: "ai"},
								{Label: "System", Value: "system"},
								{Label: "User", Value: "user"},
							},
						},
						{Key: "message", Label: "Message", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}, Required: true},
						{
							Key: "hideFromUI", Label: "Hide message in chat", Kind: node.PropertyBoolean, Default: false,
							Description: "Kept for n8n workflows. This server stores the message either way.",
						},
					},
				}},
			},
			{
				Key: "deleteMode", Label: "Delete mode", Kind: node.PropertyOptions, Default: memoryDeleteLastN,
				Options: []node.PropertyOption{
					{Label: "Last N", Value: memoryDeleteLastN},
					{Label: "All messages", Value: memoryDeleteAll},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerDelete}},
			},
			{
				Key: "lastMessagesCount", Label: "Messages count", Kind: node.PropertyNumber, Default: float64(2),
				Description: "How many of the newest messages to delete.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerDelete}, {Key: "deleteMode", Equals: memoryDeleteLastN}},
			},
			{
				Key: "simplifyOutput", Label: "Simplify output", Kind: node.PropertyBoolean, Default: true,
				Description: "One {human, ai} object per exchange rather than each stored message in LangChain's serialised form.",
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerLoad}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "mode", Equals: memoryManagerLoad}},
				Fields: []node.PropertyDefinition{
					{
						Key: "groupMessages", Label: "Group messages", Kind: node.PropertyBoolean, Default: true,
						Description: "Return the conversation as one item's messages list rather than one item per entry.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     MemoryManagerExecutorID,
		Validate:       validateMemoryManager,
		ValidateNew:    checkMemoryManager,
		// One operation per batch, on the first item, as n8n's node runs:
		// split into one-item calls it would repeat an insert per item.
		WholeBatch: true,
		Codex:      &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Miscellaneous"}}},
	}
}

func validateMemoryPostgresChat(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials["postgres"]) == "" {
		return fmt.Errorf("a postgres credential pointing at the database that keeps the conversations is required")
	}
	if err := validateSQLIdentifier(textValue(n.Parameters["tableName"], DefaultChatHistoryTable), "tableName"); err != nil {
		return err
	}
	return validateExternalMemorySession(n)
}

func validateMemoryRedisChat(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials[RedisCredentialType]) == "" {
		return fmt.Errorf("a redis credential pointing at the server that keeps the conversations is required")
	}
	if ttl, ok := n.Parameters["sessionTTL"].(float64); ok && ttl < 0 {
		return fmt.Errorf("sessionTTL must not be negative")
	}
	return validateExternalMemorySession(n)
}

func validateExternalMemorySession(n workflow.Node) error {
	switch statementText(n.Parameters, "sessionIdType") {
	case "", sessionIDTypeFromInput, sessionIDTypeCustomKey, "expression":
	default:
		return fmt.Errorf("sessionIdType must be %q or %q", sessionIDTypeFromInput, sessionIDTypeCustomKey)
	}
	if statementText(n.Parameters, "sessionIdType") == sessionIDTypeCustomKey && statementText(n.Parameters, "sessionKey") == "" {
		return fmt.Errorf("sessionKey is required")
	}
	if length, ok := n.Parameters["contextWindowLength"].(float64); ok && length < 1 {
		return fmt.Errorf("contextWindowLength must be at least 1")
	}
	return nil
}

func validateMemoryManager(n workflow.Node) error {
	switch statementText(n.Parameters, "mode") {
	case "", memoryManagerLoad, memoryManagerInsert, memoryManagerDelete, "expression":
	default:
		return fmt.Errorf("mode must be %q, %q or %q", memoryManagerLoad, memoryManagerInsert, memoryManagerDelete)
	}
	return nil
}

// checkMemoryManager refuses what the manager reads as another value: an
// unknown insert or delete mode as the first one, and a count of nothing.
func checkMemoryManager(n workflow.Node) error {
	switch mode := statementText(n.Parameters, "mode"); mode {
	case memoryManagerInsert:
		switch insert := statementText(n.Parameters, "insertMode"); insert {
		case "", memoryInsertAppend, memoryInsertOverride, "expression":
		default:
			return fmt.Errorf("insertMode must be %q or %q, got %q", memoryInsertAppend, memoryInsertOverride, insert)
		}
	case memoryManagerDelete:
		switch remove := statementText(n.Parameters, "deleteMode"); remove {
		case "", memoryDeleteLastN:
			if count := n.Parameters["lastMessagesCount"]; !unwritten(count) {
				_, err := wholeInRange(count, "lastMessagesCount", 1, math.MaxInt32)
				return err
			}
		case memoryDeleteAll, "expression":
		default:
			return fmt.Errorf("deleteMode must be %q or %q, got %q", memoryDeleteLastN, memoryDeleteAll, remove)
		}
	}
	return nil
}

// executeExternalMemory emits a memory descriptor naming its backend and the
// credential it connects with. Like Simple Memory's, it carries the raw
// parameters: the session key is resolved against the item the agent is
// answering, which does not exist yet when this node runs.
func executeExternalMemory(backend, credentialType string) engine.ExecutorFunc {
	return func(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parameters := make(map[string]any, len(ir.Parameters))
		for key, value := range ir.Parameters {
			parameters[key] = value
		}
		return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
			"kind":         "memory",
			"backend":      backend,
			"nodeName":     ir.Name,
			"parameters":   parameters,
			"credentialId": strings.TrimSpace(ir.Credentials[credentialType]),
			sharedKeyKey:   workflow.KeepsOldResults(ir.Settings),
		}}}}}, nil
	}
}

// sharedKeyKey marks the descriptor of a memory node that was saved when a session key whose
// expression came to nothing was still taken.
const sharedKeyKey = "sharedKey"

// refuseSharedSession is refuseSharedKey for the session key of a memory node.
func refuseSharedSession(descriptor, raw, resolved map[string]any, context expression.Context) error {
	if kept, _ := descriptor[sharedKeyKey].(bool); kept {
		return nil
	}
	return refuseSharedKey(raw["sessionKey"], strings.TrimSpace(textValue(resolved["sessionKey"], "")), "Session key", context)
}

// memorySources is what turning a memory descriptor into a store needs: the
// deployment's own store for Simple Memory, and the outbound guards a
// customer's database or Redis is reached through.
type memorySources struct {
	builtin  ai.Memory
	sqlGuard sqlnode.Guard
	policy   safehttp.Policy
}

// memoryBinding is one item's conversation: the store, the key, and the
// bounds the memory node declared.
type memoryBinding struct {
	memory  ai.Memory
	session ai.SessionKey
	policy  ai.Retention
}

// bind resolves a memory descriptor against the item being answered. ok is
// false when the descriptor is Simple Memory and this deployment has no store
// for it, which leaves an agent stateless, as it always has.
func (sources memorySources) bind(owner string, descriptor map[string]any, item workflow.Item, input workflow.NodeInput, request engine.Request, index int) (memoryBinding, bool, error) {
	backend := textValue(descriptor["backend"], "")
	session := ai.SessionKey{TenantID: request.Execution.TenantID, WorkflowID: request.Execution.WorkflowID}
	if backend == "" {
		if sources.builtin == nil {
			return memoryBinding{}, false, nil
		}
		sessionID, policy, err := resolveMemorySession(owner, descriptor, item, input, request, index)
		if err != nil {
			return memoryBinding{}, false, err
		}
		session.SessionID = sessionID
		return memoryBinding{memory: sources.builtin, session: session, policy: policy}, true, nil
	}

	raw, _ := descriptor["parameters"].(map[string]any)
	context := expressionContext(item, input, request, index)
	resolved, err := expression.Resolve(raw, context)
	if err != nil {
		return memoryBinding{}, false, err
	}
	memoryNode := textValue(descriptor["nodeName"], owner)
	if err := refuseSharedSession(descriptor, raw, resolved, context); err != nil {
		return memoryBinding{}, false, fmt.Errorf("memory node %q: %w", memoryNode, err)
	}
	key := strings.TrimSpace(textValue(resolved["sessionKey"], ""))
	if key == "" && textValue(resolved["sessionIdType"], sessionIDTypeFromInput) == sessionIDTypeFromInput {
		// n8n's fromInput reads the chat trigger's sessionId; a workflow
		// saved without the key's default still means that.
		key = strings.TrimSpace(textValue(item.JSON["sessionId"], ""))
	}
	if key == "" {
		return memoryBinding{}, false, fmt.Errorf("memory node %q: sessionKey resolved to an empty value", memoryNode)
	}
	session.SessionID = key
	window := defaultChatMemoryWindow
	// Compared as a number before it becomes an int: a huge float converts
	// to an undefined int, and doubled below it can overflow.
	if length := numberValue(resolved["contextWindowLength"]); length >= 1 {
		window = int(min(length, maxChatMemoryWindow))
	}
	// n8n counts interactions, a human and an AI turn each, and so do these
	// nodes, which keep n8n's parameter.
	policy := ai.Retention{MaxMessages: window * 2}
	credentialID := textValue(descriptor["credentialId"], "")
	if credentialID == "" {
		return memoryBinding{}, false, fmt.Errorf("memory node %q has no credential", memoryNode)
	}

	switch backend {
	case memoryBackendPostgresChat:
		table := strings.TrimSpace(textValue(resolved["tableName"], DefaultChatHistoryTable))
		if err := validateSQLIdentifier(table, "tableName"); err != nil {
			return memoryBinding{}, false, fmt.Errorf("memory node %q: %w", memoryNode, err)
		}
		// LangChain writes the name unquoted, so PostgreSQL folds it to lower
		// case; quoted as written, "Chat_Histories" would be a second table
		// beside the chat_histories n8n fills. Folding here and quoting below
		// names the table n8n names.
		table = strings.ToLower(table)
		return memoryBinding{
			memory:  &postgresChatMemory{request: request, credentialID: credentialID, table: table, guard: sources.sqlGuard},
			session: session, policy: policy,
		}, true, nil
	case memoryBackendRedisChat:
		ttl := int64(numberValue(resolved["sessionTTL"]))
		if ttl < 0 {
			return memoryBinding{}, false, fmt.Errorf("memory node %q: sessionTTL must not be negative", memoryNode)
		}
		return memoryBinding{
			memory:  &redisChatMemory{request: request, credentialID: credentialID, ttlSeconds: ttl, policy: sources.policy},
			session: session, policy: policy,
		}, true, nil
	default:
		return memoryBinding{}, false, fmt.Errorf("memory node %q names a memory backend %q this server does not have", memoryNode, backend)
	}
}

// chatHistoryReadLimit is how many stored messages one read of an external
// chat history may return: the window asked for, n8n's default when none was,
// and never more than the manager's ceiling.
func chatHistoryReadLimit(retention ai.Retention) int {
	limit := retention.MaxMessages
	if limit <= 0 {
		limit = defaultChatMemoryWindow * 2
	}
	return min(limit, managerReadCeiling)
}

// storedChatMessage is a message as LangChain serialises it into a chat
// history: what n8n's Redis memory writes and reads. Its Postgres memory has the
// members of data beside the type instead (flatChatMessage).
type storedChatMessage struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

// flatChatMessage is a stored message in the shape of LangChain's Postgres
// history, {"type":"human","content":"…"}, which n8n reads and which the SQL
// written against its table asks for as message->>'content'.
func flatChatMessage(stored string) string {
	var message storedChatMessage
	if json.Unmarshal([]byte(stored), &message) != nil {
		return stored
	}
	message.Data["type"] = message.Type
	flat, err := json.Marshal(message.Data)
	if err != nil {
		return stored
	}
	return string(flat)
}

// fromFlatChatMessage reads a row of a Postgres history. This server wrote the
// other shape there before it wrote n8n's, so it reads both.
func fromFlatChatMessage(raw string) (ai.Message, bool) {
	var row map[string]any
	if json.Unmarshal([]byte(raw), &row) != nil {
		return ai.Message{}, false
	}
	if _, nested := row["data"].(map[string]any); nested {
		return fromStoredChatMessage(raw)
	}
	kind, _ := row["type"].(string)
	return chatMessageOf(storedChatMessage{Type: kind, Data: row})
}

// toStoredChatMessage writes a turn the way LangChain's
// mapChatMessagesToStoredMessages does, so n8n reads it back as its own.
func toStoredChatMessage(message ai.Message) (string, bool) {
	data := map[string]any{
		// PostgreSQL keeps no NUL character in jsonb and refuses the row.
		"content":           strings.ReplaceAll(message.Content, "\x00", ""),
		"additional_kwargs": map[string]any{},
		"response_metadata": map[string]any{},
	}
	var kind string
	switch message.Role {
	case ai.RoleUser:
		kind = "human"
	case ai.RoleAssistant:
		kind = "ai"
		data["tool_calls"] = []any{}
		data["invalid_tool_calls"] = []any{}
	case ai.RoleSystem:
		kind = "system"
	default:
		return "", false
	}
	encoded, err := json.Marshal(storedChatMessage{Type: kind, Data: data})
	if err != nil {
		return "", false
	}
	return string(encoded), true
}

// fromStoredChatMessage reads one stored message. A message this server cannot
// replay — a tool result, a function call — is skipped rather than failing the
// whole conversation, because n8n may have written it. So is a turn without a
// text, such as the one in which n8n's agent asked for a tool.
func fromStoredChatMessage(raw string) (ai.Message, bool) {
	var stored storedChatMessage
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return ai.Message{}, false
	}
	return chatMessageOf(stored)
}

func chatMessageOf(stored storedChatMessage) (ai.Message, bool) {
	var role ai.Role
	switch stored.Type {
	case "human", "user":
		role = ai.RoleUser
	case "ai", "assistant":
		role = ai.RoleAssistant
	case "system":
		role = ai.RoleSystem
	default:
		return ai.Message{}, false
	}
	content := storedContent(stored.Data["content"])
	return ai.Message{Role: role, Content: content}, strings.TrimSpace(content) != ""
}

// storedContent reads LangChain content, which is a string or a list of
// parts of which only the text ones say anything a model can be sent again.
func storedContent(value any) string {
	switch content := value.(type) {
	case string:
		return content
	case []any:
		parts := make([]string, 0, len(content))
		for _, part := range content {
			if record, ok := part.(map[string]any); ok && textValue(record["type"], "") == "text" {
				parts = append(parts, textValue(record["text"], ""))
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

// postgresChatMemory is LangChain's PostgresChatMessageHistory over the
// customer's own database: one row per message, keyed by session_id, read in
// id order.
type postgresChatMemory struct {
	request      engine.Request
	credentialID string
	table        string
	guard        sqlnode.Guard
}

var _ ai.ManagedMemory = (*postgresChatMemory)(nil)

// connect opens the customer's database. The table is not looked for: who finds
// none makes it.
func (memory *postgresChatMemory) connect(ctx context.Context) (*sqlnode.Connection, error) {
	return openCustomerPostgres(ctx, memory.request, memory.credentialID, memory.guard)
}

// createTable makes the table LangChain's memory makes, so an imported n8n
// workflow pointed at an empty database works the way it did there. Creating
// one that is there needs the right to create tables all the same, so it is
// done only when there is none. CREATE TABLE IF NOT EXISTS fails when two
// runs send it at the same moment, so they take turns.
func (memory *postgresChatMemory) createTable(ctx context.Context, connection *sqlnode.Connection) error {
	_, err := connection.ExecuteBatch(ctx, []sqlnode.Statement{
		memory.takeTurns(""),
		{SQL: fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (id SERIAL PRIMARY KEY, session_id VARCHAR(255) NOT NULL, message JSONB NOT NULL)`, quote(memory.table))},
	}, sqlnode.DefaultLimits())
	if err != nil {
		return fmt.Errorf("prepare the chat history table %q: %w", memory.table, err)
	}
	return nil
}

// takeTurns holds off the other runs that write this conversation, or make the
// table when sessionID is empty, until the transaction ends. Without it the
// rows of two runs are numbered in turns, and a question is read back with the
// answer to another one.
func (memory *postgresChatMemory) takeTurns(sessionID string) sqlnode.Statement {
	return sqlnode.Statement{SQL: `SELECT pg_advisory_xact_lock(hashtext($1::text), hashtext($2::text))`, Parameters: []any{"chat memory " + memory.table, sessionID}}
}

func (memory *postgresChatMemory) Load(ctx context.Context, session ai.SessionKey) ([]ai.Message, error) {
	return memory.LoadWithPolicy(ctx, session, ai.Retention{})
}

// LoadWithPolicy reads the newest MaxMessages messages, oldest first. Age is
// not a bound here: n8n's memory has none, and the table is the customer's.
func (memory *postgresChatMemory) LoadWithPolicy(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	connection, err := memory.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	messages, err := memory.read(ctx, connection, session, retention)
	if missingTable(err) {
		// Made before the model is asked, so a user who may not make it is
		// told before the answer is paid for.
		return nil, memory.createTable(ctx, connection)
	}
	return messages, err
}

// ReadHistory implements chatHistorySource: the conversation read for a
// public chat's visitor, with no DDL. The visitor did not run the workflow,
// so the read must not create a table in the customer's database, and a
// table that does not exist yet (SQLSTATE 42P01) holds no conversation.
func (memory *postgresChatMemory) ReadHistory(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	connection, err := memory.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer connection.Close()
	messages, err := memory.read(ctx, connection, session, retention)
	if missingTable(err) {
		return nil, nil
	}
	return messages, err
}

// missingTable reports Postgres's undefined_table error, however wrapped.
func missingTable(err error) bool {
	var refused *pgconn.PgError
	return errors.As(err, &refused) && refused.Code == "42P01"
}

func (memory *postgresChatMemory) read(ctx context.Context, connection *sqlnode.Connection, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	limit := chatHistoryReadLimit(retention)
	statement := fmt.Sprintf(`SELECT id, message::text AS message FROM %s WHERE session_id = $1 ORDER BY id DESC LIMIT $2`, quote(memory.table))
	result, err := connection.Query(ctx, statement, []any{session.SessionID, limit}, sqlnode.Limits{MaxRows: limit})
	if err != nil {
		return nil, fmt.Errorf("read the chat history: %w", err)
	}
	messages := make([]ai.Message, 0, len(result.Rows))
	for index := len(result.Rows) - 1; index >= 0; index-- {
		if message, ok := fromFlatChatMessage(textValue(result.Rows[index]["message"], "")); ok {
			messages = append(messages, message)
		}
	}
	return messages, nil
}

func (memory *postgresChatMemory) Append(ctx context.Context, session ai.SessionKey, messages []ai.Message) error {
	return memory.AppendWithPolicy(ctx, session, messages, ai.Retention{})
}

// AppendWithPolicy inserts each message as its own row. Nothing is trimmed:
// n8n keeps the whole history and windows it on read, and the history is the
// customer's to keep.
func (memory *postgresChatMemory) AppendWithPolicy(ctx context.Context, session ai.SessionKey, messages []ai.Message, _ ai.Retention) error {
	rows := make([]string, 0, len(messages))
	for _, message := range messages {
		if encoded, ok := toStoredChatMessage(message); ok {
			rows = append(rows, flatChatMessage(encoded))
		}
	}
	if len(rows) == 0 {
		return nil
	}
	connection, err := memory.connect(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()
	statement := fmt.Sprintf(`INSERT INTO %s (session_id, message) VALUES ($1, $2::jsonb)`, quote(memory.table))
	batch := append(make([]sqlnode.Statement, 0, len(rows)+1), memory.takeTurns(session.SessionID))
	for _, row := range rows {
		batch = append(batch, sqlnode.Statement{SQL: statement, Parameters: []any{session.SessionID, row}})
	}
	_, err = connection.ExecuteBatch(ctx, batch, sqlnode.DefaultLimits())
	if missingTable(err) {
		if err := memory.createTable(ctx, connection); err != nil {
			return err
		}
		_, err = connection.ExecuteBatch(ctx, batch, sqlnode.DefaultLimits())
	}
	if err != nil {
		return fmt.Errorf("write the chat history: %w", err)
	}
	return nil
}

func (memory *postgresChatMemory) DeleteLast(ctx context.Context, session ai.SessionKey, count int) error {
	if count <= 0 {
		return nil
	}
	connection, err := memory.connect(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()
	statement := fmt.Sprintf(`DELETE FROM %[1]s WHERE id IN (SELECT id FROM %[1]s WHERE session_id = $1 ORDER BY id DESC LIMIT $2)`, quote(memory.table))
	if _, err := connection.Execute(ctx, statement, []any{session.SessionID, count}, sqlnode.DefaultLimits()); err != nil && !missingTable(err) {
		return fmt.Errorf("delete from the chat history: %w", err)
	}
	return nil
}

func (memory *postgresChatMemory) Clear(ctx context.Context, session ai.SessionKey) error {
	connection, err := memory.connect(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()
	statement := fmt.Sprintf(`DELETE FROM %s WHERE session_id = $1`, quote(memory.table))
	if _, err := connection.Execute(ctx, statement, []any{session.SessionID}, sqlnode.DefaultLimits()); err != nil && !missingTable(err) {
		return fmt.Errorf("clear the chat history: %w", err)
	}
	return nil
}

// redisChatMemory is LangChain's RedisChatMessageHistory over the customer's
// own Redis: a list under the session id itself, newest message first (LPUSH),
// with an optional TTL refreshed on every write.
type redisChatMemory struct {
	request      engine.Request
	credentialID string
	ttlSeconds   int64
	policy       safehttp.Policy
}

var _ ai.ManagedMemory = (*redisChatMemory)(nil)

func (memory *redisChatMemory) dial(ctx context.Context) (*redisclient.Client, error) {
	if memory.request.Credentials == nil {
		return nil, fmt.Errorf("credentials are not available in this runtime")
	}
	credential, err := memory.request.Credentials.ResolveCredential(ctx, memory.credentialID)
	if err != nil {
		return nil, err
	}
	if credential.Type != RedisCredentialType {
		return nil, fmt.Errorf("credential %q is a %s credential, not redis", credential.Name, credential.Type)
	}
	if strings.TrimSpace(credential.Fields["host"]) == "" {
		return nil, fmt.Errorf("credential %q names no host", credential.Name)
	}
	return redisclient.Dial(ctx, redisclient.Settings{
		Host: credential.Fields["host"], Port: credential.Fields["port"],
		Database: credential.Fields["database"],
		User:     credential.Fields["user"], Password: credential.Fields["password"],
		TLS:            credentialBool(credential.Fields["ssl"], false),
		InsecureCerts:  credentialBool(credential.Fields["disableTlsVerification"], false),
		Policy:         memory.policy,
		AllowedHost:    credential.AllowsHost,
		CommandTimeout: memory.policy.Timeout,
	})
}

func (memory *redisChatMemory) Load(ctx context.Context, session ai.SessionKey) ([]ai.Message, error) {
	return memory.LoadWithPolicy(ctx, session, ai.Retention{})
}

// LoadWithPolicy reads the newest MaxMessages entries, which LPUSH put at the
// head of the list, and returns them oldest first.
func (memory *redisChatMemory) LoadWithPolicy(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	limit := chatHistoryReadLimit(retention)
	client, err := memory.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	reply, err := client.Do(ctx, "LRANGE", session.SessionID, "0", strconv.Itoa(limit-1))
	if err != nil {
		return nil, fmt.Errorf("read the chat history: %w", err)
	}
	entries, _ := reply.([]any)
	messages := make([]ai.Message, 0, len(entries))
	for index := len(entries) - 1; index >= 0; index-- {
		raw, _ := entries[index].(string)
		if message, ok := fromStoredChatMessage(raw); ok {
			messages = append(messages, message)
		}
	}
	return messages, nil
}

// ReadHistory implements chatHistorySource: the conversation read for a
// public chat's visitor. A session id names a key in the customer's Redis,
// and the visitor chooses it, so what the read says must not tell one key
// from another: a key that holds something other than a list (WRONGTYPE) is
// read as no conversation, exactly as a missing key is, and so is a list of
// entries that are not stored chat messages (LoadWithPolicy skips those).
func (memory *redisChatMemory) ReadHistory(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error) {
	messages, err := memory.LoadWithPolicy(ctx, session, retention)
	var answered *redisclient.ServerError
	if errors.As(err, &answered) && strings.HasPrefix(answered.Message, "WRONGTYPE") {
		return nil, nil
	}
	return messages, err
}

// chatHistorySource is a memory with a read meant for someone outside the
// run: a public chat's returning visitor. It reads what Load reads, without
// the side effects a run's first use may have, and answers a store that holds
// nothing readable under the key as an empty conversation rather than an
// error that would describe the store.
type chatHistorySource interface {
	ReadHistory(ctx context.Context, session ai.SessionKey, retention ai.Retention) ([]ai.Message, error)
}

var (
	_ chatHistorySource = (*postgresChatMemory)(nil)
	_ chatHistorySource = (*redisChatMemory)(nil)
)

func (memory *redisChatMemory) Append(ctx context.Context, session ai.SessionKey, messages []ai.Message) error {
	return memory.AppendWithPolicy(ctx, session, messages, ai.Retention{})
}

func (memory *redisChatMemory) AppendWithPolicy(ctx context.Context, session ai.SessionKey, messages []ai.Message, _ ai.Retention) error {
	entries := make([]string, 0, len(messages))
	for _, message := range messages {
		if encoded, ok := toStoredChatMessage(message); ok {
			entries = append(entries, encoded)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	client, err := memory.dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	// One LPUSH with the messages in order puts the last one at the head,
	// exactly as one LPUSH per message would.
	if _, err := client.Do(ctx, append([]string{"LPUSH", session.SessionID}, entries...)...); err != nil {
		return fmt.Errorf("write the chat history: %w", err)
	}
	if memory.ttlSeconds > 0 {
		if _, err := client.Do(ctx, "EXPIRE", session.SessionID, strconv.FormatInt(memory.ttlSeconds, 10)); err != nil {
			return fmt.Errorf("set the chat history's time to live: %w", err)
		}
	}
	return nil
}

// DeleteLast drops the newest count entries, which are the head of the list.
// LTRIM rather than LPOP with a count, which needs Redis 6.2.
func (memory *redisChatMemory) DeleteLast(ctx context.Context, session ai.SessionKey, count int) error {
	if count <= 0 {
		return nil
	}
	client, err := memory.dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err := client.Do(ctx, "LTRIM", session.SessionID, strconv.Itoa(count), "-1"); err != nil {
		return fmt.Errorf("delete from the chat history: %w", err)
	}
	return nil
}

func (memory *redisChatMemory) Clear(ctx context.Context, session ai.SessionKey) error {
	client, err := memory.dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err := client.Do(ctx, "DEL", session.SessionID); err != nil {
		return fmt.Errorf("clear the chat history: %w", err)
	}
	return nil
}

// MemoryManagerExecutor runs the Chat Memory Manager node.
type MemoryManagerExecutor struct {
	sources memorySources
}

// NewMemoryManagerExecutor builds the Chat Memory Manager over the same
// stores the agent uses, so it reads and edits the conversations the agent
// will load.
func NewMemoryManagerExecutor(builtin ai.Memory, guard sqlnode.Guard, policy safehttp.Policy) *MemoryManagerExecutor {
	return &MemoryManagerExecutor{sources: memorySources{builtin: builtin, sqlGuard: guard, policy: policy}}
}

// Execute runs the operation once, against the first input item, the way
// n8n's node does: a manager wired after a trigger that emitted ten items
// edits one conversation, not ten copies of it.
func (executor *MemoryManagerExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	descriptor, found, err := soleDescriptor(input["memory"], "memory")
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !found {
		return nil, fmt.Errorf("node %q: connect a memory to the memory port", ir.Name)
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	item := items[0]
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	binding, ok, err := executor.sources.bind(ir.Name, descriptor, item, input, request, 0)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !ok {
		return nil, fmt.Errorf("node %q: this server keeps no Simple Memory conversations", ir.Name)
	}
	managed, ok := binding.memory.(ai.ManagedMemory)
	if !ok {
		return nil, fmt.Errorf("node %q: the connected memory cannot be edited", ir.Name)
	}
	if !binding.session.Valid() {
		return nil, fmt.Errorf("node %q: the memory needs a tenant, a workflow and a session", ir.Name)
	}

	switch mode := textValue(parameters["mode"], memoryManagerLoad); mode {
	case memoryManagerLoad:
	case memoryManagerInsert:
		messages, err := managerMessages(parameters["messages"])
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		if textValue(parameters["insertMode"], memoryInsertAppend) == memoryInsertOverride {
			// Checked first: a message that came to nothing would be all that
			// is left of the conversation.
			for index, message := range messages {
				if strings.TrimSpace(message.Content) == "" {
					return nil, fmt.Errorf("node %q: message %d is empty, so the conversation is left as it is; check the expression and the field it reads", ir.Name, index+1)
				}
			}
			if err := managed.Clear(ctx, binding.session); err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
		}
		if err := managed.AppendWithPolicy(ctx, binding.session, messages, binding.policy); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	case memoryManagerDelete:
		if textValue(parameters["deleteMode"], memoryDeleteLastN) == memoryDeleteAll {
			err = managed.Clear(ctx, binding.session)
		} else {
			count := 2
			if value, present := parameters["lastMessagesCount"]; present {
				number, isNumber := numberIn(value)
				if !isNumber {
					return nil, fmt.Errorf("node %q: lastMessagesCount must be a number, got %q", ir.Name, textValue(value, ""))
				}
				count = int(number)
			}
			err = managed.DeleteLast(ctx, binding.session, count)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	default:
		return nil, fmt.Errorf("node %q: mode %q is not one of load, insert, delete", ir.Name, mode)
	}

	// Every mode answers with the conversation as it now stands, as n8n's
	// node does, so a delete can be checked in the same run.
	read := binding.policy
	read.MaxMessages = managerReadCeiling
	messages, err := managed.LoadWithPolicy(ctx, binding.session, read)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	produced := managerOutput(messages, boolOr(parameters, "simplifyOutput", true), managerGroups(parameters))
	// The conversation is the first item's, and so is every message of it.
	ends := make([]int, len(items))
	for index := range ends {
		ends[index] = len(produced)
	}
	workflow.PairMade(ir.ID, items, produced, ends)
	return workflow.NodeOutput{produced}, nil
}

// managerGroups reads options.groupMessages, on by default as in n8n.
func managerGroups(parameters map[string]any) bool {
	options, _ := parameters["options"].(map[string]any)
	if options == nil {
		return true
	}
	return boolOr(options, "groupMessages", true)
}

// managerMessages reads the Insert Messages collection.
func managerMessages(value any) ([]ai.Message, error) {
	collection, _ := value.(map[string]any)
	entries, _ := collection["messageValues"].([]any)
	messages := make([]ai.Message, 0, len(entries))
	for index, entry := range entries {
		record, _ := entry.(map[string]any)
		var role ai.Role
		switch textValue(record["type"], "system") {
		case "ai":
			role = ai.RoleAssistant
		case "user":
			role = ai.RoleUser
		case "system":
			role = ai.RoleSystem
		default:
			return nil, fmt.Errorf("message %d has type %q; it must be ai, system or user", index+1, textValue(record["type"], ""))
		}
		messages = append(messages, ai.Message{Role: role, Content: textValue(record["message"], "")})
	}
	return messages, nil
}

// langChainType is a role as LangChain names a message's type.
func langChainType(role ai.Role) string {
	switch role {
	case ai.RoleUser:
		return "human"
	case ai.RoleAssistant:
		return "ai"
	default:
		return string(role)
	}
}

// langChainClass is the class LangChain serialises a message under.
func langChainClass(role ai.Role) string {
	switch role {
	case ai.RoleUser:
		return "HumanMessage"
	case ai.RoleAssistant:
		return "AIMessage"
	case ai.RoleSystem:
		return "SystemMessage"
	default:
		return "ChatMessage"
	}
}

// managerOutput shapes the conversation the way n8n's node does: simplified,
// one {human, ai} object per exchange; otherwise each message serialised as
// LangChain serialises it. Grouped, the whole list is one item's messages.
func managerOutput(messages []ai.Message, simplify, group bool) []workflow.Item {
	values := make([]map[string]any, 0, len(messages))
	if simplify {
		for index := 0; index < len(messages); index++ {
			exchange := map[string]any{langChainType(messages[index].Role): messages[index].Content}
			// Two of one kind in a row do not fit in one object.
			if index+1 < len(messages) && messages[index+1].Role != messages[index].Role {
				index++
				exchange[langChainType(messages[index].Role)] = messages[index].Content
			}
			values = append(values, exchange)
		}
	} else {
		for _, message := range messages {
			values = append(values, map[string]any{
				"lc": 1, "type": "constructor",
				"id": []any{"langchain_core", "messages", langChainClass(message.Role)},
				"kwargs": map[string]any{
					"content": message.Content, "additional_kwargs": map[string]any{}, "response_metadata": map[string]any{},
				},
			})
		}
	}
	if group {
		list := make([]any, 0, len(values))
		for _, value := range values {
			list = append(list, value)
		}
		return []workflow.Item{{JSON: map[string]any{"messages": list, "messagesCount": float64(len(list))}}}
	}
	items := make([]workflow.Item, 0, len(values))
	for _, value := range values {
		items = append(items, workflow.Item{JSON: value})
	}
	return items
}
