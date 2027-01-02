package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Who may call an address is settled before a run exists, so a setting that only
// a run could work out is refused. It used to read as no setting, and the
// address was open to everybody.
func TestATriggerRefusesAccessSettingsItCannotRead(t *testing.T) {
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	computed := map[string]any{"mode": "expression", "value": "{{ 'basicAuth' }}"}
	base := map[string]map[string]any{
		nodes.WebhookNodeType:     {"path": "a"},
		nodes.FormTriggerNodeType: {"path": "a", "formTitle": "A", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "fieldType": "text"}}}},
		nodes.MCPTriggerNodeType:  {"path": "a"},
		nodes.APIEndpointNodeType: {"path": "/a", "method": "GET"},
	}
	for nodeType, working := range base {
		definition, found := registry.Resolve(nodeType, workflow.TypeVersion{})
		if !found {
			t.Fatalf("%s is not registered", nodeType)
		}
		validate := func(extra map[string]any) error {
			parameters := map[string]any{}
			for _, from := range []map[string]any{working, extra} {
				for key, value := range from {
					parameters[key] = value
				}
			}
			return definition.Validate(workflow.Node{ID: "t", Type: nodeType, Parameters: parameters})
		}
		if err := validate(map[string]any{"authentication": "none", "options": map[string]any{"ipWhitelist": "10.0.0.0/8", "allowedOrigins": "*"}}); err != nil {
			t.Errorf("%s: plain settings are refused: %v", nodeType, err)
		}
		for name, extra := range map[string]map[string]any{
			"authentication":         {"authentication": computed},
			"options":                {"options": computed},
			"options.ipWhitelist":    {"options": map[string]any{"ipWhitelist": []any{"10.0.0.1"}}},
			"options.allowedOrigins": {"options": map[string]any{"allowedOrigins": computed}},
		} {
			if err := validate(extra); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s: %s: error = %v, want one that names the setting", nodeType, name, err)
			}
		}
	}
}

// The other settings of a trigger are read before a run exists too. One that could not be
// read counted as not set: a webhook set to answer 201 by an expression answered 200, and
// one with a filter that fits nothing never ran. A new workflow is refused, and one that
// is active goes on.
func TestATriggerRefusesSettingsItWouldOnlyIgnore(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	options := func(pairs ...any) map[string]any {
		made := map[string]any{}
		for index := 0; index < len(pairs); index += 2 {
			made[pairs[index].(string)] = pairs[index+1]
		}
		return map[string]any{"options": made}
	}
	filter := func(operation string) map[string]any {
		return map[string]any{"triggerFilter": map[string]any{"combinator": "and", "conditions": []any{map[string]any{
			"leftValue": expr("{{ $json.body.kind }}"), "rightValue": "order", "operator": map[string]any{"type": "string", "operation": operation}}}}}
	}
	computed := expr("{{ 201 }}")
	hook, form, api := nodes.WebhookNodeType, nodes.FormTriggerNodeType, nodes.APIEndpointNodeType
	rule := func(pairs ...any) map[string]any {
		return map[string]any{"rule": map[string]any{"interval": []any{options(pairs...)["options"]}}}
	}
	for name, test := range map[string]struct {
		kind    string
		extra   map[string]any
		refused string
	}{
		"status":                       {hook, options("responseCode", computed), "options.responseCode cannot be an expression"},
		"status of 99":                 {hook, options("responseCode", 99.0), "options.responseCode must be a whole number from 200 to 599"},
		"status of 102":                {hook, options("responseCode", 102.0), "options.responseCode must be"},
		"status as text":               {hook, options("responseCode", "201"), ""},
		"status at the top":            {hook, map[string]any{"responseCode": 20.0}, "responseCode must be"},
		"method":                       {hook, map[string]any{"httpMethod": computed}, "httpMethod cannot be an expression"},
		"response mode":                {hook, map[string]any{"responseMode": computed}, "responseMode cannot be an expression"},
		"header":                       {hook, options("responseHeaders", map[string]any{"X-Id": computed}), "options.responseHeaders cannot be an expression"},
		"body":                         {hook, options("responseData", computed), "options.responseData cannot be an expression"},
		"body that is not shown":       {hook, map[string]any{"responseMode": "lastNode", "options": map[string]any{"responseData": computed}}, ""},
		"filter":                       {hook, filter("equals"), ""},
		"filter that does not exist":   {hook, filter("equal"), `triggerFilter: condition 1 has the operator "equal"`},
		"filter as rows":               {hook, map[string]any{"triggerFilter": []any{map[string]any{"field": "kind"}}}, "triggerFilter must be a conditions object"},
		"form: thank-you text":         {form, options("responseData", computed), "options.responseData cannot be an expression"},
		"form: description":            {form, map[string]any{"formDescription": computed}, "formDescription cannot be an expression"},
		"form: as it starts":           {form, options("responseData", ""), ""},
		"endpoint: status":             {api, options("responseCode", 700.0), "options.responseCode must be"},
		"endpoint: status computed":    {api, options("responseCode", computed), "options.responseCode cannot be an expression"},
		"endpoint: status as it ought": {api, options("responseCode", 202.0, "responseHeaders", map[string]any{"X-Id": []any{"a", "b"}}), ""},
		"every 0 minutes":              {nodes.ScheduleType, rule("field", "minutes", "minutesInterval", 0.0), "trigger rule 1: minutesInterval must be a whole number from 1 to 59, not 0"},
		"every -2 hours":               {nodes.ScheduleType, rule("field", "hours", "hoursInterval", -2.0), "hoursInterval must be"},
		"every 1.5 hours":              {nodes.ScheduleType, rule("field", "hours", "hoursInterval", 1.5), "hoursInterval must be"},
		"at an hour worked out":        {nodes.ScheduleType, rule("field", "days", "triggerAtHour", expr("{{ 9 }}")), "triggerAtHour must be a whole number from 0 to 23, not the expression {{ 9 }}"},
		"on a day worked out":          {nodes.ScheduleType, rule("field", "weeks", "triggerAtDay", []any{expr("{{ 1 }}")}), "triggerAtDay must be numbers"},
		"on a day in words":            {nodes.ScheduleType, rule("field", "weeks", "triggerAtDay", []any{"Monday"}), "triggerAtDay must be numbers"},
		"every fortnight":              {nodes.ScheduleType, rule("field", "fortnights"), `"fortnights" is not an interval`},
		"every day at nine":            {nodes.ScheduleType, rule("field", "days", "daysInterval", "1", "triggerAtHour", 9.0, "minutesInterval", 0.0), ""},
		"Mondays":                      {nodes.ScheduleType, rule("field", "weeks", "triggerAtDay", []any{"1"}), ""},
	} {
		parameters := map[string]any{"path": "/a", "method": "GET", "formTitle": "A", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "fieldType": "text"}}}}
		for key, value := range test.extra {
			parameters[key] = value
		}
		document := wired([]workflow.Node{plainNode("start", test.kind, parameters), plainNode("end", "kilasflow.noOp", nil)}, "start>end")
		_, err := workflow.Compile(document, registry)
		if (err == nil) != (test.refused == "") || err != nil && !strings.Contains(err.Error(), test.refused) {
			t.Errorf("%s: a new workflow: %v, want %q", name, err, test.refused)
		}
		if _, err := workflow.CompileAdmitted(document, registry); err != nil {
			t.Errorf("%s: an active workflow: %v", name, err)
		}
	}
}
