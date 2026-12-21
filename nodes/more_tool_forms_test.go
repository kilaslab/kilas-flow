package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Date & Time, Slack and Supabase tools: what the author fixes, what the
// model fills, and an agent running each through the agent's tool path, the
// Slack and Supabase ones against in-process stand-ins.

// swappedLookup is the server's executors with one executor replaced, as the
// agent finds a tool form's base executor.
type swappedLookup struct {
	executors *engine.Registry
	id        string
	executor  engine.Executor
}

func (lookup swappedLookup) Lookup(id string) (engine.Executor, bool) {
	if id == lookup.id {
		return lookup.executor, true
	}
	return lookup.executors.Lookup(id)
}

// toolFormAgent is an agent that runs tool forms over the server's executors,
// with the one given executor (if any) swapped in for its stand-in.
func toolFormAgent(t *testing.T, policy safehttp.Policy, id string, executor engine.Executor) formHarness {
	t.Helper()
	harness := newFormHarness(t, policy)
	if id != "" {
		harness.agent = nodes.NewAgentExecutor(ai.NewLoopRuntime(), policy, nil,
			nodes.WithAgentToolForms(harness.definitions, swappedLookup{executors: harness.executors, id: id, executor: executor}))
	}
	return harness
}

// runToolAgent runs the agent on an input item of its own, which no tool
// should send anywhere or answer with.
func runToolAgent(t *testing.T, harness formHarness, model *recordingModel, credentials engine.CredentialResolver, tools ...workflow.Item) {
	t.Helper()
	_, err := harness.agent.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Do it."}), workflow.NodeInput{
		"main":  {{JSON: map[string]any{"chatInput": "agent-input-text", "operation": "getCurrentDate", "tableId": "secrets"}}},
		"model": {modelItem(model.server.URL)},
		"tools": tools,
	}, engine.Request{Credentials: credentials, Execution: agentExecution(), Env: map[string]string{"SECRET": secretValue}})
	if err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
}

// --- Validation ---------------------------------------------------------------

func toolDefinition(t *testing.T, toolType string, version workflow.TypeVersion) func(map[string]any) error {
	t.Helper()
	definitions, _, _ := toolFormCatalogue(t, safehttp.DefaultPolicy())
	definition, found := definitions.Get(toolType, version)
	if !found {
		t.Fatalf("%s v%s is not registered", toolType, version)
	}
	return func(parameters map[string]any) error {
		return definition.Validate(workflow.Node{Parameters: parameters})
	}
}

func withParams(base map[string]any, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for key, value := range base {
		out[key] = value
	}
	for key, value := range extra {
		out[key] = value
	}
	return out
}

func wantRefusalOn(t *testing.T, err error, key string) {
	t.Helper()
	var refusal *nodes.ToolFormParameterError
	if errors.As(err, &refusal) && refusal.Key == key {
		return
	}
	if err != nil && key != "" && strings.Contains(err.Error(), key) {
		return
	}
	t.Errorf("Validate() = %v, want a refusal on %s", err, key)
}

func slackPostParams(extra map[string]any) map[string]any {
	return withParams(map[string]any{
		"toolDescription": "Posts to the team.", "authentication": "accessToken", "resource": "message", "operation": "post",
		"select":    "channel",
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": modelValue("channel", "the channel ID")},
		"text":      modelValue("text", "the message"),
	}, extra)
}

func TestTheSlackToolKeepsWhatKindOfCallItMakesTheAuthors(t *testing.T) {
	t.Parallel()
	validate := toolDefinition(t, nodes.SlackToolNodeType, workflow.V(2))

	for name, parameters := range map[string]map[string]any{
		"a post the model addresses and writes": slackPostParams(map[string]any{
			"otherOptions": map[string]any{"thread_ts": modelValue("thread", "the thread to reply in"), "sendAsUser": "Helper"},
		}),
		"a search the model words and bounds": {
			"toolDescription": "Searches.", "resource": "message", "operation": "search",
			"query": modelValue("query", ""), "limit": formExpression("{{ $fromAI('limit', '', 'number') }}"),
		},
		"a member the model names": {
			"toolDescription": "Looks up.", "resource": "user", "operation": "info",
			"user": map[string]any{"__rl": true, "mode": "id", "value": modelValue("user", "")},
		},
	} {
		if err := validate(parameters); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}
	for key, parameters := range map[string]map[string]any{
		"operation":               slackPostParams(map[string]any{"operation": modelValue("operation", "")}),
		"resource":                slackPostParams(map[string]any{"resource": formExpression("{{ $json.resource }}")}),
		"authentication":          slackPostParams(map[string]any{"authentication": modelValue("how", "")}),
		"select":                  slackPostParams(map[string]any{"select": modelValue("where", "channel or user")}),
		"messageType":             slackPostParams(map[string]any{"messageType": modelValue("kind", "")}),
		"otherOptions":            slackPostParams(map[string]any{"otherOptions": formExpression("{{ $fromAI('options', '', 'json') }}")}),
		"otherOptions.sendAsUser": slackPostParams(map[string]any{"otherOptions": map[string]any{"sendAsUser": modelValue("name", "")}}),
		"otherOptions.botProfile": slackPostParams(map[string]any{"otherOptions": map[string]any{
			"botProfile": map[string]any{"imageValues": map[string]any{"profilePhotoType": "image", "icon_url": modelValue("icon", "")}},
		}}),
	} {
		wantRefusalOn(t, validate(parameters), key)
	}
	// The Slack node's own rule still applies.
	if err := validate(slackPostParams(map[string]any{"resource": "channel", "operation": "create"})); err == nil || !strings.Contains(err.Error(), "does not implement") {
		t.Errorf("Validate(channel create) = %v, want the Slack node's refusal", err)
	}
}

func supabaseToolParams(operation string, extra map[string]any) map[string]any {
	return withParams(map[string]any{
		"toolDescription": "Works with the leads table.", "authentication": nodes.SupabaseSecretKey,
		"resource": nodes.SupabaseResourceRow, "operation": operation, "tableId": "leads",
	}, extra)
}

func TestTheSupabaseToolKeepsWhatItReachesTheAuthors(t *testing.T) {
	t.Parallel()
	validate := toolDefinition(t, nodes.SupabaseToolNodeType, workflow.V(1))

	condition := func(fields map[string]any) map[string]any {
		row := map[string]any{"keyName": "id", "condition": "eq", "keyValue": modelValue("id", "the lead ID")}
		for key, value := range fields {
			row[key] = value
		}
		return pgConditions(row)
	}
	for name, parameters := range map[string]map[string]any{
		"a read the model bounds in the author's order": supabaseToolParams("getAll", map[string]any{
			"filterType": nodes.SupabaseFilterNone, "returnAll": false,
			"limit": formExpression("{{ $fromAI('limit', '', 'number') }}"), "orderBy": "created_at.desc",
		}),
		"a get by the model's id": supabaseToolParams("get", map[string]any{"filters": pgConditions(map[string]any{"keyName": "id", "keyValue": modelValue("id", "")})}),
		"an update by the model's id": supabaseToolParams("update", map[string]any{
			"filterType": nodes.SupabaseFilterManual, "matchType": nodes.SupabaseMatchAll, "filters": condition(nil),
			"dataToSend": nodes.SupabaseDefineBelow, "fieldsUi": pgFields("status", modelValue("status", "")),
		}),
		"a delete by a string filter the model fills": supabaseToolParams("delete", map[string]any{
			"filterType": nodes.SupabaseFilterString, "filterString": "id=eq.$1",
			"filterStringParameters": map[string]any{"values": []any{map[string]any{"value": modelValue("id", "")}}},
		}),
		"a create the model fills": supabaseToolParams("create", map[string]any{
			"dataToSend": nodes.SupabaseDefineBelow, "fieldsUi": pgFields("name", modelValue("name", ""), "source", "agent"),
		}),
	} {
		if err := validate(parameters); err != nil {
			t.Errorf("Validate(%s) = %v", name, err)
		}
	}
	model := modelValue("choice", "")
	update := func(extra map[string]any) map[string]any {
		return supabaseToolParams("update", withParams(map[string]any{
			"filterType": nodes.SupabaseFilterManual, "filters": condition(nil), "fieldsUi": pgFields("status", "done"),
		}, extra))
	}
	for key, parameters := range map[string]map[string]any{
		"operation":                       update(map[string]any{"operation": model}),
		"tableId":                         update(map[string]any{"tableId": model}),
		"schema":                          update(map[string]any{"useCustomSchema": true, "schema": formExpression("{{ $json.schema }}")}),
		"useCustomSchema":                 update(map[string]any{"useCustomSchema": model}),
		"filterType":                      update(map[string]any{"filterType": model}),
		"matchType":                       update(map[string]any{"matchType": model}),
		"filterString":                    update(map[string]any{"filterType": nodes.SupabaseFilterString, "filterString": model}),
		"dataToSend":                      supabaseToolParams("create", map[string]any{"dataToSend": nodes.SupabaseAutoMap}),
		"filters":                         update(map[string]any{"filters": formExpression("{{ $fromAI('filters', '', 'json') }}")}),
		"filters.conditions[0].keyName":   update(map[string]any{"filters": condition(map[string]any{"keyName": model})}),
		"filters.conditions[0].condition": update(map[string]any{"filters": condition(map[string]any{"condition": model})}),
		"filters.conditions[0].searchFunction": update(map[string]any{"filters": condition(map[string]any{
			"condition": "fullText", "searchFunction": model,
		})}),
		"fieldsUi":                        update(map[string]any{"fieldsUi": map[string]any{"fieldValues": model}}),
		"fieldsUi.fieldValues[0].fieldId": update(map[string]any{"fieldsUi": pgFields(model, "done")}),
		"orderBy":                         supabaseToolParams("getAll", map[string]any{"filterType": nodes.SupabaseFilterNone, "orderBy": model}),
	} {
		wantRefusalOn(t, validate(parameters), key)
	}
	// The Supabase node's own rule still applies: an update needs a filter.
	if err := validate(supabaseToolParams("update", map[string]any{"filterType": nodes.SupabaseFilterManual, "filters": pgConditions(), "fieldsUi": pgFields("status", "done")})); err == nil {
		t.Error("Validate(update with no condition) accepted it")
	}
}

func TestTheDateTimeToolKeepsItsOperationTheAuthors(t *testing.T) {
	t.Parallel()
	validate := toolDefinition(t, nodes.DateTimeToolNodeType, workflow.V(1))

	format := map[string]any{"toolDescription": "Formats a date.", "operation": "formatDate", "date": modelValue("date", ""),
		"format": modelValue("format", ""), "timezone": modelValue("zone", ""), "outputField": "formatted"}
	if err := validate(format); err != nil {
		t.Errorf("Validate(format) = %v", err)
	}
	wantRefusalOn(t, validate(withParams(format, map[string]any{"operation": modelValue("operation", "")})), "operation")
	if err := validate(withParams(format, map[string]any{"operation": "toUnixMillis"})); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("Validate(toUnixMillis) = %v, want the Date & Time node's refusal", err)
	}
}

// --- The executors' own check ----------------------------------------------------

// Run as a tool, the Slack and Supabase executors check the call themselves
// before anything is sent: the descriptor is data, and the agent's word is
// not taken. Run as a step, the same node may take those choices from data.
func TestTheSlackAndSupabaseExecutorsRefuseAToolCallWhoseKindIsNotTheAuthors(t *testing.T) {
	t.Parallel()

	stub := newChatStub(t, slackOK)
	slack := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	asTool := slackBot(stub)
	asTool.FromAIArguments = map[string]any{"choice": "user"}
	for key, parameters := range map[string]map[string]any{
		"select":                  slackPostParams(map[string]any{"select": formExpression("{{ $fromAI('choice') }}")}),
		"otherOptions.sendAsUser": slackPostParams(map[string]any{"otherOptions": map[string]any{"sendAsUser": formExpression("{{ $fromAI('choice') }}")}}),
	} {
		parameters["channelId"] = map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"}
		parameters["text"] = "hello"
		_, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), asTool)
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("slack %s: Execute() error = %v, want a refusal naming it", key, err)
		}
	}
	if calls := stub.received(); len(calls) != 0 {
		t.Fatalf("Slack was called before the refusal: %#v", calls)
	}
	step := slackPostParams(map[string]any{"select": formExpression("{{ $json.where }}"),
		"channelId": map[string]any{"__rl": true, "mode": "id", "value": "C0123456789"}, "text": "hello"})
	if _, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, step),
		workflow.NodeInput{"main": {{JSON: map[string]any{"where": "channel"}}}}, slackBot(stub)); err != nil {
		t.Fatalf("slack step Execute() error = %v", err)
	}

	fake := newFakePostgREST(t)
	fake.table("public", "leads", map[string]any{"id": float64(1), "status": "new"})
	for key, parameters := range map[string]map[string]any{
		"tableId":    supabaseToolParams("getAll", map[string]any{"tableId": formExpression("{{ $fromAI('choice') }}")}),
		"dataToSend": supabaseToolParams("create", map[string]any{"dataToSend": nodes.SupabaseAutoMap}),
		"filters.conditions[0].keyName": supabaseToolParams("delete", map[string]any{"filterType": nodes.SupabaseFilterManual,
			"filters": pgConditions(map[string]any{"keyName": formExpression("{{ $fromAI('choice') }}"), "condition": "eq", "keyValue": "1"})}),
	} {
		_, err := runSupabase(t, fake, parameters, func(run *pgRun) { run.request.FromAIArguments = map[string]any{"choice": "status"} })
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("supabase %s: Execute() error = %v, want a refusal naming it", key, err)
		}
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Fatalf("Supabase was called before the refusal: %#v", calls)
	}
	if rows, err := runSupabase(t, fake, supabaseToolParams("getAll", map[string]any{"tableId": formExpression("{{ $json.table }}"), "filterType": nodes.SupabaseFilterNone}),
		func(run *pgRun) { run.input = workflow.NodeInput{"main": {{JSON: map[string]any{"table": "leads"}}}} }); err != nil || len(rows) != 1 {
		t.Fatalf("supabase step = %#v, %v; want the one row", rows, err)
	}
}

// Run as a tool, an Update or a Delete refuses a like or ilike pattern made
// only of wildcards, from a condition's value or a string filter's
// parameter, at the top level or inside a tree: it would write every row.
// A read takes it, and so does the same node run as a step.
func TestTheSupabaseToolRefusesAWriteByAPatternOfWildcardsAlone(t *testing.T) {
	t.Parallel()
	asTool := func(run *pgRun) { run.request.FromAIArguments = map[string]any{"id": "x"} }
	manual := func(operation, condition string, value any) map[string]any {
		parameters := supabaseToolParams(operation, map[string]any{"filterType": nodes.SupabaseFilterManual,
			"filters": pgConditions(map[string]any{"keyName": "status", "condition": condition, "keyValue": value})})
		if operation == "update" {
			parameters["fieldsUi"] = pgFields("status", "done")
		}
		return parameters
	}
	byString := func(operation, filter string, value any) map[string]any {
		parameters := supabaseToolParams(operation, map[string]any{"filterType": nodes.SupabaseFilterString,
			"filterString": filter, "filterStringParameters": pgParameters(value)})
		if operation == "update" {
			parameters["fieldsUi"] = pgFields("status", "done")
		}
		return parameters
	}
	leads := func() *fakePostgREST {
		fake := newFakePostgREST(t)
		fake.table("public", "leads", map[string]any{"id": float64(1), "status": "new"}, map[string]any{"id": float64(2), "status": "won"})
		return fake
	}
	for name, parameters := range map[string]map[string]any{
		"delete, ilike *":               manual("delete", "ilike", "*"),
		"delete, like %%":               manual("delete", "like", "%%"),
		"update, ilike * *":             manual("update", "ilike", " * * "),
		"update, like _%":               manual("update", "like", "_%"),
		"delete, string top level":      byString("delete", "status=ilike.$1", "*"),
		"delete, string not.like":       byString("delete", "status=not.like.$1", "%"),
		"delete, string in a tree":      byString("delete", "or=(id.eq.0,status.ilike.$1)", "**"),
		"update, string in a tree":      byString("update", "and=(id.gt.0,or(status.like.$1))", "%"),
		"delete, string quoted pattern": byString("delete", `or=(status.ilike."*$1*")`, ""),
		"delete, string any of":         byString("delete", "status=ilike(any).{$1,b}", "*"),
	} {
		fake := leads()
		_, err := runSupabase(t, fake, parameters, asTool)
		if err == nil || !strings.Contains(err.Error(), "made only of wildcards") {
			t.Errorf("%s: error = %v, want the pattern refused", name, err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%s: Supabase was called: %s %s", name, calls[0].Method, calls[0].RawQuery)
		}
	}

	// A pattern with text in it is the model's to give; a read may match
	// every row; a step is the author's own.
	for name, test := range map[string]struct {
		parameters map[string]any
		options    []func(*pgRun)
	}{
		"tool delete, pattern with text": {manual("delete", "ilike", "*ne*"), []func(*pgRun){asTool}},
		"tool delete, string with text":  {byString("delete", "status=ilike.$1", "n%"), []func(*pgRun){asTool}},
		"tool read, ilike *":             {byString("getAll", "status=ilike.$1", "*"), []func(*pgRun){asTool}},
		"step delete, ilike *":           {manual("delete", "ilike", "*"), nil},
	} {
		fake := leads()
		if _, err := runSupabase(t, fake, test.parameters, test.options...); err != nil {
			t.Errorf("%s: error = %v, want it run", name, err)
		}
		if len(fake.received()) == 0 {
			t.Errorf("%s: Supabase was not called", name)
		}
	}
}

// Run as a tool, Send goes to the kind of target the author chose: Slack's
// channel field takes a member too, so the model's channel may not be a
// member's ID or @name, nor its member a channel's ID or #name. Run as a
// step, the same values are the author's own and go through.
func TestTheSlackToolSendsOnlyToTheKindOfTargetTheAuthorChose(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, slackOK)
	slack := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	asTool := slackBot(stub)
	asTool.FromAIArguments = map[string]any{"text": "hello"}
	toChannel := func(value string) map[string]any {
		return slackPostParams(map[string]any{"channelId": map[string]any{"__rl": true, "mode": "id", "value": value}, "text": "hello"})
	}
	toUser := func(mode, value string) map[string]any {
		return slackPostParams(map[string]any{"select": "user", "channelId": nil,
			"user": map[string]any{"__rl": true, "mode": mode, "value": value}, "text": "hello"})
	}
	refused := map[string]map[string]any{
		"channel, a user ID":       toChannel("U0123456789"),
		"channel, a grid user ID":  toChannel("W0123456789"),
		"channel, an @name":        toChannel("@ada"),
		"user, a channel ID":       toUser("id", "C0123456789"),
		"user, a private group ID": toUser("id", "G0123456789"),
		"user, a DM ID":            toUser("id", "D0123456789"),
		"user, a #name":            toUser("username", "#general"),
	}
	for name, parameters := range refused {
		_, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), asTool)
		if err == nil || !strings.Contains(err.Error(), "this tool sends") {
			t.Errorf("%s: Execute() error = %v, want the target refused", name, err)
		}
	}
	if calls := stub.received(); len(calls) != 0 {
		t.Fatalf("Slack was called for a refused target: %#v", calls)
	}
	for name, parameters := range map[string]map[string]any{
		"channel, a channel ID": toChannel("C0123456789"),
		"channel, a #name":      toChannel("#general"),
		"user, a user ID":       toUser("id", "U0123456789"),
		"user, a username":      toUser("username", "ada"),
	} {
		if _, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, parameters), oneItem(), asTool); err != nil {
			t.Errorf("%s: Execute() error = %v", name, err)
		}
	}
	if _, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, toChannel("U0123456789")), oneItem(), slackBot(stub)); err != nil {
		t.Errorf("step to a member through the channel field: Execute() error = %v", err)
	}
}

// Run as a tool whose author confined the search to channels, the model's
// query may not name others with in: or -in:, in any case; a query without
// them is searched in the author's channels, and a search the author left
// open takes them.
func TestTheSlackToolKeepsASearchInTheAuthorsChannels(t *testing.T) {
	t.Parallel()
	stub := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusOK, `{"ok":true,"messages":{"total":0,"paging":{"count":20,"total":0,"page":1,"pages":1},"matches":[]}}`
	})
	slack := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	asTool := slackOAuth(stub, map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"})
	asTool.FromAIArguments = map[string]any{"query": "x"}
	search := func(query string, channels any) map[string]any {
		parameters := map[string]any{"toolDescription": "Searches.", "authentication": "oAuth2", "resource": "message",
			"operation": "search", "query": query, "limit": 5.0}
		if channels != nil {
			parameters["options"] = map[string]any{"searchChannel": channels}
		}
		return parameters
	}
	for _, query := range []string{"deploy in:#secrets", "in:@ada", "deploy -in:#general", "deploy IN:#secrets", "deploy\tIn:<#C0123456789>", "(in:#a)"} {
		_, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, search(query, []any{"general"})), oneItem(), asTool)
		if err == nil || !strings.Contains(err.Error(), "in: or -in:") {
			t.Errorf("%q: Execute() error = %v, want the query refused", query, err)
		}
	}
	if calls := stub.received(); len(calls) != 0 {
		t.Fatalf("Slack was called for a refused query: %#v", calls)
	}
	for _, test := range []struct {
		query    string
		channels any
		want     string
	}{
		{"join: the plan", []any{"general"}, "join: the plan in:#general"},
		{"deploy in:#secrets", nil, "deploy in:#secrets"},
	} {
		if _, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, search(test.query, test.channels)), oneItem(), asTool); err != nil {
			t.Errorf("%q: Execute() error = %v", test.query, err)
			continue
		}
		calls := stub.received()
		if got := calls[len(calls)-1].Query.Get("query"); got != test.want {
			t.Errorf("%q: query sent = %q, want %q", test.query, got, test.want)
		}
	}
	// Run as a step, the author's own query may name channels too.
	if _, err := slack.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackOAuthCredentialType, search("deploy in:#ops", []any{"general"})), oneItem(),
		slackOAuth(stub, map[string]string{"access_token": "xoxb-bot", "user_access_token": "xoxp-user"})); err != nil {
		t.Errorf("step search: Execute() error = %v", err)
	}
}

// --- Through an agent ------------------------------------------------------------

// The model fills the date and the format; the author's operation is what
// runs even when the model names another, and the answer is the result alone,
// not the agent's input item.
func TestTheDateTimeToolFormatsTheModelsDateWithTheAuthorsOperation(t *testing.T) {
	model := newRecordingModel(t,
		toolCall("Format_Date", map[string]any{
			"date": "2026-03-01T10:30:00Z", "format": "cccc d MMMM yyyy", "zone": "Asia/Jakarta",
			"operation": "getCurrentDate",
		}),
		assistantAnswer("done"),
	)
	policy := allowing(model.server)
	harness := toolFormAgent(t, policy, "", nil)
	tool := harness.descriptor(t, nodes.DateTimeToolNodeType, workflow.V(1), "Format Date", map[string]any{
		"toolDescription": "Formats a date for people.", "operation": "formatDate",
		"date": modelValue("date", "the date"), "format": modelValue("format", "Luxon tokens"),
		"timezone": modelValue("zone", "an IANA zone"), "outputField": "formatted",
	}, nil)

	runToolAgent(t, harness, model, credentialMap{"cred-key": modelCredential()}, tool)
	turns := model.toolTurns(t)
	if len(turns) != 1 {
		t.Fatalf("tool turns = %v, want one", turns)
	}
	var answer []map[string]any
	if err := json.Unmarshal([]byte(turns[0]), &answer); err != nil {
		var single map[string]any
		if err := json.Unmarshal([]byte(turns[0]), &single); err != nil {
			t.Fatalf("tool turn %q is not JSON", turns[0])
		}
		answer = []map[string]any{single}
	}
	if len(answer) != 1 || answer[0]["formatted"] != "Sunday 1 March 2026" || len(answer[0]) != 1 {
		t.Errorf("tool answer = %v, want the formatted date alone", answer)
	}
	if strings.Contains(turns[0], "agent-input-text") {
		t.Errorf("tool answer %q carries the agent's input item", turns[0])
	}
}

// A model's value is data: one that looks like a template is not evaluated.
func TestTheDateTimeToolDoesNotEvaluateTheModelsText(t *testing.T) {
	model := newRecordingModel(t,
		toolCall("Format_Date", map[string]any{"date": "2026-03-01", "format": "'" + modelTemplate + "' yyyy"}),
		assistantAnswer("done"),
	)
	harness := toolFormAgent(t, allowing(model.server), "", nil)
	tool := harness.descriptor(t, nodes.DateTimeToolNodeType, workflow.V(1), "Format Date", map[string]any{
		"toolDescription": "Formats a date.", "operation": "formatDate",
		"date": modelValue("date", ""), "format": modelValue("format", ""), "timezone": "UTC", "outputField": "formatted",
	}, nil)
	runToolAgent(t, harness, model, credentialMap{"cred-key": modelCredential()}, tool)
	turns := model.toolTurns(t)
	if len(turns) != 1 || strings.Contains(turns[0], secretValue) || !strings.Contains(turns[0], "2026") {
		t.Errorf("tool turns = %v, want the model's text kept as text", turns)
	}
}

func slackToolRig(t *testing.T, answer func(chatCall) (int, string), bodies ...string) (*recordingModel, *chatStub, formHarness, credentialMap) {
	t.Helper()
	model := newRecordingModel(t, bodies...)
	stub := newChatStub(t, answer)
	policy := allowing(model.server, stub.Server)
	harness := toolFormAgent(t, policy, nodes.SlackExecutorID, nodes.NewSlackExecutorAt(policy, stub.URL))
	credential := scopedTo(stub, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"})
	credential.ID = "cred-slack"
	return model, stub, harness, credentialMap{"cred-key": modelCredential(), "cred-slack": credential}
}

// The model's channel and text reach Slack as the post's, as text, under the
// author's bot name; a select or operation the model sends is ignored.
func TestTheSlackToolPostsTheModelsTextToTheModelsChannel(t *testing.T) {
	model, stub, harness, credentials := slackToolRig(t, slackOK,
		toolCall("Post_Update", map[string]any{
			"channel": "C0999999999", "text": "Release is out " + modelTemplate,
			"select": "user", "operation": "update", "sendAsUser": "CEO",
		}),
		assistantAnswer("posted"),
	)
	tool := harness.descriptor(t, nodes.SlackToolNodeType, workflow.V(2), "Post Update", slackPostParams(map[string]any{
		"toolDescription": "Posts an update to a channel.",
		"otherOptions":    map[string]any{"sendAsUser": "Release Bot"},
	}), map[string]string{nodes.SlackCredentialType: "cred-slack"})

	runToolAgent(t, harness, model, credentials, tool)
	calls := stub.received()
	if len(calls) != 1 || calls[0].Path != "/chat.postMessage" {
		t.Fatalf("calls = %#v, want one chat.postMessage", calls)
	}
	body := calls[0].Body
	if body["channel"] != "C0999999999" || body["text"] != "Release is out "+modelTemplate || body["username"] != "Release Bot" {
		t.Errorf("post = %#v, want the model's channel and text as written, under the author's name", body)
	}
	if strings.Contains(calls[0].Authorization, "agent-input") || strings.Contains(stringify(body), "agent-input-text") {
		t.Errorf("post carries the agent's input: %#v", body)
	}
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "1663233118.856619") {
		t.Errorf("tool turns = %v, want Slack's answer", turns)
	}
}

// A search sends the model's query and bound with the user token.
func TestTheSlackToolSearchesWithTheModelsQuery(t *testing.T) {
	model, stub, harness, credentials := slackToolRig(t, func(call chatCall) (int, string) {
		return http.StatusOK, `{"ok":true,"messages":{"total":1,"matches":[{"text":"the launch plan","ts":"1.2"}],"paging":{"pages":1}}}`
	},
		toolCall("Search_Slack", map[string]any{"query": "launch in:#general", "limit": 5}),
		assistantAnswer("found"),
	)
	tool := harness.descriptor(t, nodes.SlackToolNodeType, workflow.V(2), "Search Slack", map[string]any{
		"toolDescription": "Searches Slack.", "authentication": "accessToken", "resource": "message", "operation": "search",
		"query": modelValue("query", "what to search for"), "returnAll": false,
		"limit": formExpression("{{ $fromAI('limit', 'how many', 'number') }}"),
	}, map[string]string{nodes.SlackCredentialType: "cred-slack"})

	runToolAgent(t, harness, model, credentials, tool)
	calls := stub.received()
	if len(calls) != 1 || calls[0].Path != "/search.messages" {
		t.Fatalf("calls = %#v, want one search", calls)
	}
	if got := calls[0].Query.Get("query") + stringify(calls[0].Body["query"]); !strings.Contains(got, "launch in:#general") {
		t.Errorf("search = %#v / %#v, want the model's query", calls[0].Query, calls[0].Body)
	}
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "the launch plan") {
		t.Errorf("tool turns = %v, want the match", turns)
	}
}

func stringify(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func supabaseToolRig(t *testing.T, bodies ...string) (*recordingModel, *fakePostgREST, formHarness, credentialMap) {
	t.Helper()
	model := newRecordingModel(t, bodies...)
	fake := newFakePostgREST(t)
	policy := fake.policy(t, strings.TrimPrefix(model.server.URL, "http://"))
	harness := toolFormAgent(t, policy, "", nil)
	credential := pgCredentials(fake.URL, pgKey)["supa"]
	credential.ID = "cred-supa"
	return model, fake, harness, credentialMap{"cred-key": modelCredential(), "cred-supa": credential}
}

func supabaseTool(t *testing.T, harness formHarness, name string, parameters map[string]any) workflow.Item {
	t.Helper()
	return harness.descriptor(t, nodes.SupabaseToolNodeType, workflow.V(1), name, parameters,
		map[string]string{nodes.SupabaseCredentialType: "cred-supa"})
}

// A read bounded by the model, on the author's table, whatever table the
// model names; the rows found are what the model reads.
func TestTheSupabaseToolReadsTheAuthorsTableUpToTheModelsLimit(t *testing.T) {
	model, fake, harness, credentials := supabaseToolRig(t,
		toolCall("List_Leads", map[string]any{"limit": 2, "tableId": "secrets"}),
		assistantAnswer("listed"),
	)
	fake.table("public", "leads",
		map[string]any{"id": float64(1), "name": "Ada"}, map[string]any{"id": float64(2), "name": "Grace"},
		map[string]any{"id": float64(3), "name": "Linus"})
	fake.table("public", "secrets", map[string]any{"id": float64(1), "token": "hunter2"})
	tool := supabaseTool(t, harness, "List Leads", supabaseToolParams("getAll", map[string]any{
		"filterType": nodes.SupabaseFilterNone, "returnAll": false, "orderBy": "id",
		"limit": formExpression("{{ $fromAI('limit', 'how many rows', 'number') }}"),
	}))

	runToolAgent(t, harness, model, credentials, tool)
	calls := fake.received()
	if len(calls) != 1 || !strings.HasSuffix(calls[0].Path, "/leads") || calls[0].Method != http.MethodGet {
		t.Fatalf("calls = %#v, want one read of leads", calls)
	}
	turns := model.toolTurns(t)
	if len(turns) != 1 || !strings.Contains(turns[0], "Ada") || !strings.Contains(turns[0], "Grace") ||
		strings.Contains(turns[0], "Linus") || strings.Contains(turns[0], "hunter2") {
		t.Errorf("tool turns = %v, want the first two leads only", turns)
	}
}

// An update finds its row by the author's column and the model's value, and
// writes the model's value into the author's column. A value that reads as a
// PostgREST filter stays one value: it matches no row and changes nothing.
func TestTheSupabaseToolUpdatesTheRowTheModelNamesAndNoOther(t *testing.T) {
	model, fake, harness, credentials := supabaseToolRig(t,
		toolCall("Set_Status", map[string]any{"id": "2", "status": "won " + modelTemplate}),
		toolCall("Set_Status", map[string]any{"id": "1&id=gt.0", "status": "lost"}),
		assistantAnswer("updated"),
	)
	fake.table("public", "leads",
		map[string]any{"id": "1", "status": "new"}, map[string]any{"id": "2", "status": "new"}, map[string]any{"id": "3", "status": "new"})
	tool := supabaseTool(t, harness, "Set Status", supabaseToolParams("update", map[string]any{
		"filterType": nodes.SupabaseFilterManual, "matchType": nodes.SupabaseMatchAll,
		"filters":    pgConditions(map[string]any{"keyName": "id", "condition": "eq", "keyValue": modelValue("id", "the lead ID")}),
		"dataToSend": nodes.SupabaseDefineBelow, "fieldsUi": pgFields("status", modelValue("status", "the new status")),
	}))

	runToolAgent(t, harness, model, credentials, tool)
	statuses := map[string]any{}
	for _, row := range fake.rows("public", "leads") {
		statuses[row["id"].(string)] = row["status"]
	}
	if statuses["1"] != "new" || statuses["2"] != "won "+modelTemplate || statuses["3"] != "new" {
		t.Errorf("rows = %#v, want lead 2 alone set to the model's text", statuses)
	}
	for _, call := range fake.received() {
		if call.Method == http.MethodPatch && strings.Contains(call.RawQuery, "gt.0") && !strings.Contains(call.RawQuery, "%26") {
			t.Errorf("the model's value reached the query as a filter: %s", call.RawQuery)
		}
	}
}
