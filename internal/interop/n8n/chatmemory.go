package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The chat memories FEAT-mj2nek adds, mirrored from nodes/chat_memory.go;
// TestMirroredNodeTypesMatchTheNodePack keeps them in step.
const (
	MemoryPostgresChatNodeType = "kilasflow.memoryPostgresChat"
	MemoryRedisChatNodeType    = "kilasflow.memoryRedisChat"
	MemoryManagerNodeType      = "kilasflow.memoryManager"
)

// n8nChatHistoryTable is the table n8n's Postgres Chat Memory uses when the
// node names none. An export leaves it out at that value, so the import has
// to write it back: the native node's default is the same table, but a
// parameter that is missing cannot be told from one cleared by hand.
const n8nChatHistoryTable = "n8n_chat_histories"

// externalMemorySessionToKilas reads n8n's session selector for the Postgres
// and Redis memories. Unlike Simple Memory, "Connected Chat Trigger Node"
// keys these conversations by the chat's session id exactly, with no
// node-name suffix, because the rows they address live in a store n8n may
// still be writing to. The key's default is written out because an export
// leaves it out at that value.
func externalMemorySessionToKilas(node Node, parameters map[string]any) {
	if stringParameter(node.Parameters, "sessionIdType") == "customKey" {
		parameters["sessionIdType"] = "customKey"
		parameters["sessionKey"] = fromN8NValue(node.Parameters["sessionKey"])
		return
	}
	parameters["sessionIdType"] = "fromInput"
	if key := node.Parameters["sessionKey"]; key != nil && key != "" {
		parameters["sessionKey"] = fromN8NValue(key)
	} else {
		parameters["sessionKey"] = expressionValue("{{ $json.sessionId }}")
	}
}

// externalMemoryWindowToKilas copies contextWindowLength, which both sides
// count in interactions, writing n8n's default of five when the export left
// it out.
func externalMemoryWindowToKilas(node Node, parameters map[string]any) {
	if length, ok := numberParameter(node.Parameters, "contextWindowLength"); ok {
		parameters["contextWindowLength"] = length
		return
	}
	if expression, ok := node.Parameters["contextWindowLength"].(string); ok && strings.HasPrefix(expression, "=") {
		parameters["contextWindowLength"] = fromN8NValue(expression)
		return
	}
	parameters["contextWindowLength"] = float64(defaultContextWindowLength)
}

func externalMemorySessionToN8N(node workflow.Node, parameters map[string]any) {
	mode := stringParameter(node.Parameters, "sessionIdType")
	if mode != "customKey" {
		mode = "fromInput"
	}
	parameters["sessionIdType"] = mode
	if key := node.Parameters["sessionKey"]; key != nil && key != "" {
		parameters["sessionKey"] = toN8NValue(key)
	}
	if length, present := node.Parameters["contextWindowLength"]; present {
		parameters["contextWindowLength"] = toN8NValue(length)
	}
}

// memoryPostgresChatToKilas maps n8n's Postgres Chat Memory. The credential
// crosses by its type, postgres, like every other node's.
func memoryPostgresChatToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	externalMemorySessionToKilas(node, parameters)
	externalMemoryWindowToKilas(node, parameters)
	table := node.Parameters["tableName"]
	if text, isText := table.(string); table == nil || isText && strings.TrimSpace(text) == "" {
		parameters["tableName"] = n8nChatHistoryTable
	} else {
		parameters["tableName"] = fromN8NValue(table)
	}
	return parameters, nil
}

func memoryPostgresChatToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	externalMemorySessionToN8N(node, parameters)
	if table := node.Parameters["tableName"]; table != nil && table != "" {
		parameters["tableName"] = toN8NValue(table)
	} else {
		parameters["tableName"] = n8nChatHistoryTable
	}
	return parameters, nil
}

// memoryRedisChatToKilas maps n8n's Redis Chat Memory. sessionTTL is in
// seconds on both sides, and 0, n8n's default, keeps a conversation forever.
func memoryRedisChatToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := map[string]any{}
	externalMemorySessionToKilas(node, parameters)
	externalMemoryWindowToKilas(node, parameters)
	if ttl, present := node.Parameters["sessionTTL"]; present {
		parameters["sessionTTL"] = fromN8NValue(ttl)
	} else {
		parameters["sessionTTL"] = float64(0)
	}
	return parameters, nil
}

func memoryRedisChatToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := map[string]any{}
	externalMemorySessionToN8N(node, parameters)
	if ttl, present := node.Parameters["sessionTTL"]; present {
		parameters["sessionTTL"] = toN8NValue(ttl)
	}
	return parameters, nil
}

// memoryManagerToKilas maps n8n's Chat Memory Manager. The native node reads
// n8n's own parameter names, so they cross as they are; what an export left
// out at n8n's default is written down, since the native node's defaults are
// the same values but a missing key would not say so to the next reader.
func memoryManagerToKilas(node Node) (map[string]any, []Unsupported) {
	converted, issues := packToKilas(node)
	if converted == nil {
		converted = map[string]any{}
	}
	if _, present := converted["mode"]; !present {
		converted["mode"] = "load"
	}
	return converted, issues
}

func memoryManagerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	converted, issues := packToN8N(node)
	if converted == nil {
		converted = map[string]any{}
	}
	if _, present := converted["mode"]; !present {
		converted["mode"] = "load"
	}
	return converted, issues
}
