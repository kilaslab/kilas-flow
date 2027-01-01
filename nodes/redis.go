package nodes

// The Redis node: n8n's own operations and parameter names, so an imported
// node's stored parameters carry across as they are, spoken through
// internal/redisclient.
//
// The connection is the part that matters. A Redis credential's host is a
// field a tenant fills in, and a Redis on the internal network is exactly
// what the outbound policy exists to keep workflows away from, so the node
// never opens a socket itself: internal/redisclient resolves the host,
// checks every address against the deployment's policy, and dials a checked
// address, the same discipline the SQL and email nodes follow. One
// connection is opened per run and closed when the run ends; nothing is
// pooled and nothing reconnects.
import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/redisclient"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	RedisExecutorID = "core.redis"
	RedisNodeType   = "kilasflow.redis"

	// RedisCredentialType is n8n's own credential ID, so an imported workflow
	// that names `redis` finds a type of exactly that name.
	RedisCredentialType = "redis"
)

// The node's operations, under n8n's values.
const (
	redisOperationDelete  = "delete"
	redisOperationGet     = "get"
	redisOperationIncr    = "incr"
	redisOperationInfo    = "info"
	redisOperationKeys    = "keys"
	redisOperationLlen    = "llen"
	redisOperationPop     = "pop"
	redisOperationPublish = "publish"
	redisOperationPush    = "push"
	redisOperationSet     = "set"
)

// The key types, under n8n's values. Redis itself calls the fourth one `set`.
const (
	redisTypeAutomatic = "automatic"
	redisTypeString    = "string"
	redisTypeHash      = "hash"
	redisTypeList      = "list"
	redisTypeSets      = "sets"
)

const (
	// RedisMaxKeys caps how many key names one Keys operation returns. A
	// pattern that matches more is cut here and the output says so.
	RedisMaxKeys = 10000
	// redisScanBatch is the COUNT hint on each SCAN, and redisMaxScans bounds
	// how many are sent, so a pattern that matches nothing in a very large
	// database ends instead of walking all of it.
	redisScanBatch = 1000
	redisMaxScans  = 10000
)

// When a Set stores its value.
const (
	redisStoreAlways    = "always"
	redisStoreIfMissing = "ifMissing"
	redisStoreIfExists  = "ifExists"
)

func redisCondition(parameters map[string]any) string {
	return textValue(parameters["condition"], redisStoreAlways)
}

// redisKeyLabels are the parameters that name a key, which has to be each item's own.
var redisKeyLabels = map[string]string{"key": "Key", "list": "List"}

// redisRequiredText names, per operation, the text parameters that must be
// set. Shared by save-time validation and the run.
var redisRequiredText = map[string][]string{
	redisOperationDelete:  {"key"},
	redisOperationGet:     {"key"},
	redisOperationIncr:    {"key"},
	redisOperationInfo:    nil,
	redisOperationKeys:    {"keyPattern"},
	redisOperationLlen:    {"list"},
	redisOperationPop:     {"list"},
	redisOperationPublish: {"channel"},
	redisOperationPush:    {"list"},
	redisOperationSet:     {"key"},
}

func redisNode() node.Definition {
	only := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	keyTypes := []node.PropertyOption{
		{Label: "Automatic", Value: redisTypeAutomatic},
		{Label: "Hash", Value: redisTypeHash},
		{Label: "List", Value: redisTypeList},
		{Label: "Sets", Value: redisTypeSets},
		{Label: "String", Value: redisTypeString},
	}
	return node.Definition{
		Type:        RedisNodeType,
		Version:     workflow.V(1),
		DisplayName: "Redis",
		Description: "Reads and writes keys, lists and channels on a Redis server you configure with a credential.",
		Category:    "Database",
		Group:       []node.NodeGroup{node.GroupInput},
		Icon:        &node.NodeIcon{Light: "builtin:database-zap"},
		IconColor:   "#dc2626",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: RedisCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: redisOperationInfo,
				Options: []node.PropertyOption{
					{Label: "Delete", Value: redisOperationDelete},
					{Label: "Get", Value: redisOperationGet},
					{Label: "Increment", Value: redisOperationIncr},
					{Label: "Info", Value: redisOperationInfo},
					{Label: "Keys", Value: redisOperationKeys},
					{Label: "List length", Value: redisOperationLlen},
					{Label: "Pop", Value: redisOperationPop},
					{Label: "Publish", Value: redisOperationPublish},
					{Label: "Push", Value: redisOperationPush},
					{Label: "Set", Value: redisOperationSet},
				},
			},
			{
				Key: "key", Label: "Key", Kind: node.PropertyString,
				Description: "The key to act on.",
				VisibleWhen: only(redisOperationDelete, redisOperationGet, redisOperationIncr, redisOperationSet),
			},
			{
				Key: "propertyName", Label: "Name", Kind: node.PropertyString, Default: "propertyName",
				Description: "The output field the value is written to. Dot notation reaches into nested objects unless the option below turns it off.",
				VisibleWhen: only(redisOperationGet, redisOperationPop),
			},
			{
				Key: "keyType", Label: "Key type", Kind: node.PropertyOptions, Default: redisTypeAutomatic,
				Options: keyTypes,
				Description: "Automatic asks Redis for the key's type on a read, and takes it from the value on a write: " +
					"text is a string, an array a list, an object a hash.",
				VisibleWhen: only(redisOperationGet, redisOperationSet),
			},
			{
				Key: "value", Label: "Value", Kind: node.PropertyString,
				Description: "The value to store. A list and a set take a JSON array; a hash takes a JSON object.",
				VisibleWhen: only(redisOperationSet),
			},
			{
				Key: "valueIsJSON", Label: "Value is JSON", Kind: node.PropertyBoolean, Default: true,
				Description: "On, a hash value is a JSON object. Off, it is field and value pairs separated by spaces.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: redisOperationSet}, {Key: "keyType", Equals: redisTypeHash}},
			},
			{
				Key: "expire", Label: "Expire", Kind: node.PropertyBoolean, Default: false,
				Description: "Give the key a time to live.",
				VisibleWhen: only(redisOperationIncr, redisOperationSet),
			},
			{
				Key: "ttl", Label: "TTL", Kind: node.PropertyNumber, Default: 60,
				Description: "Seconds until the key expires, when Expire is on.",
				VisibleWhen: only(redisOperationIncr, redisOperationSet),
			},
			{
				Key: "condition", Label: "Store", Kind: node.PropertyOptions, Default: redisStoreAlways,
				Options: []node.PropertyOption{
					{Label: "Always", Value: redisStoreAlways},
					{Label: "Only if the key does not exist", Value: redisStoreIfMissing},
					{Label: "Only if the key exists", Value: redisStoreIfExists},
				},
				Description: "With a condition the item gets a stored field, true or false, and Redis decides it at once however many runs ask together. " +
					"Only if the key does not exist is a lock, or a guard against doing something twice: set Expire, and go on only when stored is true. Text values only.",
				VisibleWhen: only(redisOperationSet),
			},
			{
				Key: "keyPattern", Label: "Key pattern", Kind: node.PropertyString,
				Description: "A Redis glob such as user:* that the returned keys match.",
				VisibleWhen: only(redisOperationKeys),
			},
			{
				Key: "getValues", Label: "Get values", Kind: node.PropertyBoolean, Default: true,
				Description: "Return each key with its value. Off returns the key names only.",
				VisibleWhen: only(redisOperationKeys),
			},
			{
				Key: "list", Label: "List", Kind: node.PropertyString,
				Description: "The name of the list.",
				VisibleWhen: only(redisOperationLlen, redisOperationPop, redisOperationPush),
			},
			{
				Key: "channel", Label: "Channel", Kind: node.PropertyString,
				Description: "The channel to publish to.",
				VisibleWhen: only(redisOperationPublish),
			},
			{
				Key: "messageData", Label: "Data", Kind: node.PropertyString,
				Description: "The message to publish, or the element to push.",
				VisibleWhen: only(redisOperationPublish, redisOperationPush),
			},
			{
				Key: "tail", Label: "Tail", Kind: node.PropertyBoolean, Default: false,
				Description: "Push to, or pop from, the end of the list instead of the start.",
				VisibleWhen: only(redisOperationPop, redisOperationPush),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: only(redisOperationGet, redisOperationPop),
				Fields: []node.PropertyDefinition{{
					Key: "dotNotation", Label: "Dot notation", Kind: node.PropertyBoolean, Default: true,
					Description: "On, a name of a.b writes the value at b inside a. Off, the name is used as it is written.",
				}},
			},
		},
		SharedSettings: settingsSince020("With a text in front of an expression that comes to nothing, every item without a value uses one key."),
		ExecutorID:     RedisExecutorID,
		Validate:       validateRedis,
	}
}

func redisUnsupportedOperation(operation string) error {
	return fmt.Errorf("operation %q is not supported by the Redis node, which runs delete, get, incr, info, keys, llen, pop, publish, push and set", operation)
}

// validateRedis checks the node when it is saved. The credential is not
// checked here: the definition declares it required and the compiler enforces
// that for every node.
func validateRedis(n workflow.Node) error {
	if expression.IsExpression(n.Parameters["operation"]) {
		return nil
	}
	operation := textValue(n.Parameters["operation"], redisOperationInfo)
	required, known := redisRequiredText[operation]
	if !known {
		return redisUnsupportedOperation(operation)
	}
	for _, key := range required {
		if statementText(n.Parameters, key) == "" {
			return fmt.Errorf("%s is required for the %s operation", key, operation)
		}
	}
	return nil
}

// RedisExecutor runs the Redis node through internal/redisclient.
type RedisExecutor struct {
	policy safehttp.Policy
	pool   *redisclient.Pool
}

// NewRedisExecutor builds the node from the deployment's outbound policy,
// which is what every connection it opens is checked against.
func NewRedisExecutor(policy safehttp.Policy) *RedisExecutor {
	return &RedisExecutor{policy: policy}
}

// WithPool keeps the node's connections open between runs. Nil opens one for
// each run.
func (executor *RedisExecutor) WithPool(pool *redisclient.Pool) *RedisExecutor {
	executor.pool = pool
	return executor
}

func (executor *RedisExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credential, err := resolveMailCredential(ctx, ir, request, RedisCredentialType)
	if err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	// Resolved before anything dials, so a node that is misconfigured fails
	// on its own configuration rather than on a connection.
	perItem := make([]map[string]any, 0, len(items))
	for index, item := range items {
		context := expressionContext(item, input, request, index)
		resolved, err := expression.Resolve(ir.Parameters, context)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		operation := textValue(resolved["operation"], redisOperationInfo)
		required, known := redisRequiredText[operation]
		if !known {
			return nil, fmt.Errorf("node %q: %w", ir.Name, redisUnsupportedOperation(operation))
		}
		for _, key := range required {
			if redisText(resolved, key) == "" {
				return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %s is required for the %s operation", ir.Name, key, operation))
			}
			if label := redisKeyLabels[key]; label != "" && !workflow.KeepsOldResults(ir.Settings) {
				if err := refuseSharedKey(ir.Parameters[key], redisText(resolved, key), label, context); err != nil {
					return nil, fmt.Errorf("node %q: %w", ir.Name, err)
				}
			}
		}
		perItem = append(perItem, resolved)
	}

	client, err := executor.pool.Dial(ctx, request.Execution.TenantID, redisclient.Settings{
		Host: credential.Fields["host"], Port: credential.Fields["port"],
		Database: credential.Fields["database"],
		User:     credential.Fields["user"], Password: credential.Fields["password"],
		TLS:            credentialBool(credential.Fields["ssl"], false),
		InsecureCerts:  credentialBool(credential.Fields["disableTlsVerification"], false),
		Policy:         executor.policy,
		AllowedHost:    credential.AllowsHost,
		CommandTimeout: executor.policy.Timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	defer client.Close()
	run := redisRun{ctx: ctx, client: client, valueBudget: executor.policy.MaxResponseBytes}
	if run.valueBudget <= 0 {
		run.valueBudget = safehttp.DefaultPolicy().MaxResponseBytes
	}

	output := make([]workflow.Item, 0, len(items))
	for index, parameters := range perItem {
		operation := textValue(parameters["operation"], redisOperationInfo)
		produced, err := run.one(operation, parameters, items[index])
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: %s: %w", ir.Name, operation, err))
		}
		output = append(output, produced...)
		// Info describes the server, not an item: it is asked once however
		// many items arrive, as n8n's node does.
		if operation == redisOperationInfo {
			break
		}
	}
	return workflow.NodeOutput{output}, nil
}

// redisRun is one node run's connection and what is left of its budget.
type redisRun struct {
	ctx    context.Context
	client *redisclient.Client
	// valueBudget bounds the values one Keys operation gathers into a single
	// item, which no single reply's bound covers.
	valueBudget int64
}

func (run *redisRun) one(operation string, parameters map[string]any, item workflow.Item) ([]workflow.Item, error) {
	produce := func(fields map[string]any) []workflow.Item {
		return []workflow.Item{{JSON: fields, Paired: item.Paired}}
	}
	switch operation {
	case redisOperationDelete:
		if _, err := run.client.Do(run.ctx, "DEL", redisText(parameters, "key")); err != nil {
			return nil, err
		}
		return []workflow.Item{item}, nil

	case redisOperationGet:
		value, err := run.read(redisText(parameters, "key"), textValue(parameters["keyType"], redisTypeAutomatic))
		if err != nil {
			return nil, err
		}
		named, err := redisNamed(parameters, value)
		if err != nil {
			return nil, err
		}
		return produce(named), nil

	case redisOperationIncr:
		key := redisText(parameters, "key")
		// Read first: a count that a retry would add to again is not written.
		seconds, expires, err := redisTTL(parameters)
		if err != nil {
			return nil, err
		}
		count, err := run.client.Do(run.ctx, "INCR", key)
		if err != nil {
			return nil, err
		}
		if expires {
			if _, err := run.client.Do(run.ctx, "EXPIRE", key, seconds); err != nil {
				return nil, err
			}
		}
		return produce(map[string]any{key: redisNumber(count)}), nil

	case redisOperationInfo:
		reply, err := run.client.Do(run.ctx, "INFO")
		if err != nil {
			return nil, err
		}
		text, _ := reply.(string)
		return produce(parseRedisInfo(text)), nil

	case redisOperationKeys:
		return run.keys(parameters, item)

	case redisOperationLlen:
		list := redisText(parameters, "list")
		length, err := run.client.Do(run.ctx, "LLEN", list)
		if err != nil {
			return nil, err
		}
		return produce(map[string]any{list: redisNumber(length)}), nil

	case redisOperationPop:
		command := "LPOP"
		if redisBool(parameters, "tail", false) {
			command = "RPOP"
		}
		reply, err := run.client.Do(run.ctx, command, redisText(parameters, "list"))
		if err != nil {
			return nil, err
		}
		// A pushed element is often JSON; one that is not stays the text it was.
		var value any
		if text, isText := reply.(string); isText {
			value = text
			var decoded any
			if json.Unmarshal([]byte(text), &decoded) == nil {
				value = decoded
			}
		}
		named, err := redisNamed(parameters, value)
		if err != nil {
			return nil, err
		}
		return produce(named), nil

	case redisOperationPublish:
		if _, err := run.client.Do(run.ctx, "PUBLISH", redisText(parameters, "channel"), textValue(parameters["messageData"], "")); err != nil {
			return nil, err
		}
		return []workflow.Item{item}, nil

	case redisOperationPush:
		command := "LPUSH"
		if redisBool(parameters, "tail", false) {
			command = "RPUSH"
		}
		if _, err := run.client.Do(run.ctx, command, redisText(parameters, "list"), textValue(parameters["messageData"], "")); err != nil {
			return nil, err
		}
		return []workflow.Item{item}, nil

	case redisOperationSet:
		stored, err := run.write(parameters)
		if err != nil {
			return nil, err
		}
		if redisCondition(parameters) == redisStoreAlways {
			return []workflow.Item{item}, nil
		}
		told := cloneItem(item)
		if told.JSON == nil {
			told.JSON = map[string]any{}
		}
		told.JSON["stored"] = stored
		return []workflow.Item{told}, nil
	}
	return nil, redisUnsupportedOperation(operation)
}

// read returns a key's value in the shape its type has: text, an object for a
// hash, an array for a list or a set. A key that does not exist, or one of a
// type this node does not read (a sorted set, a stream), is null.
func (run *redisRun) read(key, keyType string) (any, error) {
	if keyType == redisTypeAutomatic || keyType == "" {
		reply, err := run.client.Do(run.ctx, "TYPE", key)
		if err != nil {
			return nil, err
		}
		keyType, _ = reply.(string)
		if keyType == "set" {
			keyType = redisTypeSets
		}
	}
	switch keyType {
	case redisTypeString:
		return run.client.Do(run.ctx, "GET", key)
	case redisTypeHash:
		reply, err := run.client.Do(run.ctx, "HGETALL", key)
		if err != nil {
			return nil, err
		}
		pairs, _ := reply.([]any)
		object := make(map[string]any, len(pairs)/2)
		for index := 0; index+1 < len(pairs); index += 2 {
			field, _ := pairs[index].(string)
			object[field] = pairs[index+1]
		}
		return object, nil
	case redisTypeList:
		return run.elements("LRANGE", key, "0", "-1")
	case redisTypeSets:
		return run.elements("SMEMBERS", key)
	}
	return nil, nil
}

func (run *redisRun) elements(command ...string) (any, error) {
	reply, err := run.client.Do(run.ctx, command...)
	if err != nil {
		return nil, err
	}
	elements, _ := reply.([]any)
	if elements == nil {
		elements = []any{}
	}
	return elements, nil
}

// write stores the Set operation's value under its key type.
func (run *redisRun) write(parameters map[string]any) (bool, error) {
	key := redisText(parameters, "key")
	value := parameters["value"]
	keyType := textValue(parameters["keyType"], redisTypeAutomatic)
	if keyType == redisTypeAutomatic {
		switch value.(type) {
		case string, nil:
			keyType = redisTypeString
		case []any:
			keyType = redisTypeList
		case map[string]any:
			keyType = redisTypeHash
		default:
			return false, fmt.Errorf("the value is neither text, an array nor an object, so its key type cannot be chosen automatically: set Key type")
		}
	}
	seconds, expires, err := redisTTL(parameters)
	if err != nil {
		return false, err
	}
	condition := redisCondition(parameters)
	if condition != redisStoreAlways && keyType != redisTypeString {
		return false, fmt.Errorf("a %s cannot be stored on a condition: only a text value can", keyType)
	}

	switch keyType {
	case redisTypeString:
		// The value and its expiry in one command, so the key never exists
		// without the time to live it was given.
		command := []string{"SET", key, textValue(value, "")}
		if expires {
			command = append(command, "EX", seconds)
		}
		switch condition {
		case redisStoreAlways:
		case redisStoreIfMissing:
			command = append(command, "NX")
		case redisStoreIfExists:
			command = append(command, "XX")
		default:
			return false, fmt.Errorf("store %q is not supported: use always, ifMissing or ifExists", condition)
		}
		// Redis answers OK, or nothing when the condition did not hold.
		reply, err := run.client.Do(run.ctx, command...)
		return reply != nil, err

	case redisTypeHash:
		fields, err := redisHashFields(value, redisBool(parameters, "valueIsJSON", true))
		if err != nil {
			return false, err
		}
		if _, err := run.client.Do(run.ctx, append([]string{"HSET", key}, fields...)...); err != nil {
			return false, err
		}

	case redisTypeList:
		elements, isArray := redisArray(value)
		if !isArray {
			return false, fmt.Errorf("a list value must be a JSON array")
		}
		// By position, as n8n's node writes it: element N replaces the list's
		// element N. Redis refuses a position the list does not have, so this
		// rewrites an existing list and Push is what creates or grows one.
		for index, element := range elements {
			if _, err := run.client.Do(run.ctx, "LSET", key, strconv.Itoa(index), element); err != nil {
				return false, fmt.Errorf("list position %d: %w", index, err)
			}
		}

	case redisTypeSets:
		members, isArray := redisArray(value)
		if !isArray {
			members = []string{textValue(value, "")}
		}
		if len(members) == 0 {
			return false, fmt.Errorf("a set value needs at least one member")
		}
		if _, err := run.client.Do(run.ctx, append([]string{"SADD", key}, members...)...); err != nil {
			return false, err
		}

	default:
		return false, fmt.Errorf("key type %q is not supported: use automatic, string, hash, list or sets", keyType)
	}
	if expires {
		_, err := run.client.Do(run.ctx, "EXPIRE", key, seconds)
		return true, err
	}
	return true, nil
}

// keys lists the keys a pattern matches, with their values unless the node
// asks for names only.
//
// It walks the keyspace with SCAN rather than sending KEYS: KEYS answers with
// every match in one reply and holds the server while it builds it, and the
// number of matches is the tenant's database's to decide. SCAN is cut off at
// RedisMaxKeys, and a cut-off is reported as an item of its own, the way a
// SQL query reports a truncated read.
func (run *redisRun) keys(parameters map[string]any, item workflow.Item) ([]workflow.Item, error) {
	pattern := redisText(parameters, "keyPattern")
	seen := map[string]bool{}
	cursor, truncated := "0", false
	for scans := 0; ; scans++ {
		if scans == redisMaxScans {
			truncated = true
			break
		}
		reply, err := run.client.Do(run.ctx, "SCAN", cursor, "MATCH", pattern, "COUNT", strconv.Itoa(redisScanBatch))
		if err != nil {
			return nil, err
		}
		page, _ := reply.([]any)
		if len(page) != 2 {
			return nil, fmt.Errorf("redis answered SCAN with a reply this server cannot read")
		}
		cursor, _ = page[0].(string)
		names, _ := page[1].([]any)
		for _, name := range names {
			if text, isText := name.(string); isText {
				seen[text] = true
			}
		}
		if len(seen) >= RedisMaxKeys {
			truncated = len(seen) > RedisMaxKeys || cursor != "0"
			break
		}
		if cursor == "0" || cursor == "" {
			break
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	// SCAN's order is the server's hash table's; sorted, a run is repeatable.
	sort.Strings(names)
	if len(names) > RedisMaxKeys {
		names = names[:RedisMaxKeys]
	}

	result := map[string]any{}
	if redisBool(parameters, "getValues", true) {
		budget := run.valueBudget
		for _, name := range names {
			value, err := run.read(name, redisTypeAutomatic)
			if err != nil {
				return nil, err
			}
			if budget -= redisValueSize(value); budget < 0 {
				return nil, fmt.Errorf("the values of the keys matching %q are larger than the %d bytes this server gathers into one item: "+
					"narrow the pattern, or turn Get values off and read the keys you need", pattern, run.valueBudget)
			}
			result[name] = value
		}
	} else {
		result["keys"] = toAny(names)
	}
	items := []workflow.Item{{JSON: result, Paired: item.Paired}}
	if truncated {
		items = append(items, workflow.Item{JSON: map[string]any{"$truncated": true, "maxKeys": float64(RedisMaxKeys)}})
	}
	return items, nil
}

// redisValueSize is roughly how many bytes of the server's answer a value holds.
func redisValueSize(value any) int64 {
	switch typed := value.(type) {
	case string:
		return int64(len(typed))
	case []any:
		total := int64(0)
		for _, element := range typed {
			total += redisValueSize(element)
		}
		return total
	case map[string]any:
		total := int64(0)
		for field, element := range typed {
			total += int64(len(field)) + redisValueSize(element)
		}
		return total
	}
	return 0
}

// redisNamed builds a Get or Pop result: the value under the configured name.
func redisNamed(parameters map[string]any, value any) (map[string]any, error) {
	name := textValue(parameters["propertyName"], "propertyName")
	result := map[string]any{}
	err := writeField(result, name, value, redisBool(mapValue(parameters["options"]), "dotNotation", true))
	return result, err
}

// redisHashFields turns a hash value into HSET's alternating field and value
// arguments.
func redisHashFields(value any, isJSON bool) ([]string, error) {
	object, isObject := value.(map[string]any)
	if !isObject {
		text := textValue(value, "")
		if !isJSON {
			pairs := strings.Fields(text)
			if len(pairs) == 0 || len(pairs)%2 != 0 {
				return nil, fmt.Errorf("a hash value that is not JSON must be field and value pairs separated by spaces")
			}
			return pairs, nil
		}
		if err := json.Unmarshal([]byte(text), &object); err != nil || object == nil {
			return nil, fmt.Errorf("a hash value must be a JSON object, or turn Value is JSON off and write field and value pairs")
		}
	}
	if len(object) == 0 {
		return nil, fmt.Errorf("a hash value needs at least one field")
	}
	fields := make([]string, 0, len(object))
	for field := range object {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	arguments := make([]string, 0, len(object)*2)
	for _, field := range fields {
		arguments = append(arguments, field, textValue(object[field], ""))
	}
	return arguments, nil
}

// redisArray reads a list or set value: an array, or text holding a JSON one.
func redisArray(value any) ([]string, bool) {
	elements, isArray := value.([]any)
	if !isArray {
		text, isText := value.(string)
		if !isText || json.Unmarshal([]byte(text), &elements) != nil || elements == nil {
			return nil, false
		}
	}
	out := make([]string, 0, len(elements))
	for _, element := range elements {
		out = append(out, textValue(element, ""))
	}
	return out, true
}

// redisTTL reads the expiry: whether one was asked for, and its seconds. A TTL
// that says no time is refused: a key that should end would stay for ever.
func redisTTL(parameters map[string]any) (string, bool, error) {
	if !redisBool(parameters, "expire", false) {
		return "", false, nil
	}
	value := parameters["ttl"]
	if value == nil || value == "" {
		return "60", true, nil
	}
	seconds, ok := numberIn(value)
	if !ok || math.IsNaN(seconds) || seconds < 1 {
		return "", false, fmt.Errorf("Expire is on, so the TTL must be a number of seconds from 1, not %s", shownValue(value))
	}
	return strconv.FormatInt(int64(min(seconds, math.MaxInt32)), 10), true, nil
}

// redisText reads a text parameter, trimmed.
func redisText(parameters map[string]any, key string) string {
	return strings.TrimSpace(textValue(parameters[key], ""))
}

// redisBool reads a switch that an n8n export leaves out when it is at its
// default, so absent has to mean the default and not false.
func redisBool(parameters map[string]any, key string, fallback bool) bool {
	switch typed := parameters[key].(type) {
	case bool:
		return typed
	case string:
		return credentialBool(typed, fallback)
	}
	return fallback
}

// redisNumber carries a Redis integer as the number every other node emits.
func redisNumber(reply any) any {
	if number, isNumber := reply.(int64); isNumber {
		return float64(number)
	}
	return reply
}

var redisInfoNumber = regexp.MustCompile(`^\d+(\.\d+)?$`)

// parseRedisInfo flattens INFO's text into one object. Section headings are
// dropped; a value written as comma-separated name=value pairs, the way a
// keyspace line is, becomes an object of its own; a plain decimal becomes a
// number and everything else stays text.
func parseRedisInfo(text string) map[string]any {
	scalar := func(value string) any {
		if redisInfoNumber.MatchString(value) {
			if number, err := strconv.ParseFloat(value, 64); err == nil {
				return number
			}
		}
		return value
	}
	info := map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found || name == "" {
			continue
		}
		if !strings.Contains(value, "=") {
			info[name] = scalar(value)
			continue
		}
		nested := map[string]any{}
		for _, pair := range strings.Split(value, ",") {
			field, fieldValue, _ := strings.Cut(pair, "=")
			nested[field] = scalar(fieldValue)
		}
		info[name] = nested
	}
	return info
}
