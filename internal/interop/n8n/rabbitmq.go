package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// RabbitMQTriggerNodeType mirrors the node pack's (a test holds the two
// together).
const RabbitMQTriggerNodeType = "kilasflow.rabbitmqTrigger"

// rabbitMQPlaceholder ends each reason a RabbitMQ Trigger is not imported for.
const rabbitMQPlaceholder = "; it was imported as an unsupported placeholder so that messages are not taken off the queue in another way than the workflow was written for"

// refuseUnsupportedRabbitMQTrigger names what a RabbitMQ Trigger asks for that
// the native one does not do. It takes a message off the queue once its run is
// stored, which is what n8n's default comes to, and any other moment decides
// whether a message is lost or handled again when a run fails.
func refuseUnsupportedRabbitMQTrigger(node Node) string {
	options, _ := node.Parameters["options"].(map[string]any)
	switch acknowledge := stringParameter(options, "acknowledge"); acknowledge {
	case "", "immediately":
	case "laterMessageNode":
		return "this RabbitMQ Trigger leaves a message in the queue until a RabbitMQ node later in the workflow deletes it, which KilasFlow does not do" + rabbitMQPlaceholder
	default:
		return "this RabbitMQ Trigger leaves a message in the queue until its run has finished, which KilasFlow does not do: it takes a message off the queue once its run is stored" + rabbitMQPlaceholder
	}
	if limit, set := options["parallelMessages"]; set && limit != nil && limit != "" && limit != float64(-1) {
		return "this RabbitMQ Trigger limits how many of its messages run at the same time, which KilasFlow's does not: its Messages ahead only says how many RabbitMQ hands over in advance" + rabbitMQPlaceholder
	}
	if binary := options["contentIsBinary"]; binary != nil && binary != false {
		return "this RabbitMQ Trigger hands the message over as a file, which KilasFlow's does not: it gives content that is not text as base64" + rabbitMQPlaceholder
	}
	binding, _ := options["binding"].(map[string]any)
	if bindings, _ := binding["bindings"].([]any); len(bindings) > 0 {
		return "this RabbitMQ Trigger binds its queue to an exchange when it starts, which KilasFlow's does not: bind the queue in RabbitMQ, remove the binding from the node and import it again" + rabbitMQPlaceholder
	}
	return ""
}

func rabbitMQTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	converted := copyToKilas(node.Parameters, "queue")
	var issues []Unsupported
	if strings.HasPrefix(stringParameter(node.Parameters, "queue"), "=") {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "queue",
			Reason: "the queue is an expression, and a trigger's parameters are read before there is a run to evaluate it in: write the queue's name out",
		})
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if kept := copyToKilas(options, "jsonParseBody", "onlyContent"); len(kept) > 0 {
		converted["options"] = kept
	}
	return converted, issues
}

func rabbitMQTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := copyToN8N(node.Parameters, "queue")
	var issues []Lossy
	options, _ := node.Parameters["options"].(map[string]any)
	if kept := copyToN8N(options, "jsonParseBody", "onlyContent"); len(kept) > 0 {
		parameters["options"] = kept
	}
	if create, _ := node.Parameters["createQueue"].(bool); create {
		issues = append(issues, Lossy{
			Severity: SeverityDropped, Field: "createQueue",
			Reason: "n8n's RabbitMQ Trigger has no such setting: make sure the queue exists",
		})
	}
	if options["parallelMessages"] != nil {
		issues = append(issues, Lossy{
			Severity: SeverityDropped, Field: "options.parallelMessages",
			Reason: "n8n's setting of this name limits how many runs go at the same time and when a message leaves the queue; this one only says how many messages are handed over in advance",
		})
	}
	return parameters, issues
}
