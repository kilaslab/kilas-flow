package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl/plain"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func kafkaTestNode(parameters map[string]any) workflow.Node {
	return workflow.Node{ID: "kafka", Name: "Kafka Trigger", Type: KafkaTriggerNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{KafkaCredentialType: "cred"}}
}

func TestTheKafkaTriggerRefusesWhatItCannotConsume(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"complete":           {map[string]any{"topic": "orders.v1_new-2", "groupId": "kilas flow/1"}, ""},
		"no topic":           {map[string]any{"groupId": "g"}, "topic is required"},
		"no group":           {map[string]any{"topic": "orders"}, "groupId is required"},
		"a pattern":          {map[string]any{"topic": "orders.*", "groupId": "g"}, "not a name Kafka accepts"},
		"two topics":         {map[string]any{"topic": "orders,refunds", "groupId": "g"}, "not a name Kafka accepts"},
		"a dot":              {map[string]any{"topic": ".", "groupId": "g"}, "not a name Kafka accepts"},
		"a long topic":       {map[string]any{"topic": strings.Repeat("a", 250), "groupId": "g"}, "not a name Kafka accepts"},
		"a long group":       {map[string]any{"topic": "orders", "groupId": strings.Repeat("a", 256)}, "groupId is longer"},
		"a topic to compute": {map[string]any{"topic": map[string]any{"mode": "expression", "value": "{{ $vars.topic }}"}, "groupId": "g"}, "topic cannot be an expression"},
		"an option to compute": {map[string]any{"topic": "orders", "groupId": "g",
			"options": map[string]any{"fromBeginning": map[string]any{"mode": "expression", "value": "{{ true }}"}}}, "options.fromBeginning cannot be an expression"},
	} {
		err := validateKafkaTrigger(kafkaTestNode(test.parameters))
		if (test.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}

// What a run starts with, as it is stored.
func TestAKafkaMessageBecomesAnItem(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 24, 7, 8, 9, 120e6, time.UTC)
	record := func(key, value []byte, headers ...kgo.RecordHeader) *kgo.Record {
		return &kgo.Record{Topic: "orders", Partition: 2, Offset: 41, Timestamp: at, Key: key, Value: value, Headers: headers}
	}
	const place = `"offset":41,"partition":2,"timestamp":"2026-12-24T07:08:09.120Z","topic":"orders"`
	for name, test := range map[string]struct {
		trigger kafkaTrigger
		record  *kgo.Record
		want    string
	}{
		"text": {kafkaTrigger{}, record([]byte("k"), []byte("héllo")),
			`{"key":"k","message":"héllo",` + place + `}`},
		"JSON stays text unless asked for": {kafkaTrigger{}, record(nil, []byte(`{"a":1}`)),
			`{"key":null,"message":"{\"a\":1}",` + place + `}`},
		"JSON, with its numbers as written": {kafkaTrigger{parseMessage: true}, record(nil, []byte(` {"id":12345678901234567890,"p":1.10} `)),
			`{"key":null,"message":{"id":12345678901234567890,"p":1.10},` + place + `}`},
		"not JSON although asked for": {kafkaTrigger{parseMessage: true}, record(nil, []byte(`{"a":`)),
			`{"key":null,"message":"{\"a\":",` + place + `}`},
		"a tombstone": {kafkaTrigger{parseMessage: true}, record([]byte("k"), nil),
			`{"key":"k","message":null,` + place + `}`},
		"an empty text is no tombstone": {kafkaTrigger{parseMessage: true}, record([]byte{}, []byte{}),
			`{"key":"","message":"",` + place + `}`},
		"bytes": {kafkaTrigger{parseMessage: true}, record([]byte{0xff, 0}, []byte{0x89, 'P', 'N', 'G'}),
			`{"key":"/wA=","keyIsBase64":true,"message":"iVBORw==","messageIsBase64":true,` + place + `}`},
		"headers": {kafkaTrigger{returnHeaders: true}, record(nil, []byte("m"), kgo.RecordHeader{Key: "source", Value: []byte("shop")},
			kgo.RecordHeader{Key: "tag", Value: []byte("a")}, kgo.RecordHeader{Key: "tag", Value: []byte{0xfe}}, kgo.RecordHeader{Key: "none"}),
			`{"headers":{"none":null,"source":"shop","tag":["a","/g=="]},"headersInBase64":["tag"],"key":null,"message":"m",` + place + `}`},
		"headers are left out unless asked for": {kafkaTrigger{}, record(nil, []byte("m"), kgo.RecordHeader{Key: "source", Value: []byte("shop")}),
			`{"key":null,"message":"m",` + place + `}`},
		"only the message": {kafkaTrigger{parseMessage: true, onlyMessage: true, returnHeaders: true}, record([]byte("k"), []byte(`{"id":7,"to":{"x":1}}`)),
			`{"id":7,"to":{"x":1}}`},
		"only a message that is no object": {kafkaTrigger{parseMessage: true, onlyMessage: true}, record([]byte("k"), []byte(`[1,2]`)),
			`{"message":[1,2]}`},
		"only a tombstone": {kafkaTrigger{parseMessage: true, onlyMessage: true}, record([]byte("k"), nil), `{"message":null}`},
		"only text":        {kafkaTrigger{onlyMessage: true}, record([]byte("k"), []byte(`{"id":7}`)), `{"message":"{\"id\":7}"}`},
		"only bytes":       {kafkaTrigger{onlyMessage: true}, record([]byte("k"), []byte{0xff}), `{"message":"/w==","messageIsBase64":true}`},
		"no time": {kafkaTrigger{}, &kgo.Record{Topic: "t", Timestamp: time.UnixMilli(-1), Value: []byte("m")},
			`{"key":null,"message":"m","offset":0,"partition":0,"timestamp":null,"topic":"t"}`},
		"a time out of range": {kafkaTrigger{}, &kgo.Record{Topic: "t", Timestamp: time.UnixMilli(1 << 60), Value: []byte("m")},
			`{"key":null,"message":"m","offset":0,"partition":0,"timestamp":null,"topic":"t"}`},
	} {
		message := test.trigger.message(test.record)
		got, err := json.Marshal(message.Item())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var one, other any
		_ = json.Unmarshal(got, &one)
		_ = json.Unmarshal([]byte(test.want), &other)
		if !reflect.DeepEqual(one, other) || strings.Contains(test.want, "12345678901234567890") && !strings.Contains(string(got), "12345678901234567890") {
			t.Errorf("%s:\n got %s\nwant %s", name, got, test.want)
		}
		if !message.Repeat || message.Key == "" {
			t.Errorf("%s: a record has to be compared with the stored ones", name)
		}
	}
}

// JSON that can be read once and not be stored or read again would have its
// message come back for ever.
func TestAKafkaMessageNestedTooDeepStaysText(t *testing.T) {
	t.Parallel()
	for depth, parsed := range map[int]bool{1000: true, 1001: false, 10_000: false} {
		text := strings.Repeat("[", depth) + strings.Repeat("]", depth)
		for _, only := range []bool{false, true} {
			message := kafkaTrigger{parseMessage: true, onlyMessage: only}.message(&kgo.Record{Topic: "orders", Value: []byte(text)})
			if _, isRaw := message.JSON["message"].(json.RawMessage); isRaw != parsed {
				t.Errorf("%d levels: message is %T", depth, message.JSON["message"])
			}
			stored, err := json.Marshal(message.JSON)
			var read map[string]any
			if err != nil || json.Unmarshal(stored, &read) != nil {
				t.Errorf("%d levels: it cannot be stored and read again (%v)", depth, err)
			}
		}
	}
}

func TestAKafkaRecordKeepsItsKeyAndSharesItWithNoOther(t *testing.T) {
	t.Parallel()
	base := kgo.Record{Topic: "orders", Partition: 1, Offset: 5, Timestamp: time.UnixMilli(1000), Key: []byte("k"), Value: []byte("v")}
	again := base
	again.Headers, again.LeaderEpoch = []kgo.RecordHeader{{Key: "h"}}, 9
	if kafkaKey(&base) != kafkaKey(&again) {
		t.Error("the same record has two keys")
	}
	seen := map[string]string{kafkaKey(&base): "the record"}
	for name, change := range map[string]func(*kgo.Record){
		"topic":               func(record *kgo.Record) { record.Topic = "refunds" },
		"partition":           func(record *kgo.Record) { record.Partition = 2 },
		"offset":              func(record *kgo.Record) { record.Offset = 6 },
		"timestamp":           func(record *kgo.Record) { record.Timestamp = time.UnixMilli(1001) },
		"key":                 func(record *kgo.Record) { record.Key = []byte("kv") },
		"value":               func(record *kgo.Record) { record.Value = []byte("w") },
		"a split elsewhere":   func(record *kgo.Record) { record.Key, record.Value = []byte("kv"), nil },
		"an empty value":      func(record *kgo.Record) { record.Value = []byte{} },
		"no value":            func(record *kgo.Record) { record.Value = nil },
		"no key and no value": func(record *kgo.Record) { record.Key, record.Value = nil, nil },
	} {
		changed := base
		change(&changed)
		if other, taken := seen[kafkaKey(&changed)]; taken {
			t.Errorf("another %s has the key of %s", name, other)
		}
		seen[kafkaKey(&changed)] = name
	}
}

// kafkaCredentials is a resolver with one credential.
type kafkaCredentials struct{ credential engine.Credential }

func (one kafkaCredentials) ResolveCredential(context.Context, string) (engine.Credential, error) {
	return one.credential, nil
}

// A topic that is deleted and created again takes the group's offsets with it.
// What was sent to it before the trigger was back came while the trigger was
// active, so it is not passed over, though Read From Beginning is off.
func TestAKafkaTopicCreatedAgainIsReadFromItsBeginning(t *testing.T) {
	t.Parallel()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "orders"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = cluster.ListenAddrs()
	handler := NewKafkaConsumer(policy)

	send := func(text string) {
		t.Helper()
		writer, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.DefaultProduceTopic("orders"))
		if err != nil {
			t.Fatal(err)
		}
		defer writer.Close()
		if err := writer.ProduceSync(context.Background(), kgo.StringRecord(text)).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	refuse := errors.New("not now")
	attempt := func(until string, answer error, connected func()) (got []string, result error) {
		ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		result = handler.Consume(ctx, consumer.Claim{
			TriggerID: "row", TenantID: "acme", Node: kafkaTestNode(map[string]any{"topic": "orders", "groupId": "g"}),
			Request: engine.Request{
				Execution:   engine.ExecutionContext{TenantID: "acme"},
				Credentials: kafkaCredentials{engine.Credential{ID: "cred", Type: KafkaCredentialType, Fields: map[string]string{"brokers": cluster.ListenAddrs()[0], "ssl": "false"}}},
			},
			Connected: sync.OnceFunc(connected),
		}, func(_ context.Context, message consumer.Message) error {
			got = append(got, message.JSON["message"].(string))
			if got[len(got)-1] != until {
				return nil
			}
			if answer == nil {
				stop()
			}
			return answer
		})
		return got, result
	}

	send("before")
	got, err := attempt("first", refuse, func() { send("first") })
	if !errors.Is(err, refuse) || !reflect.DeepEqual(got, []string{"first"}) {
		t.Fatalf("Consume = %v, %v", got, err)
	}
	admin, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	deletion := kmsg.NewPtrDeleteTopicsRequest()
	topic := kmsg.NewDeleteTopicsRequestTopic()
	topic.Topic = kmsg.StringPtr("orders")
	deletion.Topics, deletion.TopicNames = append(deletion.Topics, topic), []string{"orders"}
	if _, err := deletion.RequestWith(context.Background(), admin); err != nil {
		t.Fatal(err)
	}
	// The in-memory cluster keeps the offsets of a deleted topic; Kafka does not.
	forget := kmsg.NewPtrDeleteGroupsRequest()
	forget.Groups = []string{"g"}
	if _, err := forget.RequestWith(context.Background(), admin); err != nil {
		t.Fatal(err)
	}
	creation := kmsg.NewPtrCreateTopicsRequest()
	created := kmsg.NewCreateTopicsRequestTopic()
	created.Topic, created.NumPartitions, created.ReplicationFactor = "orders", 1, 1
	creation.Topics = append(creation.Topics, created)
	if _, err := creation.RequestWith(context.Background(), admin); err != nil {
		t.Fatal(err)
	}
	send("second")
	send("third")
	got, err = attempt("third", nil, func() {})
	if err != nil || !reflect.DeepEqual(got, []string{"second", "third"}) {
		t.Fatalf("Consume after the topic was created again = %v, %v", got, err)
	}
	// Stopped in order, it is forgotten: a trigger that is switched on again
	// later begins like a new one.
	if len(handler.memories) != 0 {
		t.Errorf("the handler still remembers %v", handler.memories)
	}
}

// A trigger stopped during the pause after a failure tells the handler nothing.
func TestTheKafkaHandlerForgetsATriggerThatDoesNotComeBack(t *testing.T) {
	t.Parallel()
	handler := NewKafkaConsumer(safehttp.DefaultPolicy())
	now := time.Now()
	for _, trigger := range []string{"gone", "back", "standing"} {
		handler.remember(trigger)
	}
	kept := handler.remember("standing")
	handler.pause("gone", now)
	handler.pause("back", now.Add(kafkaRemembered/2))
	handler.pause("other", now.Add(kafkaRemembered+time.Minute))
	if len(handler.memories) != 2 || handler.memories["back"] == nil || handler.remember("standing") != kept {
		t.Errorf("the handler remembers %v, want the one that may come back and the one that never left", handler.memories)
	}
}

// What the consumer service is told decides whether the trigger is tried every
// minute, and a message handed out again each time.
func TestAKafkaFailureThatNeedsAPersonIsMarked(t *testing.T) {
	t.Parallel()
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "orders"), kfake.EnableSASL(), kfake.Superuser("PLAIN", "app", "right"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	writer, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.SASL(plain.Auth{User: "app", Pass: "right"}.AsMechanism()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(writer.Close)
	if err := writer.ProduceSync(context.Background(), &kgo.Record{Topic: "orders", Value: make([]byte, 2000)}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = append(cluster.ListenAddrs(), "127.0.0.1:1")
	refuse := errors.New("the database is away")
	for name, test := range map[string]struct {
		topic   string
		change  map[string]string
		limit   int64
		policy  safehttp.Policy
		lasting bool
		says    string
		code    triggerproblem.Code
	}{
		"a refused login":                {"orders", map[string]string{"password": "wrong"}, 0, policy, true, "login failed", triggerproblem.LoginRefused},
		"no such topic":                  {"refunds", nil, 0, policy, true, "does not exist", triggerproblem.NotFound},
		"a message too large":            {"orders", nil, 1000, policy, true, "webhook.max_body_bytes", triggerproblem.TooLarge},
		"a broker it may not ask":        {"orders", nil, 0, safehttp.DefaultPolicy(), true, "resolved to 127.0.0.1", triggerproblem.AddressNotAllowed},
		"a list of brokers that is none": {"orders", map[string]string{"brokers": "kafka://x"}, 0, policy, true, "not a port number", triggerproblem.CredentialUnusable},
		"no such name of a topic":        {"orders,refunds", nil, 0, policy, true, "not a name Kafka accepts", triggerproblem.Other},
		"a broker that is away":          {"orders", map[string]string{"brokers": "127.0.0.1:1"}, 0, policy, false, "cannot be reached", triggerproblem.Unreachable},
		"a store that fails":             {"orders", nil, 0, policy, false, refuse.Error(), triggerproblem.Other},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fields := map[string]string{"brokers": cluster.ListenAddrs()[0], "ssl": "false", "authentication": "true", "saslMechanism": "plain", "username": "app", "password": "right"}
			maps.Copy(fields, test.change)
			budget := consumer.NewBudget(4 << 20)
			err := NewKafkaConsumer(test.policy).Consume(context.Background(), consumer.Claim{
				Budget: budget, TriggerID: name, TenantID: "acme", MaxMessageBytes: test.limit, Connected: func() {},
				Node: kafkaTestNode(map[string]any{"topic": test.topic, "groupId": name, "options": map[string]any{"fromBeginning": true}}),
				Request: engine.Request{
					Execution:   engine.ExecutionContext{TenantID: "acme"},
					Credentials: kafkaCredentials{engine.Credential{ID: "cred", Type: KafkaCredentialType, Fields: fields}},
				},
			}, func(context.Context, consumer.Message) error { return refuse })
			if err == nil || consumer.IsLasting(err) != test.lasting || !strings.Contains(err.Error(), test.says) {
				t.Errorf("Consume = %v, lasting %v, want %v and %q", err, consumer.IsLasting(err), test.lasting, test.says)
			}
			if got := triggerproblem.Of(err); got != test.code {
				t.Errorf("it is told as %q, want %q", got, test.code)
			}
			// All a workspace may have is free again.
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if _, err := budget.Acquire(ctx, "acme", 1<<20); err != nil {
				t.Errorf("the consumer kept a part of the budget: %v", err)
			}
		})
	}
}

func TestTheKafkaTriggerNeedsACredentialOfItsOwnType(t *testing.T) {
	t.Parallel()
	handler := NewKafkaConsumer(safehttp.DefaultPolicy())
	parameters := map[string]any{"topic": "orders", "groupId": "g"}
	scoped := engine.Credential{ID: "cred", Type: KafkaCredentialType, AllowedDomains: []string{"kafka.example"},
		Fields: map[string]string{"brokers": "elsewhere.example:9092"}}
	other := engine.Credential{ID: "cred", Type: "redis", Name: "cache"}
	bare := kafkaTestNode(parameters)
	bare.Credentials = nil
	for name, test := range map[string]struct {
		node    workflow.Node
		request engine.Request
		want    string
	}{
		"no resolver":              {kafkaTestNode(parameters), engine.Request{}, "not available"},
		"none attached":            {bare, engine.Request{Credentials: kafkaCredentials{scoped}}, "credential holding the brokers is required"},
		"another type":             {kafkaTestNode(parameters), engine.Request{Credentials: kafkaCredentials{other}}, "redis credential"},
		"brokers out of its scope": {kafkaTestNode(parameters), engine.Request{Credentials: kafkaCredentials{scoped}}, "not allowed to reach"},
	} {
		test.request.Execution.TenantID = "acme"
		err := handler.Consume(context.Background(), consumer.Claim{Node: test.node, Request: test.request, Connected: func() {}},
			func(context.Context, consumer.Message) error { return nil })
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
	if _, found := credentials.Lookup(KafkaCredentialType); !found {
		t.Error("the node names a credential type nobody can create")
	}
}
