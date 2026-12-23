package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func rabbitMQFixture(parameters string) string {
	return `{"name":"Orders","connections":{},"nodes":[{"id":"r","name":"RabbitMQ Trigger","type":"n8n-nodes-base.rabbitmqTrigger","typeVersion":1,
		"position":[0,0],"credentials":{"rabbitmq":{"id":"9","name":"Broker"}},"parameters":` + parameters + `}]}`
}

func TestRabbitMQTriggerImportsAndRoundTrips(t *testing.T) {
	t.Parallel()

	if n8n.RabbitMQTriggerNodeType != nodes.RabbitMQTriggerNodeType {
		t.Fatalf("the adapter's %s differs from the node pack's %s", n8n.RabbitMQTriggerNodeType, nodes.RabbitMQTriggerNodeType)
	}
	result := importFixture(t, rabbitMQFixture(`{"queue":"orders","options":{"acknowledge":"immediately","jsonParseBody":true,"onlyContent":true,"parallelMessages":-1,"contentIsBinary":false,"binding":{}}}`))
	imported := nodeByName(result.Document, "RabbitMQ Trigger")
	want := map[string]any{"queue": "orders", "options": map[string]any{"jsonParseBody": true, "onlyContent": true}}
	if imported.Type != n8n.RabbitMQTriggerNodeType || !reflect.DeepEqual(imported.Parameters, want) {
		t.Fatalf("imported as %s with %#v, want %#v", imported.Type, imported.Parameters, want)
	}
	if blocking := blockingFor(result, "RabbitMQ Trigger"); len(blocking) != 1 || !strings.Contains(blocking[0].Reason, `rabbitmq "Broker"`) {
		t.Errorf("blocking issues = %#v, want only the credential to choose", blocking)
	}
	definition, _ := registry(t).Lookup(imported.Type, imported.TypeVersion)
	if err := definition.Validate(imported); err != nil {
		t.Errorf("the imported node is refused: %v", err)
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	node := exportedNode(t, exported.Document, "RabbitMQ Trigger")
	if node.Type != "n8n-nodes-base.rabbitmqTrigger" || node.TypeVersion != 1 || !reflect.DeepEqual(node.Parameters, want) {
		t.Errorf("exported as %s v%v with %#v", node.Type, node.TypeVersion, node.Parameters)
	}
}

// When a message leaves the queue decides whether a failed run loses it.
func TestRabbitMQTriggerIsNotImportedAsSomethingElse(t *testing.T) {
	t.Parallel()

	for options, want := range map[string]string{
		`{"acknowledge":"executionFinishes"}`:                                         "until its run has finished",
		`{"acknowledge":"executionFinishesSuccessfully"}`:                             "until its run has finished",
		`{"acknowledge":"={{ 1 }}"}`:                                                  "until its run has finished",
		`{"acknowledge":"laterMessageNode"}`:                                          "until a RabbitMQ node later",
		`{"parallelMessages":5}`:                                                      "run at the same time",
		`{"contentIsBinary":true}`:                                                    "as a file",
		`{"binding":{"bindings":[{"exchange":"shop","routingKey":"order.created"}]}}`: "binds its queue to an exchange",
	} {
		result := importFixture(t, rabbitMQFixture(`{"queue":"orders","options":`+options+`}`))
		imported := nodeByName(result.Document, "RabbitMQ Trigger")
		if imported.Type == n8n.RabbitMQTriggerNodeType {
			t.Errorf("%s: imported as the native trigger", options)
			continue
		}
		found := false
		for _, issue := range blockingFor(result, "RabbitMQ Trigger") {
			found = found || strings.Contains(issue.Reason, want)
		}
		if !found {
			t.Errorf("%s: issues = %#v, want one about %q", options, blockingFor(result, "RabbitMQ Trigger"), want)
		}
	}
	result := importFixture(t, rabbitMQFixture(`{"queue":"={{ $vars.queue }}"}`))
	found := false
	for _, issue := range blockingFor(result, "RabbitMQ Trigger") {
		found = found || issue.Field == "queue"
	}
	if !found {
		t.Error("a queue that is an expression was imported without a word")
	}
}
