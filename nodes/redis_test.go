package nodes_test

// FEAT-t38djq: the Redis node, run against an in-process server speaking the
// actual protocol. A file of its own because the closest existing tests,
// nodes/email_test.go, stand up SMTP and IMAP servers that have nothing for a
// Redis case to extend; the harness below follows theirs.
//
// The loopback server is reached through one allowed_private_endpoints entry.
// No test here turns allow_private_networks on: that would switch off the
// guard these tests are about.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/redisclient/redistest"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// redisPolicy is the default outbound policy plus the test server's endpoint.
func redisPolicy(server *redistest.Server) safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{server.Endpoint()}
	return policy
}

func redisCredential(server *redistest.Server, extra map[string]string) *stubCredentials {
	fields := map[string]string{"host": server.Host(), "port": server.Port()}
	for key, value := range extra {
		fields[key] = value
	}
	return &stubCredentials{credential: engine.Credential{
		ID: "cred-redis", Name: "Cache", Type: nodes.RedisCredentialType, Fields: fields,
	}}
}

func runRedisWith(t *testing.T, policy safehttp.Policy, credential *stubCredentials, parameters map[string]any, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	definition, found := aiRegistry(t).Lookup(nodes.RedisNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RedisNodeType)
	}
	ir := workflow.IRNode{
		ID: "redis", Name: "Redis", Type: nodes.RedisNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
		Credentials: map[string]string{nodes.RedisCredentialType: "cred-redis"},
	}
	input := workflow.NodeInput{}
	if len(items) > 0 {
		input["main"] = items
	}
	return nodes.NewRedisExecutor(policy).Execute(context.Background(), ir, input, engine.Request{Credentials: credential})
}

// runRedis runs one operation against the server and returns its items' JSON.
func runRedis(t *testing.T, server *redistest.Server, parameters map[string]any, items ...workflow.Item) []map[string]any {
	t.Helper()
	output, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), parameters, items...)
	if err != nil {
		t.Fatalf("Execute(%v) error = %v", parameters["operation"], err)
	}
	if len(output) != 1 {
		t.Fatalf("Execute() returned %d outputs, want 1", len(output))
	}
	documents := make([]map[string]any, 0, len(output[0]))
	for _, item := range output[0] {
		documents = append(documents, item.JSON)
	}
	return documents
}

func wantRedisItems(t *testing.T, label string, got []map[string]any, want ...map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: output = %#v, want %#v", label, got, want)
	}
}

func redisCommand(server *redistest.Server, name string) string {
	for _, command := range server.Commands() {
		if command[0] == name {
			return strings.Join(command, " ")
		}
	}
	return ""
}

func TestTheRedisNodeIsItsOwnTypeBehindARedisCredential(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Get(nodes.RedisNodeType, workflow.V(1))
	if !found {
		t.Fatalf("%s is not registered", nodes.RedisNodeType)
	}
	if len(definition.Credentials) != 1 || definition.Credentials[0].Type != "redis" || !definition.Credentials[0].Required {
		t.Fatalf("credentials = %#v, want one required redis credential", definition.Credentials)
	}
	// n8n's own parameter names, so an imported node's parameters are read.
	declared := map[string]bool{}
	for _, parameter := range definition.Parameters {
		declared[parameter.Key] = true
	}
	for _, key := range []string{"operation", "key", "propertyName", "keyType", "value", "valueIsJSON", "expire", "ttl",
		"keyPattern", "getValues", "list", "channel", "messageData", "tail", "options"} {
		if !declared[key] {
			t.Errorf("parameter %q is not declared", key)
		}
	}
}

func TestRedisValidationNamesWhatIsMissing(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Lookup(nodes.RedisNodeType, workflow.V(1))
	for operation, missing := range map[string]string{
		"get": "key", "set": "key", "delete": "key", "incr": "key", "keys": "keyPattern",
		"llen": "list", "push": "list", "pop": "list", "publish": "channel",
	} {
		err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": operation}})
		if err == nil || !strings.Contains(err.Error(), missing+" is required") {
			t.Errorf("Validate(%s) = %v, want %s named", operation, err, missing)
		}
	}
	// No operation at all is n8n's default, Info, which needs nothing.
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err != nil {
		t.Errorf("Validate() of an untouched node = %v, want it accepted", err)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"operation": "zadd"}}); err == nil || !strings.Contains(err.Error(), `"zadd" is not supported`) {
		t.Errorf("Validate(zadd) = %v, want the operation named", err)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{
		"operation": "get", "key": map[string]any{"mode": "expression", "value": "{{ $json.id }}"},
	}}); err != nil {
		t.Errorf("Validate() with an expression key = %v, want it accepted", err)
	}
}

func TestRedisStringsSetGetIncrementAndDelete(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	incoming := workflow.Item{JSON: map[string]any{"id": "42"}}

	// Set passes its input through; the value lands under automatic typing.
	wantRedisItems(t, "set", runRedis(t, server, map[string]any{"operation": "set", "key": "session", "value": "open"}, incoming),
		map[string]any{"id": "42"})
	if server.Value("session") != "open" {
		t.Fatalf("session = %#v, want open", server.Value("session"))
	}

	// Get starts a new item holding only the value, under the default name.
	wantRedisItems(t, "get", runRedis(t, server, map[string]any{"operation": "get", "key": "session"}, incoming),
		map[string]any{"propertyName": "open"})
	wantRedisItems(t, "get with a dotted name", runRedis(t, server, map[string]any{
		"operation": "get", "key": "session", "propertyName": "state.value", "keyType": "string",
	}), map[string]any{"state": map[string]any{"value": "open"}})
	wantRedisItems(t, "get with dot notation off", runRedis(t, server, map[string]any{
		"operation": "get", "key": "session", "propertyName": "state.value", "options": map[string]any{"dotNotation": false},
	}), map[string]any{"state.value": "open"})
	wantRedisItems(t, "get of a missing key", runRedis(t, server, map[string]any{"operation": "get", "key": "absent", "propertyName": "value"}),
		map[string]any{"value": nil})

	// An expiry on a string travels with the value, in one command.
	runRedis(t, server, map[string]any{"operation": "set", "key": "token", "value": "abc", "expire": true, "ttl": float64(120)})
	if got := redisCommand(server, "SET"); got != "SET session open" {
		t.Errorf("first SET = %q", got)
	}
	if server.TTL("token") != "120" || server.Sent("EXPIRE") {
		t.Errorf("token ttl = %q, EXPIRE sent = %v; want the expiry inside SET", server.TTL("token"), server.Sent("EXPIRE"))
	}

	// Increment answers with the key as the field name, and can expire it.
	wantRedisItems(t, "incr", runRedis(t, server, map[string]any{"operation": "incr", "key": "visits"}), map[string]any{"visits": float64(1)})
	wantRedisItems(t, "incr again", runRedis(t, server, map[string]any{"operation": "incr", "key": "visits", "expire": true, "ttl": float64(30)}),
		map[string]any{"visits": float64(2)})
	if server.TTL("visits") != "30" {
		t.Errorf("visits ttl = %q, want 30", server.TTL("visits"))
	}

	wantRedisItems(t, "delete", runRedis(t, server, map[string]any{"operation": "delete", "key": "session"}, incoming), map[string]any{"id": "42"})
	if server.Value("session") != nil {
		t.Errorf("session survived its delete: %#v", server.Value("session"))
	}
}

func TestRedisRunsOncePerItemWithItsOwnExpressions(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	runRedis(t, server, map[string]any{
		"operation": "set",
		"key":       map[string]any{"mode": "expression", "value": "user:{{ $json.id }}"},
		"value":     map[string]any{"mode": "expression", "value": "{{ $json.name }}"},
	}, workflow.Item{JSON: map[string]any{"id": "1", "name": "Ada"}}, workflow.Item{JSON: map[string]any{"id": "2", "name": "Lin"}})
	if server.Value("user:1") != "Ada" || server.Value("user:2") != "Lin" {
		t.Fatalf("stored %#v and %#v, want Ada and Lin", server.Value("user:1"), server.Value("user:2"))
	}
	// One connection for the run, not one per item.
	logins := 0
	for _, command := range server.Commands() {
		if command[0] == "SET" {
			logins++
		}
	}
	if logins != 2 {
		t.Fatalf("SET was sent %d times, want 2", logins)
	}
}

func TestRedisHashesListsAndSets(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)

	// A hash from a JSON object, read back as an object under automatic typing.
	runRedis(t, server, map[string]any{"operation": "set", "key": "user:1", "keyType": "hash", "value": `{"name":"Ada","age":36}`})
	wantRedisItems(t, "hash", runRedis(t, server, map[string]any{"operation": "get", "key": "user:1", "propertyName": "user"}),
		map[string]any{"user": map[string]any{"name": "Ada", "age": "36"}})
	// An object that arrives from an expression is a hash without being told.
	runRedis(t, server, map[string]any{
		"operation": "set", "key": "user:2", "value": map[string]any{"mode": "expression", "value": "{{ $json.profile }}"},
	}, workflow.Item{JSON: map[string]any{"profile": map[string]any{"name": "Lin"}}})
	if !reflect.DeepEqual(server.Value("user:2"), map[string]string{"name": "Lin"}) {
		t.Errorf("user:2 = %#v, want a hash", server.Value("user:2"))
	}
	// With Value Is JSON off, the value is field and value pairs.
	runRedis(t, server, map[string]any{"operation": "set", "key": "user:3", "keyType": "hash", "valueIsJSON": false, "value": "name Kit role admin"})
	if !reflect.DeepEqual(server.Value("user:3"), map[string]string{"name": "Kit", "role": "admin"}) {
		t.Errorf("user:3 = %#v, want the two pairs", server.Value("user:3"))
	}

	// A set takes a JSON array, and a later Set adds to it.
	runRedis(t, server, map[string]any{"operation": "set", "key": "tags", "keyType": "sets", "value": `["red","blue"]`, "expire": true, "ttl": float64(60)})
	wantRedisItems(t, "set members", runRedis(t, server, map[string]any{"operation": "get", "key": "tags", "keyType": "sets"}),
		map[string]any{"propertyName": []any{"blue", "red"}})
	if server.TTL("tags") != "60" {
		t.Errorf("tags ttl = %q, want 60", server.TTL("tags"))
	}

	// Push builds a list; Set on a list rewrites it by position.
	for _, element := range []string{"a", "b", "c"} {
		runRedis(t, server, map[string]any{"operation": "push", "list": "queue", "messageData": element, "tail": true})
	}
	runRedis(t, server, map[string]any{"operation": "set", "key": "queue", "keyType": "list", "value": `["x","y"]`})
	wantRedisItems(t, "list", runRedis(t, server, map[string]any{"operation": "get", "key": "queue"}),
		map[string]any{"propertyName": []any{"x", "y", "c"}})
	wantRedisItems(t, "llen", runRedis(t, server, map[string]any{"operation": "llen", "list": "queue"}), map[string]any{"queue": float64(3)})
}

func TestRedisSetRefusesAValueItsKeyTypeCannotHold(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	for name, test := range map[string]struct {
		parameters map[string]any
		item       map[string]any
		want       string
	}{
		"a hash that is not an object": {
			parameters: map[string]any{"key": "k", "keyType": "hash", "value": "not json"}, want: "must be a JSON object",
		},
		"hash pairs with a field left over": {
			parameters: map[string]any{"key": "k", "keyType": "hash", "valueIsJSON": false, "value": "name Kit role"}, want: "field and value pairs",
		},
		"a list that is not an array": {
			parameters: map[string]any{"key": "k", "keyType": "list", "value": "a,b"}, want: "must be a JSON array",
		},
		"a list the server does not hold": {
			parameters: map[string]any{"key": "nowhere", "keyType": "list", "value": `["a"]`}, want: "list position 0",
		},
		"a number under automatic typing": {
			parameters: map[string]any{"key": "k", "value": map[string]any{"mode": "expression", "value": "{{ $json.count }}"}},
			item:       map[string]any{"count": float64(3)}, want: "set Key type",
		},
		"a key type that does not exist": {
			parameters: map[string]any{"key": "k", "keyType": "zset", "value": "v"}, want: `key type "zset" is not supported`,
		},
	} {
		test.parameters["operation"] = "set"
		_, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), test.parameters, workflow.Item{JSON: test.item})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
}

func TestRedisPushPopAndPublish(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	incoming := workflow.Item{JSON: map[string]any{"id": "7"}}

	// Push to the head by default, to the tail when asked; the item passes through.
	wantRedisItems(t, "push", runRedis(t, server, map[string]any{"operation": "push", "list": "jobs", "messageData": `{"job":1}`}, incoming),
		map[string]any{"id": "7"})
	runRedis(t, server, map[string]any{"operation": "push", "list": "jobs", "messageData": "plain text", "tail": true})
	runRedis(t, server, map[string]any{"operation": "push", "list": "jobs", "messageData": "first"})
	if !reflect.DeepEqual(server.Value("jobs"), []string{"first", `{"job":1}`, "plain text"}) {
		t.Fatalf("jobs = %#v", server.Value("jobs"))
	}

	// Pop from the tail, then the head; an element that is JSON is decoded.
	wantRedisItems(t, "pop tail", runRedis(t, server, map[string]any{"operation": "pop", "list": "jobs", "tail": true}),
		map[string]any{"propertyName": "plain text"})
	wantRedisItems(t, "pop head", runRedis(t, server, map[string]any{"operation": "pop", "list": "jobs", "propertyName": "job"}),
		map[string]any{"job": "first"})
	wantRedisItems(t, "pop json", runRedis(t, server, map[string]any{"operation": "pop", "list": "jobs", "propertyName": "data.job"}),
		map[string]any{"data": map[string]any{"job": map[string]any{"job": float64(1)}}})
	wantRedisItems(t, "pop of an empty list", runRedis(t, server, map[string]any{"operation": "pop", "list": "jobs"}),
		map[string]any{"propertyName": nil})

	wantRedisItems(t, "publish", runRedis(t, server, map[string]any{"operation": "publish", "channel": "events", "messageData": "hello"}, incoming),
		map[string]any{"id": "7"})
	if got := redisCommand(server, "PUBLISH"); got != "PUBLISH events hello" {
		t.Errorf("PUBLISH = %q", got)
	}
}

func TestRedisKeysListsNamesOrValuesWithoutSendingKEYS(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("user:1", "Ada")
	server.Put("user:2", map[string]string{"name": "Lin"})
	server.Put("user:3", []string{"a", "b"})
	server.Put("order:1", "kept out")

	wantRedisItems(t, "names", runRedis(t, server, map[string]any{"operation": "keys", "keyPattern": "user:*", "getValues": false}),
		map[string]any{"keys": []any{"user:1", "user:2", "user:3"}})
	// Get Values is on unless the node says otherwise, as an n8n export leaves it out.
	wantRedisItems(t, "values", runRedis(t, server, map[string]any{"operation": "keys", "keyPattern": "user:*"}),
		map[string]any{"user:1": "Ada", "user:2": map[string]any{"name": "Lin"}, "user:3": []any{"a", "b"}})
	if server.Sent("KEYS") || !server.Sent("SCAN") {
		t.Errorf("KEYS sent = %v, SCAN sent = %v; the keyspace must be walked, not dumped", server.Sent("KEYS"), server.Sent("SCAN"))
	}
}

func TestRedisKeysStopsAtItsCapAndSaysSo(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	for index := range nodes.RedisMaxKeys + 250 {
		server.Put(fmt.Sprintf("bulk:%05d", index), "v")
	}
	documents := runRedis(t, server, map[string]any{"operation": "keys", "keyPattern": "bulk:*", "getValues": false})
	if len(documents) != 2 {
		t.Fatalf("got %d items, want the keys and a truncation notice", len(documents))
	}
	if names, _ := documents[0]["keys"].([]any); len(names) != nodes.RedisMaxKeys {
		t.Errorf("returned %d keys, want the cap of %d", len(names), nodes.RedisMaxKeys)
	}
	if documents[1]["$truncated"] != true || documents[1]["maxKeys"] != float64(nodes.RedisMaxKeys) {
		t.Errorf("notice = %#v, want $truncated with the cap", documents[1])
	}

	// A pattern under the cap carries no notice.
	if documents := runRedis(t, server, map[string]any{"operation": "keys", "keyPattern": "bulk:0000?", "getValues": false}); len(documents) != 1 {
		t.Errorf("a small match returned %d items, want 1", len(documents))
	}
}

func TestRedisKeysRefusesValuesLargerThanOneItemMayHold(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.Put("blob:1", strings.Repeat("a", 1500))
	server.Put("blob:2", strings.Repeat("b", 1500))
	policy := redisPolicy(server)
	policy.MaxResponseBytes = 2000 // each value fits a reply; the two together do not fit an item

	_, err := runRedisWith(t, policy, redisCredential(server, nil), map[string]any{"operation": "keys", "keyPattern": "blob:*"})
	if err == nil || !strings.Contains(err.Error(), "narrow the pattern") {
		t.Fatalf("error = %v, want the values refused with what to do", err)
	}
	// The names alone are still available.
	output, err := runRedisWith(t, policy, redisCredential(server, nil), map[string]any{"operation": "keys", "keyPattern": "blob:*", "getValues": false})
	if err != nil || len(output[0]) != 1 {
		t.Fatalf("names-only output = %#v, %v", output, err)
	}
}

func TestRedisInfoIsAskedOnceAndFlattened(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	// No operation set: Info is n8n's default.
	documents := runRedis(t, server, map[string]any{},
		workflow.Item{JSON: map[string]any{"n": 1}}, workflow.Item{JSON: map[string]any{"n": 2}}, workflow.Item{JSON: map[string]any{"n": 3}})
	wantRedisItems(t, "info", documents, map[string]any{
		"redis_version": "7.2.4",
		"tcp_port":      float64(6379),
		"db0":           map[string]any{"keys": float64(3), "expires": float64(1), "avg_ttl": float64(0)},
	})
	sent := 0
	for _, command := range server.Commands() {
		if command[0] == "INFO" {
			sent++
		}
	}
	if sent != 1 {
		t.Errorf("INFO was sent %d times for three items, want 1", sent)
	}
}

func TestRedisNamesAnOperationItDoesNotRunBeforeItConnects(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	_, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), map[string]any{"operation": "zadd", "key": "k"})
	if err == nil || !strings.Contains(err.Error(), `operation "zadd" is not supported by the Redis node`) {
		t.Fatalf("error = %v, want the operation named", err)
	}
	_, err = runRedisWith(t, redisPolicy(server), redisCredential(server, nil), map[string]any{"operation": "get"})
	if err == nil || !strings.Contains(err.Error(), "key is required") {
		t.Fatalf("error = %v, want the missing key named", err)
	}
	if received := server.Commands(); len(received) != 0 {
		t.Fatalf("the server received %v from a node that could not run", received)
	}
}

func TestRedisLogsInWithItsCredentialAndSelectsItsDatabase(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.RequireLogin("app", "s3cret-value")
	credential := redisCredential(server, map[string]string{"user": "app", "password": "s3cret-value", "database": "3"})
	if _, err := runRedisWith(t, redisPolicy(server), credential, map[string]any{"operation": "set", "key": "k", "value": "v"}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	commands := server.Commands()
	if strings.Join(commands[0], " ") != "AUTH app s3cret-value" || strings.Join(commands[1], " ") != "SELECT 3" {
		t.Fatalf("commands = %v, want the login then the database", commands[:2])
	}

	// A wrong password fails the node on the login, without echoing it.
	wrong := redisCredential(server, map[string]string{"user": "app", "password": "not-the-password"})
	_, err := runRedisWith(t, redisPolicy(server), wrong, map[string]any{"operation": "get", "key": "k"})
	if err == nil || !strings.Contains(err.Error(), "login failed") || strings.Contains(err.Error(), "not-the-password") {
		t.Fatalf("error = %v, want a login failure that does not carry the password", err)
	}
	if server.Sent("GET") {
		t.Fatal("GET was sent on a connection that never logged in")
	}

	// A credential of another type is not a Redis login.
	other := &stubCredentials{credential: engine.Credential{ID: "cred-redis", Name: "Mail", Type: "smtp", Fields: map[string]string{"host": server.Host()}}}
	if _, err := runRedisWith(t, redisPolicy(server), other, map[string]any{"operation": "info"}); err == nil || !strings.Contains(err.Error(), "smtp credential") {
		t.Fatalf("error = %v, want the wrong credential type named", err)
	}
}

// The host guard, through the node. Each refused case points at an address
// where a server really is listening, so a refusal that reached the network
// would show up as a command received.
func TestRedisRefusesAHostTheOutboundPolicyDoesNotAllow(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	parameters := map[string]any{"operation": "set", "key": "k", "value": "v"}

	for name, test := range map[string]struct {
		policy     safehttp.Policy
		credential *stubCredentials
	}{
		"loopback under the default policy": {
			policy: safehttp.DefaultPolicy(), credential: redisCredential(server, nil),
		},
		"a different loopback address than the one allowed": {
			policy: redisPolicy(server), credential: redisCredential(server, map[string]string{"host": "127.0.0.2"}),
		},
		"the allowed address on a different port": {
			policy: redisPolicy(server), credential: redisCredential(server, map[string]string{"port": "1"}),
		},
		"a private address": {
			policy: redisPolicy(server), credential: redisCredential(server, map[string]string{"host": "10.0.0.5"}),
		},
		"the cloud metadata address": {
			policy: redisPolicy(server), credential: redisCredential(server, map[string]string{"host": "169.254.169.254"}),
		},
		"a credential scoped to another host": {
			policy: redisPolicy(server), credential: func() *stubCredentials {
				scoped := redisCredential(server, nil)
				scoped.credential.AllowedDomains = []string{"redis.example.test"}
				return scoped
			}(),
		},
	} {
		_, err := runRedisWith(t, test.policy, test.credential, parameters)
		if !errors.Is(err, safehttp.ErrBlocked) {
			t.Errorf("%s: error = %v, want safehttp.ErrBlocked", name, err)
		}
	}
	if received := server.Commands(); len(received) != 0 {
		t.Fatalf("the server received %v from runs that should have been refused", received)
	}

	// The one endpoint the operator named is the one that works.
	if _, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), parameters); err != nil {
		t.Fatalf("the allowed endpoint was refused: %v", err)
	}
}

func TestRedisGivesUpOnACommandTheServerNeverAnswers(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	server.NeverAnswer("GET")
	policy := redisPolicy(server)
	policy.Timeout = 150 * time.Millisecond

	started := time.Now()
	_, err := runRedisWith(t, policy, redisCredential(server, nil), map[string]any{"operation": "get", "key": "k", "keyType": "string"})
	if err == nil || !strings.Contains(err.Error(), "did not answer GET") {
		t.Fatalf("error = %v, want the timeout", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("the node waited %s for a server that never answered", elapsed)
	}
}

// With a condition Redis decides whether the value is stored, in the one
// command that stores it, and the item says so.
func TestRedisStoresOnACondition(t *testing.T) {
	t.Parallel()

	server := redistest.Start(t)
	set := func(condition, value string) any {
		t.Helper()
		items := runRedis(t, server, map[string]any{"operation": "set", "key": "lock", "keyType": "string", "value": value,
			"expire": true, "ttl": float64(30), "condition": condition}, workflow.Item{JSON: map[string]any{"order": "7"}})
		if len(items) != 1 || items[0]["order"] != "7" {
			t.Fatalf("items = %v, want the item that came in", items)
		}
		return items[0]["stored"]
	}
	if set("ifExists", "a") != false || set("ifMissing", "b") != true || set("ifMissing", "c") != false || set("ifExists", "d") != true {
		t.Error("the conditions were not told apart")
	}
	if set("always", "e") != nil {
		t.Error("an unconditional set says whether it stored")
	}
	if command := redisCommand(server, "SET"); command != "SET lock a EX 30 XX" {
		t.Errorf("sent %q, want the condition in the command", command)
	}
	wantRedisItems(t, "read back", runRedis(t, server, map[string]any{"operation": "get", "key": "lock", "propertyName": "v"}), map[string]any{"v": "e"})
	for name, parameters := range map[string]map[string]any{
		"a hash":             {"operation": "set", "key": "h", "keyType": "hash", "value": map[string]any{"a": "1"}, "condition": "ifMissing"},
		"a lock without end": {"operation": "set", "key": "h", "keyType": "string", "value": "x", "condition": "ifMissing", "expire": true, "ttl": "5m"},
		"a condition of old": {"operation": "set", "key": "h", "keyType": "string", "value": "x", "condition": "maybe"},
	} {
		if _, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), parameters); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// With Expire on, a key that gets no end would stay for ever, and nobody would
// know: a session, a code, a count of tries.
func TestRedisRefusesATTLThatIsNoTime(t *testing.T) {
	t.Parallel()
	server := redistest.Start(t)
	for _, ttl := range []any{"5m", "", nil, 0.0, -1.0, "300.5", 300.5, " 30 "} {
		for _, operation := range []string{"set", "incr"} {
			key := strings.TrimSpace(fmt.Sprintf("%s-%v", operation, ttl))
			_, err := runRedisWith(t, redisPolicy(server), redisCredential(server, nil), map[string]any{
				"operation": operation, "key": key, "value": "x", "expire": true, "ttl": ttl})
			want := map[any]string{"": "60", nil: "60", "300.5": "300", 300.5: "300", " 30 ": "30"}[ttl]
			if want == "" {
				if err == nil || !strings.Contains(err.Error(), "TTL") {
					t.Errorf("%s with a TTL of %#v: error = %v, want it refused", operation, ttl, err)
				}
				if got := server.Value(key); got != nil {
					t.Errorf("%s with a TTL of %#v wrote %v", operation, ttl, got)
				}
				continue
			}
			if got := server.TTL(key); err != nil || got != want {
				t.Errorf("%s with a TTL of %#v: %v, ttl = %q, want %s", operation, ttl, err, got, want)
			}
		}
	}
}
