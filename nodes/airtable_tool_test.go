package nodes_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Airtable tool: what the author fixes, what the model fills, and an
// agent running it against the fake Airtable.

func airtableToolParams(operation string, extra map[string]any) map[string]any {
	parameters := airtableParameters(operation, extra)
	if _, set := parameters["toolDescription"]; !set {
		parameters["toolDescription"] = "Works with the contacts table."
	}
	return parameters
}

func TestTheAirtableToolKeepsWhatItReachesTheAuthors(t *testing.T) {
	t.Parallel()

	tool := workspaceToolNode(t, nodes.AirtableToolNodeType)
	accepted := map[string]map[string]any{
		"a search the model filters, bounds and orders": airtableToolParams("search", map[string]any{
			"filterByFormula": modelValue("filter", "an Airtable formula"),
			"returnAll":       formExpression("{{ $fromAI('all', '', 'boolean') }}"),
			"limit":           formExpression("{{ $fromAI('limit', '', 'number') }}"),
			"sort": map[string]any{"property": []any{map[string]any{
				"field": modelValue("by", "the field to sort on"), "direction": "desc",
			}}},
			"options": map[string]any{"fields": modelValue("fields", "the fields to return"), "view": "Grid view"},
		}),
		"a get by the model's record": airtableToolParams("get", map[string]any{"id": modelValue("record", "the record ID")}),
		"a create the model fills": airtableToolParams("create", map[string]any{
			"columns": map[string]any{"mappingMode": "defineBelow", "matchingColumns": []any{}, "value": map[string]any{
				"Name": modelValue("name", ""), "Source": "Agent",
			}},
			"options": map[string]any{"typecast": true},
		}),
		"an update by a fixed matching column": airtableToolParams("update", map[string]any{
			"columns": map[string]any{"mappingMode": "defineBelow", "matchingColumns": []any{"Email"}, "value": map[string]any{
				"Email": modelValue("email", ""), "Status": modelValue("status", ""),
			}},
		}),
		"a delete of the model's record": airtableToolParams("deleteRecord", map[string]any{"id": modelValue("record", "")}),
	}
	for name, parameters := range accepted {
		if err := tool.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}

	model := formExpression("{{ $fromAI('choice', '', 'json') }}")
	for key, parameters := range map[string]map[string]any{
		"operation":      airtableToolParams("search", map[string]any{"operation": modelValue("operation", "")}),
		"resource":       airtableToolParams("search", map[string]any{"resource": formExpression("{{ $json.resource }}")}),
		"authentication": airtableToolParams("search", map[string]any{"authentication": modelValue("how", "")}),
		"base":           airtableToolParams("search", map[string]any{"base": airtableLocator("id", "={{ $fromAI('base') }}")}),
		"table":          airtableToolParams("search", map[string]any{"table": map[string]any{"__rl": true, "mode": "id", "value": modelValue("table", "")}}),
		"outputLayout":   airtableToolParams("get", map[string]any{"id": "recTESTRECORD0001", "outputLayout": modelValue("layout", "")}),
		"columns": airtableToolParams("create", map[string]any{
			"columns": map[string]any{"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": []any{}},
		}),
		"options": airtableToolParams("search", map[string]any{"options": model}),
		"options.typecast": airtableToolParams("create", map[string]any{
			"columns": map[string]any{"mappingMode": "defineBelow", "value": map[string]any{"Name": modelValue("name", "")}},
			"options": map[string]any{"typecast": modelValue("convert", "")},
		}),
		"options.updateAllMatches": airtableToolParams("update", map[string]any{
			"columns": map[string]any{"mappingMode": "defineBelow", "matchingColumns": []any{"Email"},
				"value": map[string]any{"Email": modelValue("email", "")}},
			"options": map[string]any{"updateAllMatches": formExpression("{{ $json.all }}")},
		}),
	} {
		err := tool.Validate(workflow.Node{Parameters: parameters})
		var refusal *nodes.ToolFormParameterError
		if !errors.As(err, &refusal) || refusal.Key != key {
			t.Errorf("Validate(model in %s) = %v, want a refusal on %s", key, err, key)
		}
	}
	// The mapping's shape is the author's: which columns are written and
	// which one finds the record.
	for name, columns := range map[string]any{
		"the mapping as an expression": model,
		"the matching column":          map[string]any{"mappingMode": "defineBelow", "matchingColumns": modelValue("match", ""), "value": map[string]any{}},
		"the list of columns":          map[string]any{"mappingMode": "defineBelow", "value": model},
	} {
		err := tool.Validate(workflow.Node{Parameters: airtableToolParams("update", map[string]any{"columns": columns})})
		var refusal *nodes.ToolFormParameterError
		if !errors.As(err, &refusal) || refusal.Key != "columns" {
			t.Errorf("Validate(%s) = %v, want a refusal on columns", name, err)
		}
	}
	// $fromAI in plain text is refused wherever it is written.
	plain := airtableToolParams("search", map[string]any{"filterByFormula": "{Name} = '$fromAI(\"name\")'"})
	if err := tool.Validate(workflow.Node{Parameters: plain}); err == nil || !strings.Contains(err.Error(), "plain text") {
		t.Errorf("Validate(plain $fromAI) = %v, want the plain-text refusal", err)
	}
	// The base node's own rule still applies.
	unknown := airtableToolParams("list", nil)
	if err := tool.Validate(workflow.Node{Parameters: unknown}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("Validate(list) = %v, want the Airtable node's refusal", err)
	}
}

// The executor checks a tool call itself before anything is sent: the
// descriptor is data, and the agent's word is not taken.
func TestTheAirtableExecutorRefusesAToolCallWhoseReachIsNotTheAuthors(t *testing.T) {
	t.Parallel()

	harness := newAirtableHarness(t)
	asTool := engine.Request{Credentials: harness.fake.credentials(), FromAIArguments: map[string]any{"choice": "tblOTHER"}}
	for key, parameters := range map[string]map[string]any{
		"table":     airtableParameters("search", map[string]any{"table": map[string]any{"__rl": true, "mode": "id", "value": formExpression("{{ $fromAI('choice') }}")}}),
		"operation": airtableParameters("search", map[string]any{"operation": formExpression("{{ $fromAI('choice') }}")}),
		"columns": airtableParameters("create", map[string]any{
			"columns": map[string]any{"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": []any{}},
		}),
		"options.updateAllMatches": airtableParameters("update", map[string]any{
			"columns": map[string]any{"mappingMode": "defineBelow", "matchingColumns": []any{"Email"}, "value": map[string]any{"Email": "a@example.test"}},
			"options": map[string]any{"updateAllMatches": formExpression("{{ $fromAI('choice') }}")},
		}),
	} {
		_, err := harness.executor.Execute(context.Background(), airtableIR(parameters), itemsOf(map[string]any{"Name": "Ada"}), asTool)
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: Execute() error = %v, want a refusal naming it", key, err)
		}
	}
	if calls := harness.fake.received(); len(calls) != 0 {
		t.Fatalf("Airtable was called before the refusal: %#v", calls)
	}

	// Run as a step, the same node may take its table from data.
	step := airtableParameters("search", map[string]any{"table": map[string]any{"__rl": true, "mode": "id", "value": formExpression("{{ $json.table }}")}})
	if _, err := harness.run(step, itemsOf(map[string]any{"table": fakeAirtableTable}), false); err != nil {
		t.Fatalf("step Execute() error = %v", err)
	}
}

// --- Run through an agent ---------------------------------------------------------

// airtableLookup is the server's executors with the Airtable executor aimed at
// the fake, as the agent finds a tool form's base executor.
type airtableLookup struct {
	executors *engine.Registry
	airtable  engine.Executor
}

func (lookup airtableLookup) Lookup(id string) (engine.Executor, bool) {
	if id == nodes.AirtableExecutorID {
		return lookup.airtable, true
	}
	return lookup.executors.Lookup(id)
}

type airtableAgentRig struct {
	airtable *airtableHarness
	model    *recordingModel
	harness  formHarness
	agent    engine.Executor
	creds    credentialMap
}

func newAirtableAgentRig(t *testing.T, bodies ...string) *airtableAgentRig {
	t.Helper()
	airtable := newAirtableHarness(t)
	model := newRecordingModel(t, bodies...)
	policy := allowing(model.server, airtable.fake.server)
	harness := newFormHarness(t, policy)
	agent := nodes.NewAgentExecutor(ai.NewLoopRuntime(), policy, nil,
		nodes.WithAgentToolForms(harness.definitions, airtableLookup{executors: harness.executors, airtable: airtable.executor}))
	credential := airtable.fake.credentials().(chatCredentials)["cred"]
	credential.ID = "cred-airtable"
	return &airtableAgentRig{
		airtable: airtable, model: model, harness: harness, agent: agent,
		creds: credentialMap{"cred-key": modelCredential(), "cred-airtable": credential},
	}
}

func (rig *airtableAgentRig) tool(t *testing.T, name string, parameters map[string]any) workflow.Item {
	t.Helper()
	return rig.harness.descriptor(t, nodes.AirtableToolNodeType, workflow.V(1), name, parameters,
		map[string]string{nodes.AirtableCredentialType: "cred-airtable"})
}

func (rig *airtableAgentRig) run(t *testing.T, tools ...workflow.Item) {
	t.Helper()
	if _, err := runFormAgent(t, rig.agent, rig.model, tools, rig.creds); err != nil {
		t.Fatalf("agent Execute() error = %v\ncalls: %#v", err, rig.airtable.fake.received())
	}
}

// The model's formula and bound reach Airtable as the search's query, on the
// author's base and table, and the records found are what the model reads.
func TestTheAirtableToolSearchesWithTheModelsFormula(t *testing.T) {
	rig := newAirtableAgentRig(t,
		toolCall("Find_Contacts", map[string]any{"filter": "{Status} = 'Lead'", "limit": 1}),
		assistantAnswer("found one"),
	)
	rig.airtable.fake.add(rig.airtable.fake.table(),
		map[string]any{"Name": "Ada", "Status": "Lead"},
		map[string]any{"Name": "Grace", "Status": "Customer"},
		map[string]any{"Name": "Linus", "Status": "Lead"},
	)
	tool := rig.tool(t, "Find Contacts", airtableToolParams("search", map[string]any{
		"toolDescription": "Finds contacts.",
		"filterByFormula": modelValue("filter", "an Airtable formula"),
		"returnAll":       false,
		"limit":           formExpression("{{ $fromAI('limit', 'how many', 'number') }}"),
	}))

	rig.run(t, tool)
	calls := rig.airtable.fake.received()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one list", calls)
	}
	checkCalls(t, calls, fakeAirtableTable)
	if got := calls[0].Query.Get("filterByFormula"); got != "{Status} = 'Lead'" {
		t.Errorf("filterByFormula = %q, want the model's formula", got)
	}
	if got := calls[0].Query.Get("maxRecords"); got != "1" {
		t.Errorf("maxRecords = %q, want the model's bound", got)
	}
	turns := rig.model.toolTurns(t)
	if len(turns) != 1 || !strings.Contains(turns[0], "Ada") || strings.Contains(turns[0], "Linus") || strings.Contains(turns[0], "Grace") {
		t.Errorf("tool turns = %v, want the one record found", turns)
	}
}

// A create writes the model's values into the columns the author mapped,
// beside the author's own fixed value, and nothing from the agent's input.
func TestTheAirtableToolCreatesTheRecordTheModelDescribes(t *testing.T) {
	rig := newAirtableAgentRig(t,
		toolCall("Add_Contact", map[string]any{"name": "Ada", "email": modelTemplate}),
		assistantAnswer("added"),
	)
	tool := rig.tool(t, "Add Contact", airtableToolParams("create", map[string]any{
		"toolDescription": "Adds a contact.",
		"columns": map[string]any{"mappingMode": "defineBelow", "matchingColumns": []any{}, "value": map[string]any{
			"Name": modelValue("name", "the name"), "Email": modelValue("email", "the address"), "Source": "Agent",
		}},
	}))

	rig.run(t, tool)
	calls := rig.airtable.fake.received()
	if len(calls) != 1 || calls[0].Method != "POST" {
		t.Fatalf("calls = %#v, want one create", calls)
	}
	records := calls[0].records()
	if len(records) != 1 {
		t.Fatalf("records = %#v, want one", records)
	}
	fields := fieldsOf(records[0])
	if fields["Name"] != "Ada" || fields["Source"] != "Agent" || fields["Email"] != modelTemplate || len(fields) != 3 {
		t.Errorf("fields = %#v, want the model's values as sent beside the author's", fields)
	}
}

// A model's record ID that is not one is refused by the Airtable node itself,
// and nothing is sent.
func TestTheAirtableToolRefusesARecordIDThatIsNotOne(t *testing.T) {
	rig := newAirtableAgentRig(t,
		toolCall("Read_Contact", map[string]any{"record": "../tblOTHER"}),
		assistantAnswer("could not"),
	)
	tool := rig.tool(t, "Read Contact", airtableToolParams("get", map[string]any{"id": modelValue("record", "the record ID")}))

	rig.run(t, tool)
	if calls := rig.airtable.fake.received(); len(calls) != 0 {
		t.Fatalf("calls = %#v, want none for a malformed record ID", calls)
	}
	if turns := rig.model.toolTurns(t); len(turns) != 1 || !strings.Contains(strings.ToLower(turns[0]), "rec") {
		t.Errorf("tool turns = %v, want the refusal", turns)
	}
}
