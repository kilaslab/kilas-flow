package nodes

import (
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
)

// harmless is a promise about losing a run. A name in it that no node has
// would be a promise about whatever takes that name later.
func TestHarmlessNamesNodesThatExist(t *testing.T) {
	registry := node.NewRegistry()
	if err := RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, definition := range registry.List() {
		known[definition.Type] = true
		if definition.Pauses && definition.Harmless != nil {
			t.Errorf("%s may wait and is called harmless", definition.Type)
		}
	}
	for name := range harmless {
		if !known[name] {
			t.Errorf("no node has the type %q", name)
		}
	}
}

// A trigger is the first step of its run. One that is not called harmless makes every
// run it starts one that did something already, which is then not begun again. So a new
// trigger says here which it is.
func TestATriggerSaysWhetherItDoesMoreThanHandOn(t *testing.T) {
	acts := map[string]bool{
		"kilasflow.manual": false, ScheduleType: false, APIEndpointNodeType: false, WebhookNodeType: false,
		FormTriggerNodeType: false, ChatTriggerNodeType: false, ToolTriggerNodeType: false, HostEventNodeType: false,
		ErrorTriggerNodeType: false, ExecuteWorkflowTriggerType: false,
		TelegramTriggerNodeType: false, SlackTriggerNodeType: false, WhatsAppTriggerNodeType: false, EmailReadImapNodeType: false,
		GmailTriggerNodeType: false, GoogleDriveTriggerNodeType: false, GoogleSheetsTriggerNodeType: false, GoogleCalendarTriggerNodeType: false,
		RssFeedReadTriggerNodeType: false, KafkaTriggerNodeType: false, RabbitMQTriggerNodeType: false,
		// Its step runs the tools that the caller asks for.
		MCPTriggerNodeType: true,
	}
	registry := node.NewRegistry()
	if err := RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for _, definition := range registry.List() {
		if !slices.Contains(definition.Group, node.GroupTrigger) {
			continue
		}
		does, known := acts[definition.Type]
		if !known {
			t.Errorf("%s is a new trigger: say here and in harmless whether its step does more than hand on what it got", definition.Type)
		} else if (definition.Harmless != nil && definition.Harmless(nil)) == does {
			t.Errorf("%s does more than hand on: %v, and harmless says otherwise", definition.Type, does)
		}
		delete(acts, definition.Type)
	}
	for name := range acts {
		t.Errorf("no trigger has the type %q", name)
	}
}

func TestWhatANodeIsAskedToDoDecidesWhetherItIsHarmless(t *testing.T) {
	for _, test := range []struct {
		name       string
		nodeType   string
		parameters map[string]any
		want       bool
	}{
		{"a cache read", RedisNodeType, map[string]any{"operation": redisOperationGet}, true},
		{"a cache write", RedisNodeType, map[string]any{"operation": "set"}, false},
		{"a counter", RedisNodeType, map[string]any{"operation": "incr"}, false},
		{"redis by default", RedisNodeType, nil, false},
		{"rows read", DatastoreNodeType, map[string]any{"operation": DatastoreOperationGet}, true},
		{"rows added", DatastoreNodeType, map[string]any{"operation": DatastoreOperationInsert}, false},
	} {
		if got := harmless[test.nodeType](test.parameters); got != test.want {
			t.Errorf("%s: harmless = %v, want %v", test.name, got, test.want)
		}
	}
	for _, reaches := range []string{"kilasflow.httpRequest", ExecuteWorkflowNodeType, EmailSendNodeType, WaitNodeType, JSCodeNodeType, PostgresNodeType, SendEventNodeType} {
		if harmless[reaches] != nil {
			t.Errorf("%s is called harmless", reaches)
		}
	}
}
