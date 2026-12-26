package nodes

// The Kafka Trigger: it consumes a topic as a member of a consumer group and
// starts one run per message.
//
// It does not poll. A subscription stays open for as long as the workflow is
// active, on one process of the deployment, and package consumer keeps it so.
// An offset is committed once the runs of the messages before it are in the
// database, so Kafka hands out again what was not stored, and what was stored
// and comes again is recognised by its place in the topic and what it says.
//
// The parameter names are n8n's. What a parameter of n8n's trigger does that
// this one does not (commit when the run ends, start one run for a batch, decode
// with a schema registry) is refused by the importer rather than left out here
// in silence.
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
	"maps"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/kafkaclient"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	KafkaTriggerExecutorID = "core.kafkaTrigger"
	KafkaTriggerNodeType   = "kilasflow.kafkaTrigger"

	// KafkaCredentialType is n8n's own credential ID.
	KafkaCredentialType = "kafka"

	// kafkaMaxGroup is this server's own bound. Kafka takes longer names and
	// has no use for them.
	kafkaMaxGroup = 255
)

// kafkaTopicName is what Kafka accepts as the name of a topic.
var kafkaTopicName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,249}$`)

func kafkaTriggerNode() node.Definition {
	return node.Definition{
		Type:        KafkaTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Kafka Trigger",
		Description: "Starts a workflow for each message of a Kafka topic, as a member of a consumer group.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:chart-network"},
		IconColor:   "#231f20",
		Subtitle:    "{{ $parameter.topic }}",
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: KafkaCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "topic", Label: "Topic", Kind: node.PropertyString, Required: true,
				Description: "The topic to consume. Its name as it is: an expression is not read here.",
			},
			{
				Key: "groupId", Label: "Group ID", Kind: node.PropertyString, Required: true,
				Description: "The consumer group whose offsets say what was consumed. Give each workflow its own: members of one group share the topic's partitions, so each of them sees only some of the messages.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "fromBeginning", Label: "Read from beginning", Kind: node.PropertyBoolean, Default: false,
						Description: "Where a group that has no offsets yet starts: at the oldest message the topic still has, or, when off, at the next one. A group that has offsets goes on from them either way.",
					},
					{
						Key: "jsonParseMessage", Label: "JSON parse message", Kind: node.PropertyBoolean, Default: false,
						Description: "Read the message as JSON. One that is not JSON, or is nested more than 1,000 deep, stays text.",
					},
					{
						Key: "onlyMessage", Label: "Only message", Kind: node.PropertyBoolean, Default: false,
						Description: "Start with the message alone, without its topic, key and place. One that is not a JSON object is put under message.",
					},
					{
						Key: "returnHeaders", Label: "Return headers", Kind: node.PropertyBoolean, Default: false,
						Description: "Add the message's headers.",
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     KafkaTriggerExecutorID,
		Validate:       validateKafkaTrigger,
	}
}

func validateKafkaTrigger(n workflow.Node) error {
	_, err := readKafkaTrigger(n)
	return err
}

type kafkaTrigger struct {
	topic, group  string
	fromBeginning bool
	parseMessage  bool
	onlyMessage   bool
	returnHeaders bool
}

func readKafkaTrigger(n workflow.Node) (kafkaTrigger, error) {
	options := mapValue(n.Parameters["options"])
	for _, key := range []string{"topic", "groupId"} {
		if expression.IsExpression(n.Parameters[key]) {
			return kafkaTrigger{}, fmt.Errorf("%s cannot be an expression: the trigger reads it before there is a run", key)
		}
	}
	for _, key := range []string{"fromBeginning", "jsonParseMessage", "onlyMessage", "returnHeaders"} {
		if expression.IsExpression(options[key]) {
			return kafkaTrigger{}, fmt.Errorf("options.%s cannot be an expression: the trigger reads it before there is a run", key)
		}
	}
	trigger := kafkaTrigger{
		topic: textValue(n.Parameters["topic"], ""), group: textValue(n.Parameters["groupId"], ""),
		fromBeginning: boolValue(options["fromBeginning"]), parseMessage: boolValue(options["jsonParseMessage"]),
		onlyMessage: boolValue(options["onlyMessage"]), returnHeaders: boolValue(options["returnHeaders"]),
	}
	switch {
	case trigger.topic == "":
		return kafkaTrigger{}, errors.New("topic is required")
	case !kafkaTopicName.MatchString(trigger.topic) || trigger.topic == "." || trigger.topic == "..":
		return kafkaTrigger{}, errors.New("topic is not a name Kafka accepts: up to 249 letters, digits, dots, underscores and hyphens")
	case trigger.group == "":
		return kafkaTrigger{}, errors.New("groupId is required")
	case len(trigger.group) > kafkaMaxGroup:
		return kafkaTrigger{}, fmt.Errorf("groupId is longer than %d bytes", kafkaMaxGroup)
	}
	return trigger, nil
}

// KafkaTriggerExecutor hands on the message a run was started with.
type KafkaTriggerExecutor struct{}

func (KafkaTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// KafkaConsumer holds a trigger's subscription open.
type KafkaConsumer struct {
	policy safehttp.Policy

	mu sync.Mutex
	// memories holds what each trigger keeps from one subscription to the next.
	memories map[string]*kafkaMemory
}

type kafkaMemory struct {
	topic kafkaclient.Memory
	// failed is when the last subscription ended, zero while there is one.
	failed time.Time
}

// kafkaRemembered is how long a trigger that does not come back is remembered,
// which is longer than any pause between two attempts. One that is stopped
// during such a pause does not say goodbye.
const kafkaRemembered = 2 * time.Hour

// NewKafkaConsumer builds the trigger's consumer.
func NewKafkaConsumer(policy safehttp.Policy) *KafkaConsumer {
	return &KafkaConsumer{policy: policy, memories: map[string]*kafkaMemory{}}
}

// Consume implements consumer.Handler.
func (handler *KafkaConsumer) Consume(ctx context.Context, claim consumer.Claim, deliver consumer.Deliver) error {
	trigger, err := readKafkaTrigger(claim.Node)
	if err != nil {
		return consumer.Lasting(err)
	}
	credential, err := kafkaCredential(ctx, claim)
	if err != nil {
		return err
	}
	settings := kafkaclient.SettingsFrom(credential.Fields)
	settings.Policy, settings.AllowedHost, settings.Logger = handler.policy, credential.AllowsHost, claim.Logger
	settings.MaxRecord = claim.MaxMessageBytes
	settings.Budget = func(ctx context.Context, bytes int64) (func(), error) {
		return claim.Budget.Acquire(ctx, claim.TenantID, bytes)
	}
	err = kafkaclient.Consume(ctx, settings, kafkaclient.Subscription{
		Topic: trigger.topic, Group: trigger.group, FromBeginning: trigger.fromBeginning,
		Memory: handler.remember(claim.TriggerID), Connected: claim.Connected,
		Offline: func(partitions []int32) {
			if len(partitions) > 0 {
				claim.Impaired(triggerproblem.PartitionOffline)
				return
			}
			claim.Impaired(triggerproblem.None)
		},
	}, func(ctx context.Context, record *kgo.Record) error { return deliver(ctx, trigger.message(record)) })
	if ctx.Err() != nil {
		handler.forget(claim.TriggerID)
		return err
	}
	handler.pause(claim.TriggerID, time.Now())
	if kafkaclient.IsLasting(err) {
		return consumer.Lasting(err)
	}
	return err
}

// remember is the trigger's memory, for a subscription that begins.
func (handler *KafkaConsumer) remember(triggerID string) *kafkaclient.Memory {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	kept := handler.memories[triggerID]
	if kept == nil {
		kept = &kafkaMemory{}
		handler.memories[triggerID] = kept
	}
	kept.failed = time.Time{}
	return &kept.topic
}

// pause notes that a trigger's subscription failed, and drops the memories
// nobody came back for.
func (handler *KafkaConsumer) pause(triggerID string, now time.Time) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if kept := handler.memories[triggerID]; kept != nil {
		kept.failed = now
	}
	maps.DeleteFunc(handler.memories, func(_ string, memory *kafkaMemory) bool {
		return !memory.failed.IsZero() && now.Sub(memory.failed) > kafkaRemembered
	})
}

func (handler *KafkaConsumer) forget(triggerID string) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	delete(handler.memories, triggerID)
}

func kafkaCredential(ctx context.Context, claim consumer.Claim) (engine.Credential, error) {
	if claim.Request.Credentials == nil {
		return engine.Credential{}, errors.New("credentials are not available in this runtime")
	}
	credential, found, err := claim.Request.ResolveAttachedCredential(ctx, irFromNode(claim.Node), KafkaCredentialType)
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, consumer.Lasting(triggerproblem.As(triggerproblem.CredentialMissing, errors.New("a Kafka credential holding the brokers is required")))
	}
	if credential.Type != KafkaCredentialType {
		return engine.Credential{}, consumer.Lasting(triggerproblem.As(triggerproblem.CredentialUnusable, fmt.Errorf("credential %q is a %s credential, which this node cannot log in with", credential.Name, credential.Type)))
	}
	return credential, nil
}

// message is what a run starts with, and how the message is known again.
func (trigger kafkaTrigger) message(record *kgo.Record) consumer.Message {
	// Kafka does not say whether it handed out a record before.
	message := consumer.Message{Key: kafkaKey(record), Repeat: true}
	content, encoded := kafkaText(record.Value)
	if text, isText := content.(string); isText && trigger.parseMessage && !encoded {
		// Kept as it was written, so that a number too long for a float is
		// not rounded on its way into the run. JSON that is nested too deep to
		// be written or read again stays text: it would come back for ever.
		if trimmed := bytes.TrimSpace([]byte(text)); webhook.ReadableJSON(trimmed) {
			content = json.RawMessage(trimmed)
		}
	}
	if trigger.onlyMessage {
		if raw, isJSON := content.(json.RawMessage); isJSON && raw[0] == '{' {
			message.Object = raw
			return message
		}
	}
	message.JSON = map[string]any{"message": content}
	if encoded {
		message.JSON["messageIsBase64"] = true
	}
	if trigger.onlyMessage {
		return message
	}
	message.JSON["topic"], message.JSON["partition"], message.JSON["offset"] = record.Topic, record.Partition, record.Offset
	key, encoded := kafkaText(record.Key)
	message.JSON["key"] = key
	if encoded {
		message.JSON["keyIsBase64"] = true
	}
	message.JSON["timestamp"] = nil
	// A year JSON has no way to write is a producer's mistake, and must not
	// keep the message from ever being stored.
	if at := record.Timestamp.UTC(); at.UnixMilli() >= 0 && at.Year() <= 9999 {
		message.JSON["timestamp"] = at.Format("2006-01-02T15:04:05.000Z07:00")
	}
	if trigger.returnHeaders {
		headers, binaries := kafkaHeaders(record.Headers)
		message.JSON["headers"] = headers
		if len(binaries) > 0 {
			message.JSON["headersInBase64"] = binaries
		}
	}
	return message
}

// kafkaText is a key's, value's or header's bytes: text, base64 for bytes that
// are not text, and null for none at all, which is how a compacted topic says
// that a key was deleted.
func kafkaText(value []byte) (text any, encoded bool) {
	if value == nil {
		return nil, false
	}
	if utf8.Valid(value) {
		return string(value), false
	}
	return base64.StdEncoding.EncodeToString(value), true
}

// kafkaHeaders is a message's headers by name, and the names of those with
// bytes that are not text. A name may come more than once: it then has a list.
func kafkaHeaders(headers []kgo.RecordHeader) (map[string]any, []string) {
	all := make(map[string][]any, len(headers))
	binaries := []string{}
	marked := map[string]bool{}
	for _, header := range headers {
		text, encoded := kafkaText(header.Value)
		all[header.Key] = append(all[header.Key], text)
		if encoded && !marked[header.Key] {
			marked[header.Key] = true
			binaries = append(binaries, header.Key)
		}
	}
	byName := make(map[string]any, len(all))
	for name, values := range all {
		if len(values) == 1 {
			byName[name] = values[0]
			continue
		}
		byName[name] = values
	}
	return byName, binaries
}

// kafkaKey names a record by its place in the topic, and by when it was written
// and what it says, since a topic that is deleted and created again begins to
// count anew.
func kafkaKey(record *kgo.Record) string {
	digest := sha256.New()
	number := func(value int64) {
		var bytes [8]byte
		binary.BigEndian.PutUint64(bytes[:], uint64(value))
		digest.Write(bytes[:])
	}
	number(int64(record.Partition))
	number(record.Offset)
	number(record.Timestamp.UnixMilli())
	for _, part := range [][]byte{[]byte(record.Topic), record.Key, record.Value} {
		length := int64(len(part))
		if part == nil {
			length = -1
		}
		number(length)
		digest.Write(part)
	}
	return "kafka:" + hex.EncodeToString(digest.Sum(nil))
}
