package n8n

import (
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// --- Kafka Trigger -------------------------------------------------------------
//
// The native trigger has n8n's parameter names, and starts one run per message
// as soon as it is stored. n8n's trigger can also wait for a run before it reads
// on, start one run for a batch, decode with a schema registry and tune its
// client. A trigger that sets one of those is not imported as one without it.
//
// Two defaults differ and are written out: n8n starts a new group at the oldest
// message, and its newer versions commit an offset when the run has finished.

// KafkaTriggerNodeType is the native node n8n's kafkaTrigger imports onto.
const KafkaTriggerNodeType = "kilasflow.kafkaTrigger"

const kafkaTriggerN8NType = "n8n-nodes-base.kafkaTrigger"

var (
	kafkaCarriedOptions = []string{"fromBeginning", "jsonParseMessage", "onlyMessage", "returnHeaders"}
)

// kafkaOtherOptions are the options of n8n's trigger the native one does not
// have, each with the label n8n shows and the values that change nothing.
var kafkaOtherOptions = map[string]struct {
	label    string
	harmless []any
}{
	"allowAutoTopicCreation":         {"Allow Topic Creation", []any{false}},
	"autoCommitThreshold":            {"Auto Commit Threshold", []any{0.0}},
	"autoCommitInterval":             {"Auto Commit Interval", []any{0.0}},
	"batchSize":                      {"Batch Size", []any{0.0, 1.0}},
	"eachBatchAutoResolve":           {"Each Batch Auto Resolve", []any{false}},
	"fetchMaxBytes":                  {"Fetch Max Bytes", []any{1048576.0}},
	"fetchMinBytes":                  {"Fetch Min Bytes", []any{1.0}},
	"heartbeatInterval":              {"Heartbeat Interval", []any{3000.0, 10000.0}},
	"maxInFlightRequests":            {"Max Number of Requests", []any{1.0}},
	"keepBinaryData":                 {"Keep Message as Binary Data", []any{false}},
	"parallelProcessing":             {"Parallel Processing", []any{true}},
	"partitionsConsumedConcurrently": {"Partitions Consumed Concurrently", []any{0.0}},
	"rebalanceTimeout":               {"Rebalance Timeout", []any{600000.0}},
	"errorRetryDelay":                {"Retry Delay on Error", []any{5000.0}},
	"sessionTimeout":                 {"Session Timeout", []any{30000.0}},
}

func refuseUnsupportedKafkaTrigger(node Node) string {
	for _, key := range []string{"topic", "groupId"} {
		if text, _ := node.Parameters[key].(string); strings.HasPrefix(text, "=") {
			return "this trigger computes its " + key + " with an expression. This server's Kafka Trigger reads it before there is a run, so it has to be written out"
		}
	}
	if registry, _ := node.Parameters["useSchemaRegistry"].(bool); registry {
		return "this trigger decodes messages with a schema registry, which this server's Kafka Trigger does not: it would start runs with undecoded bytes"
	}
	switch resolve := stringParameter(node.Parameters, "resolveOffset"); resolve {
	case "", "immediately", "onCompletion":
	default:
		return "this trigger commits an offset only for a run that ended in a certain way (Resolve Offset: " + resolve + "), and consumes a message again otherwise. " +
			"This server commits it once the run is stored, whatever becomes of the run: catch the failures with an error workflow or Retry On Fail, and add the Kafka Trigger yourself"
	}
	raw := node.Parameters["options"]
	options, isMap := raw.(map[string]any)
	if raw != nil && !isMap {
		return "this trigger computes its options with an expression, and this server's Kafka Trigger reads them before there is a run"
	}
	for _, key := range sortedKeys(options) {
		value := options[key]
		if text, _ := value.(string); strings.HasPrefix(text, "=") {
			return "this trigger computes its option " + key + " with an expression, and this server's Kafka Trigger reads it before there is a run"
		}
		if slices.Contains(kafkaCarriedOptions, key) {
			continue
		}
		option, known := kafkaOtherOptions[key]
		if !known {
			return "this trigger sets the option " + key + ", which this server's Kafka Trigger does not have"
		}
		if !slices.Contains(option.harmless, value) {
			return "this trigger sets the option " + option.label + ", which this server's Kafka Trigger does not have. " +
				"Remove it before the import if the workflow does not depend on it"
		}
	}
	return ""
}

func kafkaTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	converted := copyToKilas(node.Parameters, "topic", "groupId")
	source, _ := node.Parameters["options"].(map[string]any)
	options := copyToKilas(source, kafkaCarriedOptions...)
	if _, set := options["fromBeginning"]; !set {
		options["fromBeginning"] = true
	}
	converted["options"] = options

	waits := float64(node.TypeVersion) >= 1.3 && stringParameter(node.Parameters, "resolveOffset") != "immediately"
	if !waits {
		return converted, nil
	}
	return converted, []Unsupported{{
		Severity: SeverityLossy, Field: "resolveOffset",
		Reason: "n8n reads the next message of a partition when the run of the last one has finished. Here an offset is committed once the run is stored, " +
			"so the runs of one partition are queued in order and can overlap. Check that no run needs the one before it to have finished",
	}}
}

func kafkaTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	converted := copyToN8N(node.Parameters, "topic", "groupId")
	source, _ := node.Parameters["options"].(map[string]any)
	options := copyToN8N(source, kafkaCarriedOptions...)
	if _, set := options["fromBeginning"]; !set {
		options["fromBeginning"] = false
	}
	converted["options"] = options
	// The one of n8n's modes that does not wait for the run.
	converted["resolveOffset"] = "immediately"
	return converted, nil
}
