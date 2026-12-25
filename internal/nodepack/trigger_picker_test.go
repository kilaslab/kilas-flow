package nodepack_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const pickerCatalogue = `"catalogue": [
	{"type": "message.received", "title": "Pesan masuk", "sample": {"type": "message.received", "payload": {}}},
	{"type": "contact.tagged"}
]`

// pickerManifest is a trigger pack that hears host events only. trigger holds
// what stands beside hostEvents, with its trailing comma.
func pickerManifest(trigger, hostEvents, parameters string) []byte {
	return []byte(`{
		"type": "pack.pickerTrigger", "version": 1,
		"displayName": "Acme Trigger", "category": "Triggers",
		"requestDefaults": {},
		"trigger": {` + trigger + `"hostEvents": {` + hostEvents + `}},
		"parameters": [` + parameters + `]
	}`)
}

func TestATriggerWithoutAWebhookIsAnEventPicker(t *testing.T) {
	t.Parallel()

	manifest := pickerManifest("", `"label": "Kejadian", "description": "Kapan workflow ini jalan.", `+pickerCatalogue,
		`{"key": "note", "label": "Note", "kind": "string"}`)
	if issues := nodepack.ValidateBytes(manifest, "pack.json"); len(issues) != 0 {
		t.Fatalf("a well-formed picker was refused: %v", issues)
	}
	pack, err := nodepack.Decode(manifest)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	definition, _, err := nodepack.Load(pack)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if len(definition.Outputs) != 1 || definition.Outputs[0].Name != "main" {
		t.Errorf("Outputs = %+v, want the one main port", definition.Outputs)
	}
	if definition.Webhook != nil {
		t.Error("the definition declares a webhook, so activation would bind a route nobody uses")
	}
	if definition.Harmless == nil || !definition.Harmless(nil) {
		t.Error("the trigger counts as a step that does something, so its run would not start again from the queue")
	}
	if want := (&node.HostEventDeclaration{Parameter: "events"}); !reflect.DeepEqual(definition.HostEvents, want) {
		t.Errorf("HostEvents = %+v, want %+v", definition.HostEvents, want)
	}
	if definition.Subtitle != "{{ $parameter.events }}" {
		t.Errorf("Subtitle = %q, want the chosen events", definition.Subtitle)
	}
	keys := make([]string, 0, len(definition.Parameters))
	for _, parameter := range definition.Parameters {
		keys = append(keys, parameter.Key)
	}
	if want := []string{"events", "note", "triggerFilter"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("parameters = %v, want %v", keys, want)
	}
	events := definition.Parameters[0]
	if events.Label != "Kejadian" || events.Description != "Kapan workflow ini jalan." ||
		events.Kind != property.KindMultiOptions || !events.Required {
		t.Errorf("events parameter = %+v, want a required multi-select in the pack's words", events)
	}
	// An event with no title is offered by its type.
	if want := []property.PropertyOption{
		{Value: "message.received", Label: "Pesan masuk"}, {Value: "contact.tagged", Label: "contact.tagged"},
	}; !reflect.DeepEqual(events.Options, want) {
		t.Errorf("options = %+v, want %+v", events.Options, want)
	}
	if len(definition.EventCatalogue) != 2 {
		t.Errorf("EventCatalogue = %+v, want both entries", definition.EventCatalogue)
	}
}

func TestAPickerRefusesWhatOnlyADeliveryHas(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		manifest []byte
		says     string
	}{
		"no catalogue":       {pickerManifest("", ``, ""), "needs a catalogue"},
		"an empty one":       {pickerManifest("", `"catalogue": []`, ""), "needs a catalogue"},
		"an event twice":     {pickerManifest("", `"catalogue": [{"type": "a"}, {"type": "a"}]`, ""), "declared twice"},
		"ports":              {pickerManifest(`"events": ["a"], `, pickerCatalogue, ""), "events belongs to a trigger with a webhook"},
		"a catch-all":        {pickerManifest(`"catchAll": "other", `, pickerCatalogue, ""), "catchAll belongs"},
		"an event path":      {pickerManifest(`"eventPath": "type", `, pickerCatalogue, ""), "eventPath belongs"},
		"a delivery shape":   {pickerManifest(`"shape": "bodyAsItem", `, pickerCatalogue, ""), "shape belongs"},
		"a signature":        {pickerManifest(`"hmac": {"preset": "standardWebhooks", "secretParameter": "s"}, `, pickerCatalogue, ""), "hmac belongs"},
		"its own events key": {pickerManifest("", pickerCatalogue, `{"key": "events", "label": "E", "kind": "string"}`), "made from the hostEvents catalogue"},
		"a label with ports": {hostEventManifest(`{"label": "Events"}`), "has no picker"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			issues := nodepack.ValidateBytes(testCase.manifest, "pack.json")
			if joined := strings.Join(issueMessages(issues), " "); !strings.Contains(joined, testCase.says) {
				t.Errorf("refusals = %q, want one saying %q", joined, testCase.says)
			}
		})
	}
}

// A picker registered the way a pack directory is: activation subscribes the
// chosen events, and a run emits the whole event from the one output.
func TestAPickerSubscribesAndEmits(t *testing.T) {
	t.Parallel()

	pack, err := nodepack.Decode(pickerManifest("", pickerCatalogue, ""))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	definition, _, err := nodepack.Load(pack)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := registry.Register(definition); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	triggers, deliveries := nodepack.NewTriggerRegistry(), webhook.NewRegistry()
	if err := nodepack.RegisterTrigger(triggers, deliveries, webhook.NewLifecycleRegistry(), pack); err != nil {
		t.Fatalf("RegisterTrigger() error = %v", err)
	}

	subscribed := hostevents.Extract(registry)(workflow.Document{Nodes: []workflow.Node{
		{ID: "n1", Type: pack.Type, TypeVersion: pack.Version, Parameters: map[string]any{"events": []any{"contact.tagged"}}},
	}})
	want := []repository.HostEventTrigger{{NodeID: "n1", NodeType: pack.Type, Events: []string{"contact.tagged"}}}
	if !reflect.DeepEqual(subscribed, want) {
		t.Errorf("Extract() = %+v, want %+v", subscribed, want)
	}

	event := workflow.Item{JSON: map[string]any{"type": "contact.tagged", "payload": map[string]any{"tag": "vip"}}}
	output, err := nodepack.NewTriggerExecutor(triggers, safehttp.Policy{}).Execute(context.Background(),
		workflow.IRNode{ID: "n1", Name: "Acme", Type: pack.Type, TypeVersion: pack.Version}, nil, engine.Request{Input: event})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if want := (workflow.NodeOutput{{event}}); !reflect.DeepEqual(output, want) {
		t.Errorf("Execute() = %+v, want %+v", output, want)
	}
}
