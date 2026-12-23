package nodes

// The RabbitMQ Trigger: it consumes a queue and starts one run per message.
//
// It does not poll. A subscription stays open for as long as the workflow is
// active, on one process of the deployment, and package consumer keeps it so.
// A message is acknowledged once its run is in the database, so RabbitMQ sends
// again what was not stored, and a message with an ID that it sends again is
// recognised.
//
// The parameter names are n8n's. What a parameter of n8n's trigger does that
// this one does not (wait for the run before the message is taken off the
// queue, bind the queue to an exchange, hand the body over as a file) is
// refused by the importer rather than left out here in silence.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/rabbitmq"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	RabbitMQTriggerExecutorID = "core.rabbitmqTrigger"
	RabbitMQTriggerNodeType   = "kilasflow.rabbitmqTrigger"

	// RabbitMQCredentialType is n8n's own credential ID.
	RabbitMQCredentialType = "rabbitmq"
)

const (
	// rabbitMQPrefetch is how many messages the broker hands over ahead by
	// default. They are stored one at a time, so more of them only save the
	// way to the broker.
	rabbitMQPrefetch    = 10
	rabbitMQMaxPrefetch = 100
	// rabbitMQMaxName is the protocol's own limit for a queue's name.
	rabbitMQMaxName = 255
	// rabbitMQHeaderDepth bounds how deeply a header's tables are followed.
	rabbitMQHeaderDepth = 16
)

func rabbitMQTriggerNode() node.Definition {
	return node.Definition{
		Type:        RabbitMQTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "RabbitMQ Trigger",
		Description: "Starts a workflow for each message in a RabbitMQ queue. The message is taken off the queue once its run is stored.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:rabbit"},
		IconColor:   "#ff6600",
		Subtitle:    "{{ $parameter.queue }}",
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: RabbitMQCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "queue", Label: "Queue", Kind: node.PropertyString, Required: true,
				Description: "The queue to consume. Its name as it is: an expression is not read here.",
			},
			{
				Key: "createQueue", Label: "Create Queue If Missing", Kind: node.PropertyBoolean, Default: false,
				Description: "Create a durable queue of this name if there is none. One that exists is used as it is.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "jsonParseBody", Label: "JSON Parse Body", Kind: node.PropertyBoolean, Default: false,
						Description: "Read the message as JSON. One that is not JSON, or is nested more than 1,000 deep, stays text.",
					},
					{
						Key: "onlyContent", Label: "Only Content", Kind: node.PropertyBoolean, Default: false,
						Description: "Start with the message's content alone, without its fields and properties. Content that is not a JSON object is put under content.",
					},
					{
						Key: "parallelMessages", Label: "Messages Ahead", Kind: node.PropertyNumber, Default: rabbitMQPrefetch,
						TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(rabbitMQMaxPrefetch)},
						Description: "How many messages RabbitMQ hands over before the first of them is stored (its prefetch). Runs are stored one after the other whatever it is; use 1 to share a queue evenly with other consumers.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RabbitMQTriggerExecutorID,
		Validate:       validateRabbitMQTrigger,
	}
}

func validateRabbitMQTrigger(n workflow.Node) error {
	_, err := readRabbitMQTrigger(n)
	return err
}

type rabbitMQTrigger struct {
	subscription rabbitmq.Subscription
	parseBody    bool
	onlyContent  bool
}

func readRabbitMQTrigger(n workflow.Node) (rabbitMQTrigger, error) {
	queue := textValue(n.Parameters["queue"], "")
	options := mapValue(n.Parameters["options"])
	for key, value := range map[string]any{
		"queue": n.Parameters["queue"], "createQueue": n.Parameters["createQueue"],
		"jsonParseBody": options["jsonParseBody"], "onlyContent": options["onlyContent"], "parallelMessages": options["parallelMessages"],
	} {
		if expression.IsExpression(value) {
			return rabbitMQTrigger{}, fmt.Errorf("%s cannot be an expression: the trigger reads it before there is a run", key)
		}
	}
	if strings.TrimSpace(queue) == "" {
		return rabbitMQTrigger{}, errors.New("queue is required")
	}
	if len(queue) > rabbitMQMaxName {
		return rabbitMQTrigger{}, fmt.Errorf("queue is longer than the %d bytes a queue's name can have", rabbitMQMaxName)
	}
	prefetch := rabbitMQPrefetch
	if ahead := options["parallelMessages"]; ahead != nil && ahead != "" {
		number := numberValue(ahead)
		if number < 1 || number > rabbitMQMaxPrefetch || number != math.Trunc(number) {
			return rabbitMQTrigger{}, fmt.Errorf("options.parallelMessages must be a whole number from 1 to %d", rabbitMQMaxPrefetch)
		}
		prefetch = int(number)
	}
	return rabbitMQTrigger{
		subscription: rabbitmq.Subscription{Queue: queue, Prefetch: prefetch, Create: boolValue(n.Parameters["createQueue"])},
		parseBody:    boolValue(options["jsonParseBody"]), onlyContent: boolValue(options["onlyContent"]),
	}, nil
}

// RabbitMQTriggerExecutor hands on the message a run was started with.
type RabbitMQTriggerExecutor struct{}

func (RabbitMQTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// RabbitMQConsumer holds a trigger's subscription open.
type RabbitMQConsumer struct {
	policy safehttp.Policy
}

// NewRabbitMQConsumer builds the trigger's consumer.
func NewRabbitMQConsumer(policy safehttp.Policy) *RabbitMQConsumer {
	return &RabbitMQConsumer{policy: policy}
}

// Consume implements consumer.Handler.
func (handler *RabbitMQConsumer) Consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	err := handler.consume(ctx, claim, deliver)
	var tooLarge *rabbitmq.TooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return consumer.TooLarge(tooLarge.Size, tooLarge.Limit)
	case rabbitmq.IsLasting(err):
		return consumer.Lasting(err)
	}
	return err
}

func (handler *RabbitMQConsumer) consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	trigger, err := readRabbitMQTrigger(claim.Node)
	if err != nil {
		return consumer.Lasting(err)
	}
	credential, err := rabbitMQCredential(ctx, claim)
	if err != nil {
		return err
	}
	connection, err := rabbitmq.Dial(ctx, rabbitmq.Settings{
		Host: credential.Fields["hostname"], Port: credential.Fields["port"],
		User: credential.Fields["username"], Password: credential.Fields["password"], VHost: credential.Fields["vhost"],
		TLS: credentialBool(credential.Fields["ssl"], false), CA: credential.Fields["ca"],
		InsecureCerts: credentialBool(credential.Fields["disableTlsVerification"], false),
		Policy:        handler.policy, AllowedHost: credential.AllowsHost,
		MaxMessageBytes: claim.MaxMessageBytes,
		Room: func(ctx context.Context, bytes int64) (func(), error) {
			return claim.Budget.Acquire(ctx, claim.TenantID, bytes)
		},
	})
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := connection.Subscribe(ctx, trigger.subscription); err != nil {
		return err
	}
	claim.Connected()
	for {
		delivery, err := connection.Next(ctx)
		if err == nil {
			err = deliver(ctx, trigger.message(delivery))
		}
		if err == nil {
			// Also when the trigger is to stop: the run is stored, and the
			// message must not come again.
			err = connection.Ack(delivery)
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func rabbitMQCredential(ctx context.Context, claim consumer.Claim) (engine.Credential, error) {
	if claim.Request.Credentials == nil {
		return engine.Credential{}, errors.New("credentials are not available in this runtime")
	}
	credential, found, err := claim.Request.ResolveAttachedCredential(ctx, irFromNode(claim.Node), RabbitMQCredentialType)
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, consumer.Lasting(errors.New("a RabbitMQ credential holding the server and login is required"))
	}
	if credential.Type != RabbitMQCredentialType {
		return engine.Credential{}, consumer.Lasting(fmt.Errorf("credential %q is a %s credential, which this node cannot log in with", credential.Name, credential.Type))
	}
	return credential, nil
}

// message is what a run starts with, and how the message is known again.
func (trigger rabbitMQTrigger) message(delivery amqp.Delivery) consumer.Message {
	content, encoded := rabbitMQContent(delivery.Body, trigger.parseBody)
	message := consumer.Message{Key: rabbitMQKey(delivery), Repeat: delivery.Redelivered}
	if trigger.onlyContent {
		if raw, ok := content.(json.RawMessage); ok {
			var object map[string]json.RawMessage
			if json.Unmarshal(raw, &object) == nil && object != nil {
				message.JSON = make(map[string]any, len(object))
				for key, value := range object {
					message.JSON[key] = value
				}
				return message
			}
		}
		message.JSON = map[string]any{"content": content}
	} else {
		message.JSON = map[string]any{
			"content": content,
			"fields": map[string]any{
				"exchange": delivery.Exchange, "routingKey": delivery.RoutingKey, "redelivered": delivery.Redelivered,
				"consumerTag": delivery.ConsumerTag, "deliveryTag": delivery.DeliveryTag,
			},
			"properties": rabbitMQProperties(delivery),
		}
	}
	if encoded {
		message.JSON["contentIsBase64"] = true
	}
	return message
}

// rabbitMQContent is a message's body: text, JSON when asked for, and base64
// for bytes that are not text.
func rabbitMQContent(body []byte, parse bool) (content any, encoded bool) {
	if !utf8.Valid(body) {
		return base64.StdEncoding.EncodeToString(body), true
	}
	if parse {
		// Kept as it was written, so that a number too long for a float is
		// not rounded on its way into the run. JSON that is nested too deep to
		// be written or read again stays text: it would come back for ever.
		if trimmed := bytes.TrimSpace(body); webhook.ReadableJSON(trimmed) {
			return json.RawMessage(trimmed), false
		}
	}
	return string(body), false
}

func rabbitMQProperties(delivery amqp.Delivery) map[string]any {
	headers := map[string]any{}
	if len(delivery.Headers) > 0 {
		headers, _ = rabbitMQValue(delivery.Headers, 0).(map[string]any)
	}
	properties := map[string]any{"headers": headers}
	for key, value := range map[string]string{
		"contentType": delivery.ContentType, "contentEncoding": delivery.ContentEncoding, "correlationId": delivery.CorrelationId,
		"replyTo": delivery.ReplyTo, "expiration": delivery.Expiration, "messageId": delivery.MessageId,
		"type": delivery.Type, "userId": delivery.UserId, "appId": delivery.AppId,
	} {
		if value != "" {
			properties[key] = value
		}
	}
	if delivery.DeliveryMode != 0 {
		properties["deliveryMode"] = delivery.DeliveryMode
	}
	if delivery.Priority != 0 {
		properties["priority"] = delivery.Priority
	}
	if !delivery.Timestamp.IsZero() {
		// Seconds since 1970, as the protocol has it and n8n hands it on.
		properties["timestamp"] = delivery.Timestamp.Unix()
	}
	return properties
}

// rabbitMQValue turns a header value of the protocol into one JSON has. What
// JSON cannot hold becomes text rather than an error: a header must not be
// able to keep its message from ever being stored.
func rabbitMQValue(value any, depth int) any {
	if depth > rabbitMQHeaderDepth {
		return nil
	}
	switch typed := value.(type) {
	case amqp.Table:
		table := make(map[string]any, len(typed))
		for key, entry := range typed {
			table[key] = rabbitMQValue(entry, depth+1)
		}
		return table
	case []any:
		list := make([]any, 0, len(typed))
		for _, entry := range typed {
			list = append(list, rabbitMQValue(entry, depth+1))
		}
		return list
	case string:
		return rabbitMQText([]byte(typed))
	case []byte:
		return rabbitMQText(typed)
	case time.Time:
		if year := typed.UTC().Year(); year < 0 || year > 9999 {
			return typed.Unix()
		}
		return typed.UTC().Format(time.RFC3339)
	case amqp.Decimal:
		return rabbitMQDecimal(typed)
	case float32:
		return rabbitMQFloat(float64(typed))
	case float64:
		return rabbitMQFloat(typed)
	case nil, bool, int8, uint8, int16, uint16, int32, uint32, int64:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

func rabbitMQText(value []byte) string {
	if utf8.Valid(value) {
		return string(value)
	}
	return base64.StdEncoding.EncodeToString(value)
}

func rabbitMQFloat(value float64) any {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Sprint(value)
	}
	return value
}

// rabbitMQDecimal writes a decimal out digit by digit.
func rabbitMQDecimal(value amqp.Decimal) json.Number {
	number, sign := int64(value.Value), ""
	if number < 0 {
		number, sign = -number, "-"
	}
	digits := fmt.Sprintf("%0*d", int(value.Scale)+1, number)
	point := len(digits) - int(value.Scale)
	if value.Scale == 0 {
		return json.Number(sign + digits)
	}
	return json.Number(sign + digits[:point] + "." + digits[point:])
}

// rabbitMQKey names a message by the ID its publisher gave it, together with
// what it says and where it was sent: some publishers give the same ID to
// different messages. A message without an ID has no name: two that say the
// same can both be meant.
func rabbitMQKey(delivery amqp.Delivery) string {
	if delivery.MessageId == "" {
		return ""
	}
	digest := sha256.New()
	for _, part := range [][]byte{[]byte(delivery.MessageId), []byte(delivery.Exchange), []byte(delivery.RoutingKey), delivery.Body} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		digest.Write(size[:])
		digest.Write(part)
	}
	return "rabbitmq:" + hex.EncodeToString(digest.Sum(nil))
}
