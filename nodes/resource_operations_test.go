package nodes_test

import (
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func offeredValues(declared node.PropertyDefinition, parameters map[string]any) []string {
	var values []string
	for _, option := range declared.Options {
		if property.VisibleProperty(node.PropertyDefinition{VisibleWhen: option.VisibleWhen}, parameters, "") {
			values = append(values, option.Value)
		}
	}
	return values
}

// Every resource of every node has an operation to choose, and the one a new
// node starts on belongs to the resource it starts on.
func TestEveryResourceOffersAnOperation(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	limited := 0
	for _, definition := range registry.List() {
		var resource, operation *node.PropertyDefinition
		for index := range definition.Parameters {
			switch definition.Parameters[index].Key {
			case "resource":
				resource = &definition.Parameters[index]
			case "operation":
				operation = &definition.Parameters[index]
			}
		}
		if resource == nil || operation == nil || len(resource.Options) == 0 || len(operation.Options) == 0 {
			continue
		}
		for _, choice := range resource.Options {
			offered := offeredValues(*operation, map[string]any{"resource": choice.Value})
			if len(offered) == 0 {
				t.Errorf("%s: %s offers no operation", definition.Type, choice.Value)
			}
			if len(offered) < len(operation.Options) {
				limited++
			}
			start := operation.Default
			if operation.Initial != nil {
				start = operation.Initial
			}
			if choice.Value == resource.Default && !slices.Contains(offered, start.(string)) {
				t.Errorf("%s starts on %s, which has no %v", definition.Type, choice.Value, start)
			}
		}
	}
	if limited < 30 {
		t.Errorf("%d resources offer less than every operation; the lists are not split by resource", limited)
	}
}

func TestGmailShowsOnlyWhatAnOperationReads(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	gmail, found := registry.Get(nodes.GmailNodeType, workflow.V(1))
	if !found {
		t.Fatal("gmail is not registered")
	}
	shown := func(fields []node.PropertyDefinition, parameters map[string]any) []string {
		filled := property.WithDefaults(gmail.Parameters, parameters)
		var keys []string
		for _, declared := range fields {
			if property.VisibleProperty(declared, filled, "") {
				keys = append(keys, declared.Key)
			}
		}
		return keys
	}
	var options []node.PropertyDefinition
	for _, declared := range gmail.Parameters {
		if declared.Key == "options" {
			options = declared.Fields
		}
	}
	for _, test := range []struct {
		name            string
		parameters      map[string]any
		fields, members []string
	}{
		{"send", map[string]any{"resource": "message", "operation": "send"},
			[]string{"resource", "operation", "to", "subject", "message", "emailType", "options"},
			[]string{"attachmentsUi", "ccList", "bccList", "senderName", "fromAlias", "replyTo"}},
		{"get many", map[string]any{"resource": "message", "operation": "getAll", "returnAll": true},
			[]string{"resource", "operation", "simple", "returnAll", "q", "filters", "options"},
			[]string{"downloadAttachments", "dataPropertyAttachmentsPrefixName"}},
		{"create a label", map[string]any{"resource": "label", "operation": "create"},
			[]string{"resource", "operation", "name", "options"},
			[]string{"labelListVisibility", "messageListVisibility"}},
		{"trash a thread", map[string]any{"resource": "thread", "operation": "trash"},
			[]string{"resource", "operation", "threadId", "options"}, nil},
		{"wait for an approval", map[string]any{"resource": "message", "operation": "sendAndWait"},
			[]string{"resource", "operation", "to", "subject", "message", "responseType", "approvalOptions", "options"},
			[]string{"limitWaitTime", "appendAttribution"}},
	} {
		if got := shown(gmail.Parameters, test.parameters); !slices.Equal(got, test.fields) {
			t.Errorf("%s shows %v, want %v", test.name, got, test.fields)
		}
		if got := shown(options, test.parameters); !slices.Equal(got, test.members) {
			t.Errorf("%s offers the options %v, want %v", test.name, got, test.members)
		}
	}
}

func TestPollIntervalTakesTheMostFrequentRow(t *testing.T) {
	t.Parallel()
	every := func(rows ...any) string {
		return nodes.PollInterval(map[string]any{"pollTimes": map[string]any{"item": rows}}).String()
	}
	for _, test := range []struct {
		name string
		rows []any
		want string
	}{
		{"none", nil, "1m0s"},
		{"one", []any{map[string]any{"mode": "everyX", "value": 20.0, "unit": "minutes"}}, "20m0s"},
		{"the second is more frequent", []any{map[string]any{"mode": "everyHour"}, map[string]any{"mode": "everyX", "value": 5.0, "unit": "minutes"}}, "5m0s"},
		{"seconds have a floor", []any{map[string]any{"mode": "everyX", "value": 1.0, "unit": "seconds"}}, "15s"},
	} {
		if got := every(test.rows...); got != test.want {
			t.Errorf("%s: %s, want %s", test.name, got, test.want)
		}
	}
}
