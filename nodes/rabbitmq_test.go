package nodes

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func rabbitMQNode(parameters map[string]any) workflow.Node {
	return workflow.Node{ID: "in", Name: "RabbitMQ Trigger", Type: RabbitMQTriggerNodeType, TypeVersion: workflow.V(1), Parameters: parameters}
}

func itemOf(t *testing.T, options map[string]any, delivery amqp.Delivery) string {
	t.Helper()
	trigger, err := readRabbitMQTrigger(rabbitMQNode(map[string]any{"queue": "q", "options": options}))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(trigger.message(delivery).Item())
	if err != nil {
		t.Fatalf("the item cannot be stored: %v", err)
	}
	return string(encoded)
}

func TestAMessageAsARunReceivesIt(t *testing.T) {
	t.Parallel()
	delivery := amqp.Delivery{
		Body: []byte(`{"order": 9007199254740993, "note": "a <b>"}`), Exchange: "shop", RoutingKey: "order.new", ConsumerTag: "kilasflow", DeliveryTag: 7, Redelivered: true,
		ContentType: "application/json", MessageId: "m-1", CorrelationId: "c-1", ReplyTo: "back", Priority: 3, DeliveryMode: 2,
		Timestamp: time.Unix(1_790_000_000, 0),
	}
	fields := `"fields":{"consumerTag":"kilasflow","deliveryTag":7,"exchange":"shop","redelivered":true,"routingKey":"order.new"},` +
		`"properties":{"contentType":"application/json","correlationId":"c-1","deliveryMode":2,"headers":{},"messageId":"m-1","priority":3,"replyTo":"back","timestamp":1790000000}}`
	if got, want := itemOf(t, nil, delivery), `{"content":"{\"order\": 9007199254740993, \"note\": \"a \u003cb\u003e\"}",`+fields; got != want {
		t.Errorf("item = %s\nwant %s", got, want)
	}
	if got, want := itemOf(t, map[string]any{"jsonParseBody": true}, delivery), `{"content":{"order":9007199254740993,"note":"a \u003cb\u003e"},`+fields; got != want {
		t.Errorf("parsed item = %s\nwant %s", got, want)
	}
	only := map[string]any{"jsonParseBody": true, "onlyContent": true}
	for body, want := range map[string]string{
		`{"order": 9007199254740993}`: `{"order":9007199254740993}`,
		`[1, 2]`:                      `{"content":[1,2]}`,
		`null`:                        `{"content":null}`,
		`not json`:                    `{"content":"not json"}`,
		``:                            `{"content":""}`,
		"\x00text":                    `{"content":"\u0000text"}`,
		"\xff\xfe":                    `{"content":"//4=","contentIsBase64":true}`,
	} {
		if got := itemOf(t, only, amqp.Delivery{Body: []byte(body)}); got != want {
			t.Errorf("only the content of %q = %s, want %s", body, got, want)
		}
	}
}

// JSON can be nested so deep that it is valid and cannot be written again, or
// is written and cannot be read by the run.
func TestAMessageThatIsNestedTooDeepStaysText(t *testing.T) {
	t.Parallel()
	for depth, text := range map[int]bool{1000: false, 1001: true, 9999: true, 10_000: true, 10_001: true} {
		body := strings.Repeat("[", depth) + strings.Repeat("]", depth)
		for _, onlyContent := range []bool{false, true} {
			item := itemOf(t, map[string]any{"jsonParseBody": true, "onlyContent": onlyContent}, amqp.Delivery{Body: []byte(body)})
			var read struct{ Content any }
			if err := json.Unmarshal([]byte(item), &read); err != nil {
				t.Fatalf("%d deep: %v", depth, err)
			}
			if _, isText := read.Content.(string); isText != text {
				t.Errorf("%d deep: content is %T, want text: %v", depth, read.Content, text)
			}
		}
	}
}

// Whatever a publisher puts into a header, its message can be stored: one that
// could not would come again for ever.
func TestEveryHeaderValueCanBeStored(t *testing.T) {
	t.Parallel()
	deep := amqp.Table{"end": "here"}
	for range 40 {
		deep = amqp.Table{"in": []any{deep}}
	}
	got := itemOf(t, nil, amqp.Delivery{Headers: amqp.Table{
		"x-death": []any{amqp.Table{"count": int64(2), "time": time.Unix(1_790_000_000, 0)}},
		"decimal": amqp.Decimal{Scale: 2, Value: -1205}, "small": amqp.Decimal{Scale: 4, Value: 5}, "whole": amqp.Decimal{Value: 12},
		"nan": math.NaN(), "infinite": float32(math.Inf(1)), "bytes": []byte{0xff}, "text": "gr\xfcn", "far": time.Unix(math.MaxInt64/2, 0),
		"none": nil, "yes": true, "byte": uint8(9), "deep": deep,
	}})
	for _, want := range []string{
		`"x-death":[{"count":2,"time":"2026-09-21T14:13:20Z"}]`, `"decimal":-12.05`, `"small":0.0005`, `"whole":12,`,
		`"nan":"NaN"`, `"infinite":"+Inf"`, `"bytes":"/w=="`, `"text":"Z3L8bg=="`, `"far":4611686018427387903`, `"none":null`, `"yes":true`, `"byte":9`,
	} {
		if !strings.Contains(got+",", want) {
			t.Errorf("item = %s\nwant %s in it", got, want)
		}
	}
	if strings.Contains(got, "here") {
		t.Error("a header was followed without an end")
	}
}

func TestAMessageIsNamedByItsIDAndWhatItSays(t *testing.T) {
	t.Parallel()
	message := amqp.Delivery{MessageId: "1", Exchange: "e", RoutingKey: "k", Body: []byte("one")}
	again := message
	again.DeliveryTag, again.Redelivered = 9, true
	if rabbitMQKey(message) == "" || rabbitMQKey(message) != rabbitMQKey(again) {
		t.Error("a message that comes again has another key")
	}
	seen := map[string]bool{rabbitMQKey(message): true}
	for _, other := range []amqp.Delivery{
		{MessageId: "2", Exchange: "e", RoutingKey: "k", Body: []byte("one")},
		{MessageId: "1", Exchange: "e", RoutingKey: "k", Body: []byte("two")},
		{MessageId: "1", Exchange: "ek", RoutingKey: "", Body: []byte("one")},
		{MessageId: "1", Exchange: "", RoutingKey: "ek", Body: []byte("one")},
	} {
		if key := rabbitMQKey(other); seen[key] {
			t.Errorf("%+v has the key of another message", other)
		} else {
			seen[key] = true
		}
	}
	if key := rabbitMQKey(amqp.Delivery{Body: []byte("one")}); key != "" {
		t.Errorf("key = %q for a message without an ID, want none", key)
	}
}

func TestTheRabbitMQTriggerRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	for want, parameters := range map[string]map[string]any{
		"queue is required":                    {"queue": " "},
		"queue cannot be an expression":        {"queue": map[string]any{"mode": "expression", "value": "{{ $env.QUEUE }}"}},
		"queue is longer":                      {"queue": strings.Repeat("q", 256)},
		"parallelMessages must be a whole":     {"queue": "q", "options": map[string]any{"parallelMessages": float64(-1)}},
		"parallelMessages must be a whole ":    {"queue": "q", "options": map[string]any{"parallelMessages": 1.5}},
		"parallelMessages must be a whole n":   {"queue": "q", "options": map[string]any{"parallelMessages": float64(101)}},
		"parallelMessages cannot be an expres": {"queue": "q", "options": map[string]any{"parallelMessages": map[string]any{"mode": "expression", "value": "{{ 5 }}"}}},
	} {
		if err := validateRabbitMQTrigger(rabbitMQNode(parameters)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: error = %v, want %q", parameters, err, want)
		}
	}
	if err := validateRabbitMQTrigger(rabbitMQNode(map[string]any{"queue": "q", "createQueue": true, "options": map[string]any{"parallelMessages": float64(100)}})); err != nil {
		t.Error(err)
	}
}
