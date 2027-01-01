package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/conditions"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shippedcatalogue"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/skills"
)

func agentSet(t *testing.T) *mcpCatalogue {
	t.Helper()
	set, err := agentCatalogue()
	if err != nil {
		t.Fatalf("build the agent tools: %v", err)
	}

	return set
}

// The set exists to be small. Assistants read the list on every turn, and
// OpenClaw passes on only the first 2,000 characters of the instructions.
func TestTheAgentSetIsSmall(t *testing.T) {
	set := agentSet(t)
	if len(set.descriptors) != len(mcpAgentTools) || len(set.descriptors) > 30 {
		t.Errorf("the agent set has %d tools of %d named, want all of them and at most 30", len(set.descriptors), len(mcpAgentTools))
	}
	encoded, err := json.Marshal(set.descriptors)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 24_000 {
		t.Errorf("the agent tools take %d bytes, want at most 24,000", len(encoded))
	}
	if len(mcpAgentInstructions) > 2000 {
		t.Errorf("the instructions are %d bytes, want at most 2,000", len(mcpAgentInstructions))
	}
}

// What the set leaves out is what an agent must not reach through it: the
// escape hatch, keys, secrets, tenants, deletions and this machine.
func TestTheAgentSetLeavesOutWhatIsNotAnAgents(t *testing.T) {
	set := agentSet(t)
	for _, tool := range set.descriptors {
		path := set.byName[tool.Name].verb.Path
		for _, kept := range []string{"api", "api-key", "auth", "tenant", "embed", "pack", "variable", "endpoint"} {
			if path == kept || strings.HasPrefix(path, kept+" ") {
				t.Errorf("%s is offered to agents", path)
			}
		}
		if strings.HasSuffix(path, " delete") || path == "credential create" || path == "credential update" || path == "workflow publish" {
			t.Errorf("%s is offered to agents", path)
		}
		properties, _ := tool.InputSchema["properties"].(map[string]any)
		for _, name := range []string{"file", "input_file", "out", "all", "skills_used"} {
			if _, offered := properties[name]; offered {
				t.Errorf("%s offers %s", tool.Name, name)
			}
		}
		if tool.Description == "" || tool.Title == "" || tool.Annotations == nil || tool.Annotations.ReadOnlyHint == nil || tool.Annotations.OpenWorldHint == nil {
			t.Errorf("%s lacks a description, a title or its hints", tool.Name)
		}
	}
	for _, name := range []string{"run", "exec_retry", "tool_call"} {
		index := slices.IndexFunc(set.descriptors, func(tool mcp.Tool) bool { return tool.Name == name })
		if hints := set.descriptors[index].Annotations; hints.DestructiveHint == nil || !*hints.DestructiveHint {
			t.Errorf("%s runs whatever the workflow does and is not marked destructive", name)
		}
	}
}

// A property that is not offered is refused, whatever the verb would take.
func TestTheAgentSetRefusesWhatItDoesNotOffer(t *testing.T) {
	set := agentSet(t)
	for name, arguments := range map[string]map[string]any{
		"workflow_create":   {"file": "/etc/passwd"},
		"workflow_activate": {"workflow_id": "wf_1", "all": true},
		"run":               {"workflow_id": "wf_1", "input_file": "/etc/passwd"},
	} {
		if call, err := set.byName[name].argv(arguments, nil); err == nil {
			t.Errorf("%s took %v and would run %v", name, arguments, call.argv)
		}
	}
	if _, err := set.byName["run"].argv(map[string]any{"workflow_id": "wf_1", "wait": true, "input": map[string]any{"n": 1}, "confirm": true}, nil); err != nil {
		t.Errorf("run refused its own arguments: %v", err)
	}
}

func TestTheAgentSetNamesSkillsThatExist(t *testing.T) {
	bundle, err := skills.LoadBundle()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(mcpAgentTools, func(tool agentTool) bool { return tool.path == "skills show" })
	for _, word := range strings.FieldsFunc(mcpAgentTools[index].description, func(letter rune) bool { return strings.ContainsRune(" ,.", letter) }) {
		if strings.HasPrefix(word, "kilasflow-") && !slices.ContainsFunc(bundle, func(skill skills.Skill) bool { return skill.Name == word }) {
			t.Errorf("the guide list names %s, which the bundle does not ship", word)
		}
	}
}

// bootCatalogueServer is bootContractServer with the nodes a server ships.
func bootCatalogueServer(t *testing.T) *httptest.Server {
	t.Helper()
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatalf("register the shipped nodes: %v", err)
	}
	srv := httptest.NewServer(api.NewServer(api.Deps{
		SignIn: signin.Fixed(config.AuthOff), Config: config.Default(), DB: stubPinger{}, Version: "0.0.0-test",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), NodeRegistry: registry,
		// Checking a document reads no stored workflow, but asks for a store.
		Workflows: struct{ repository.WorkflowRepository }{},
	}).Handler())
	t.Cleanup(srv.Close)

	return srv
}

func TestTheAgentExampleIsAValidWorkflow(t *testing.T) {
	srv := bootCatalogueServer(t)
	response, err := http.Post(srv.URL+"/api/v1/workflows/validate", "application/json", strings.NewReader(agentExampleDocument))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var verdict struct {
		Valid       bool  `json:"valid"`
		Diagnostics []any `json:"diagnostics"`
	}
	if err := json.NewDecoder(response.Body).Decode(&verdict); err != nil || !verdict.Valid || len(verdict.Diagnostics) > 0 {
		t.Errorf("the example in workflow_create = %d %+v (%v), want a valid workflow", response.StatusCode, verdict, err)
	}
}

func TestAgentAnswersAreCutToWhatTheNextStepNeeds(t *testing.T) {
	items := make([]any, 400)
	for index := range items {
		items[index] = map[string]any{"json": map[string]any{"n": index, "text": strings.Repeat("é", 4000)}, "pairedItem": map[string]any{"itemIndex": index}}
	}
	run, _ := encodeAnswer(map[string]any{"ok": true, "data": map[string]any{
		"$schema": "http://localhost/api/schemas/Execution.json", "id": "exec_1",
		"nodeRuns": []any{
			map[string]any{"nodeId": "1", "output": []any{items}}, map[string]any{"nodeId": "2"}, map[string]any{"nodeId": "3"},
			map[string]any{"nodeId": "4"}, map[string]any{"nodeId": "5"}, map[string]any{"nodeId": "6"}, map[string]any{"nodeId": "7"},
		},
	}})
	cut := agentAnswer("exec get", run)
	for _, want := range []string{"395 more not shown", "2500 more characters not shown", `"nodeId":"7"`} {
		if !strings.Contains(cut, want) {
			t.Errorf("the cut run lacks %q", want)
		}
	}
	for _, gone := range []string{"pairedItem", "$schema"} {
		if strings.Contains(cut, gone) {
			t.Errorf("the cut run still has %q", gone)
		}
	}

	// A document is what the agent saves back, so it comes whole.
	document, _ := encodeAnswer(map[string]any{"ok": true, "data": map[string]any{"latestVersion": map[string]any{"document": map[string]any{"nodes": items}}}})
	if whole := agentAnswer("workflow get", document); !strings.Contains(whole, `"n":399`) || strings.Contains(whole, "not shown") {
		t.Error("workflow get cut the document an agent would save back")
	}
	if saved := agentAnswer("workflow create", document); strings.Contains(saved, `"nodes"`) {
		t.Error("workflow create sent back the document it was given")
	}
	if broken := agentAnswer("exec get", "not json"); broken != "not json" {
		t.Errorf("an answer that is no envelope became %q", broken)
	}
}

func TestAWideRunStillFitsAnAnswer(t *testing.T) {
	runs := make([]any, 60)
	for index := range runs {
		item := map[string]any{"json": map[string]any{"text": strings.Repeat("x", 3000)}}
		runs[index] = map[string]any{"nodeId": "n", "output": []any{[]any{item, item, item, item, item}}}
	}
	text, _ := encodeAnswer(map[string]any{"ok": true, "data": map[string]any{"nodeRuns": runs}})
	if cut := agentAnswer("exec get", text); len(cut) > agentAnswerMax {
		t.Errorf("a run of 60 steps answers with %d bytes, want at most %d", len(cut), agentAnswerMax)
	}

	// Objects can be wide and a loop has as many steps as it has rounds.
	wide := map[string]any{}
	for index := range 12_000 {
		wide["field "+strconv.Itoa(index)] = strings.Repeat("y", 90)
	}
	runs = make([]any, 2000)
	for index := range runs {
		runs[index] = map[string]any{"nodeId": "step " + strconv.Itoa(index), "output": map[string]any{"text": strings.Repeat("z", 200)}}
	}
	runs[0], runs[1998] = map[string]any{"nodeId": "first", "output": wide}, map[string]any{"nodeId": "second to last", "output": wide}
	runs[1999] = map[string]any{"nodeId": "the last one", "error": map[string]any{"message": "refused"}}
	text, _ = encodeAnswer(map[string]any{"ok": true, "data": map[string]any{"id": "exec_1", "nodeRuns": runs}})
	cut := agentAnswer("exec get", text)
	if len(cut) > agentAnswerMax {
		t.Errorf("a wide run answers with %d bytes, want at most %d", len(cut), agentAnswerMax)
	}
	for _, want := range []string{"exec_1", "the last one", "refused", "more steps not shown", "more fields not shown"} {
		if !strings.Contains(cut, want) {
			t.Errorf("the cut run lacks %q", want)
		}
	}
}

func TestNodeSearchFindsNodesByWhatTheyDo(t *testing.T) {
	srv := bootCatalogueServer(t)
	client := &Client{BaseURL: srv.URL}
	page, err := client.Do(t.Context(), http.MethodGet, apiPath("/node-types"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var catalogue []json.RawMessage
	if err := json.Unmarshal(page.Body, &catalogue); err != nil {
		t.Fatal(err)
	}

	for query, want := range map[string]string{
		"schedule":                      "kilasflow.schedule",
		"daily cron":                    "kilasflow.schedule",
		"call an http API":              "kilasflow.httpRequest",
		"run javascript code":           "kilasflow.jsCode",
		"read RSS feeds":                "kilasflow.rssFeedRead",
		"if":                            "kilasflow.if",
		"wait for a person to approve":  "kilasflow.wait",
		"add a row to a Google Sheet":   "kilasflow.googleSheets",
		"send an email over smtp":       "kilasflow.emailSend",
		"n8n-nodes-base.httpRequest":    "kilasflow.httpRequest",
		"kilasflow.googleSheetsTrigger": "kilasflow.googleSheetsTrigger",
	} {
		matches := searchNodes(catalogue, query, "")
		top := make([]string, 0, 3)
		for _, match := range matches[:min(3, len(matches))] {
			top = append(top, match.Type)
		}
		if !slices.Contains(top, want) {
			t.Errorf("%q finds %v first, want %s among them", query, top, want)
		}
	}
	if matches := searchNodes(catalogue, "zzqx", ""); len(matches) != 0 {
		t.Errorf("a word no node has finds %d nodes", len(matches))
	}
	for _, match := range searchNodes(catalogue, "new row or email or message", "triggers") {
		if match.Category != "Triggers" || !match.Trigger {
			t.Errorf("--category triggers finds %s of %s", match.Type, match.Category)
		}
	}
	seen := map[string]bool{}
	for _, match := range searchNodes(catalogue, "imported node postgres", "") {
		if seen[match.Type] || slices.Contains(nodeSearchHidden, match.Type) {
			t.Errorf("%s is listed twice, or is not for a person to add", match.Type)
		}
		seen[match.Type] = true
	}
}

func TestTheParameterExamplesAreStoredShapes(t *testing.T) {
	registry := node.NewRegistry()
	if err := shippedcatalogue.Register(registry); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(registry.List())
	if err != nil {
		t.Fatal(err)
	}
	var definitions []map[string]any
	if err := json.Unmarshal(encoded, &definitions); err != nil {
		t.Fatal(err)
	}

	seen := map[string]int{}
	var check func(where string, parameters []any)
	check = func(where string, parameters []any) {
		for _, entry := range parameters {
			parameter := entry.(map[string]any)
			kind, example := text(parameter["kind"]), parameter["example"]
			where := where + " " + text(parameter["key"])
			for _, dropped := range []string{"label", "icon", "displayOptions", "typeOptions", "loadOptions"} {
				if _, has := parameter[dropped]; has {
					t.Errorf("%s still carries %s", where, dropped)
				}
			}
			if nested, ok := parameter["fields"].([]any); ok {
				check(where, nested)
			}
			if groups, ok := parameter["groups"].(map[string]any); ok {
				for name, group := range groups {
					check(where+" "+name, group.([]any))
				}
			}
			if example == nil {
				continue
			}
			seen[kind]++
			switch kind {
			case "conditions":
				filter, err := conditions.Parse(example.(map[string]any))
				if err != nil || len(filter.Conditions) != 1 || !conditions.Supported(filter.Conditions[0].Operator) {
					t.Errorf("%s: the example does not parse as conditions: %v", where, err)
				}
			case "resourceLocator":
				if locator, ok := property.ReadLocator(example); !ok || locator.Mode == "" || locator.Value == "" {
					t.Errorf("%s: %v is no locator", where, example)
				}
			case "resourceMapper":
				if _, ok := property.ReadMapping(example); !ok {
					t.Errorf("%s: %v is no mapping", where, example)
				}
			case "fixedCollection":
				for name := range example.(map[string]any) {
					if _, declared := parameter["groups"].(map[string]any)[name]; !declared {
						t.Errorf("%s: the example fills the group %q, which it does not have", where, name)
					}
				}
			}
		}
	}
	for _, definition := range definitions {
		slim := agentNode(definition)
		check(text(definition["type"]), slim["parameters"].([]any))
		if length := encodedLength(slim); length > 24_000 {
			t.Errorf("%s takes %d bytes, want at most 24,000", definition["type"], length)
		}
	}
	for _, kind := range []string{"conditions", "assignmentCollection", "keyValue", "resourceLocator", "resourceMapper", "fixedCollection", "multiOptions"} {
		if seen[kind] == 0 {
			t.Errorf("no node shows an example of %s", kind)
		}
	}
}

func TestAgentWordsNameTheToolsOfTheSet(t *testing.T) {
	got := agentWords("failed; read it with `kilasflow exec get exec_1`; run `kilasflow auth login` first, or `kilasflow workflow run-draft wf_1 --file x`")
	want := "failed; read it with exec_get; run `kilasflow auth login` first, or workflow_run_draft"
	if got != want {
		t.Errorf("agentWords = %q, want %q", got, want)
	}
}

// Every failure a tool of the set can answer with says what to do next in terms
// of the set. A tool it names and does not offer is a call that is refused.
func TestTheAdviceToAgentsNamesTheirTools(t *testing.T) {
	offered := map[string]bool{}
	for _, tool := range mcpAgentTools {
		offered[mcpToolName(tool.path)] = true
	}
	every := map[string]bool{}
	for _, verb := range registry() {
		every[mcpToolName(verb.Path)] = true
	}
	check := func(where, message string) {
		for _, word := range regexp.MustCompile(`[a-z_]+`).FindAllString(message, -1) {
			if strings.Contains(word, "_") && every[word] && !offered[word] {
				t.Errorf("%s names %s, which agents don't have: %s", where, word, message)
			}
		}
		if strings.Contains(message, "'s the ") {
			t.Errorf("%s reads badly: %s", where, message)
		}
	}

	for _, tool := range mcpAgentTools {
		verb, found := lookupVerb(registry(), tool.path)
		if !found {
			t.Fatalf("no verb %q", tool.path)
		}
		for code := range nextActions {
			check(tool.path+" "+code, mcpFailureMessage(&ExitError{ErrCode: code, Message: "it failed"}, verb, true))
		}
	}

	describe, _ := lookupVerb(registry(), "node describe")
	unknown := &ExitError{ErrCode: "not_found", Message: "no node type", Next: "run `kilasflow node list` for the catalogue"}
	if got := mcpFailureMessage(unknown, describe, true); !strings.Contains(got, "node_search") {
		t.Errorf("an unknown node type is answered with %q, want node_search named", got)
	}
}

func TestAKeysPowersAreSaidInWords(t *testing.T) {
	for _, scopes := range [][]any{{"workflow:read"}, {"workflow:write", "workflow:run"}} {
		powers := strings.Join(agentPowers(map[string]any{"scopes": scopes}), "; ")
		if !strings.Contains(powers, "NOT switch a workflow on") || strings.Contains(powers, "run workflows") != (len(scopes) == 2) {
			t.Errorf("%v may %s", scopes, powers)
		}
	}
	if powers := strings.Join(agentPowers(map[string]any{"scopes": []any{"workflow:write", "workflow:activate"}}), "; "); !strings.Contains(powers, "switch on and off the workflows made with this key") {
		t.Errorf("a key that may activate is told %s", powers)
	}
}

// The rows a Data table step read are in the trace once, and not on the step
// itself: its output there is their ids.
func TestTheRowsOfADataTableStepAreShown(t *testing.T) {
	row := func(from string) string {
		return `{"json":{"id":1,"who":"Ada"},"pairedItem":{"sourceNodeId":"start","from":[{"nodeId":"` + from + `"}]}}`
	}
	step := func(node, output, input string) string {
		return `{"nodeId":"` + node + `","status":"succeeded","input":{"main":[` + input + `]},"output":` + output + `}`
	}
	summary := `{"datastore":{"ids":[1],"rows":1}}`
	run := func(output string, steps ...string) string {
		return `{"ok":true,"data":{"id":"exec_1","output":` + output + `,"nodeRuns":[` + strings.Join(steps, ",") + `]}}`
	}

	// Another step follows, which leaves the fields out.
	got := agentAnswer("exec get", run(`{"shape":[[{"json":{"n":1}}]]}`,
		step("start", `[[{"json":{"asked":true}}]]`, ""),
		step("table", summary, `{"json":{"asked":true},"pairedItem":{"from":[{"nodeId":"start"}]}}`),
		step("shape", `[[{"json":{"n":1}}]]`, row("table"))))
	if strings.Count(got, `"who":"Ada"`) != 1 {
		t.Errorf("the rows are shown %d times, want once: %s", strings.Count(got, `"who":"Ada"`), got)
	}
	if strings.Count(got, `"asked":true`) != 1 || strings.Count(got, `"n":1`) != 1 {
		t.Errorf("another step's data is repeated: %s", got)
	}

	// It is the last step.
	got = agentAnswer("run", run(`{"table":[[`+row("start")+`]],"other":[[{"json":{"n":1}}]]}`,
		step("other", `[[{"json":{"n":1}}]]`, ""), step("table", summary, "")))
	if strings.Count(got, `"who":"Ada"`) != 1 || strings.Count(got, `"n":1`) != 1 {
		t.Errorf("want the rows of the last step once, and nothing twice: %s", got)
	}
}

func TestOnlyAPageThatExistsIsLinked(t *testing.T) {
	context := func(path, primary, subject string, overMCP bool) *Context {
		return &Context{Env: Env{overMCP: overMCP, editor: "https://flow.example.test"}, Verb: Verb{Path: path}, Primary: primary, subject: subject}
	}
	for _, test := range []struct {
		context *Context
		want    string
	}{
		{context("workflow create", "wf_1", "", true), "https://flow.example.test/app/workflows/wf_1"},
		{context("workflow update", "wfv_1", "wf_1", true), "https://flow.example.test/app/workflows/wf_1"},
		{context("run", "exec_1", "wf_1", true), "https://flow.example.test/executions/exec_1"},
		{context("credential list", "", "", true), "https://flow.example.test/credentials"},
		{context("workflow list", "wf_1\nwf_2", "", true), ""},
		{context("node search", "kilasflow.set", "set fields", true), ""},
		{context("workflow create", "wf_1", "", false), ""},
	} {
		if got := editorLink(test.context); got != test.want {
			t.Errorf("%s links %q, want %q", test.context.Verb.Path, got, test.want)
		}
	}
}

func TestARunWithTooMuchDataIsShownWithoutIt(t *testing.T) {
	var asked []string
	api := roundTripper(func(request *http.Request) (*http.Response, error) {
		asked = append(asked, request.URL.RequestURI())
		body := `{"id":"exec_1","status":"failed","nodeRuns":[{"nodeId":"post","status":"failed","error":{"message":"refused"}}]}`
		if request.URL.Query().Get("data") != "false" {
			body = `{"id":"exec_1","output":"` + strings.Repeat("x", agentReadMax) + `"}`
		}

		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server, err := NewAgentMCPServer(AgentMCP{Transport: api, Context: t.Context(), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := server.Answer([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"exec_get","arguments":{"execution_id":"exec_1"}}}`))
	for _, want := range []string{"refused", "too much to read here"} {
		if !strings.Contains(string(answer), want) {
			t.Errorf("the answer lacks %q: %s", want, answer)
		}
	}
	if len(asked) != 2 {
		t.Errorf("asked %q, want the run and then the run without its data", asked)
	}
}

func TestAToolsAnswerIsWhole(t *testing.T) {
	answer := func(items int) string {
		list := make([]any, items)
		for index := range list {
			list[index] = map[string]any{"order": index, "note": strings.Repeat("n", 40)}
		}
		text, _ := encodeAnswer(map[string]any{"ok": true, "data": map[string]any{
			"status": "succeeded", "executionId": "exec_1", "result": map[string]any{"orders": list, "text": strings.Repeat("t", 5000)},
		}})

		return text
	}
	if whole := agentAnswer("tool call", answer(50)); strings.Contains(whole, "not shown") || !strings.Contains(whole, `"order":49`) {
		t.Errorf("an answer of 50 rows is cut: %s", whole)
	}
	cut := agentAnswer("tool call", answer(20_000))
	if len(cut) > agentAnswerMax || !strings.Contains(cut, "… 19900 more not shown") || !strings.Contains(cut, "… 3500 more characters not shown") {
		t.Errorf("an answer of 20,000 rows takes %d bytes, want at most %d, and it said how much is left out", len(cut), agentAnswerMax)
	}
}

func TestAnAnswerNestedTooDeepToCutIsLeftOut(t *testing.T) {
	var nested any = strings.Repeat("v", 50)
	for range 4 {
		level := map[string]any{}
		for index := range 14 {
			level[strconv.Itoa(index)] = nested
		}
		nested = level
	}
	answer, _ := encodeAnswer(map[string]any{"ok": true, "data": map[string]any{"status": "succeeded", "executionId": "exec_1", "result": nested}})
	cut := agentAnswer("tool call", answer)
	if len(cut) > agentAnswerMax || !strings.Contains(cut, "not shown") || !strings.Contains(cut, `"executionId":"exec_1"`) {
		t.Errorf("the answer takes %d bytes, want at most %d, with the run it came from", len(cut), agentAnswerMax)
	}
}

// An answer that is still too long is cut again, and what it says is missing is
// missing from the whole.
func TestAnAnswerCutTwiceCountsFromTheWhole(t *testing.T) {
	fields, steps := map[string]any{}, make([]any, 100)
	for index := range 250 {
		fields[fmt.Sprintf("f%03d", index)] = 1
	}
	fields["書"] = 1
	for index := range steps {
		steps[index] = map[string]any{"nodeId": index}
	}
	var value any = map[string]any{"list": slices.Repeat([]any{1}, 1000), "text": strings.Repeat("é", 5000), "fields": fields, "nodeRuns": steps}
	value = cutRunData(value, runCut{items: 100, text: 1500, fields: 200, steps: 40})
	value = cutRunData(value, runCut{items: 5, text: 200, fields: 40, steps: 10})
	said, err := encodeAnswer(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"… 995 more not shown"`, "é… 4800 more characters not shown", `"…":"… 211 more fields not shown"`, `"… 90 more steps not shown"`} {
		if strings.Count(said, want) != 1 {
			t.Errorf("the answer does not say %q once: %s", want, said)
		}
	}
}

func TestAnAgentsCallEndsInTime(t *testing.T) {
	api := roundTripper(func(request *http.Request) (*http.Response, error) {
		if _, bounded := request.Context().Deadline(); !bounded {
			t.Error("a call has no deadline")
		}

		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`[]`)), Request: request}, nil
	})
	server, err := NewAgentMCPServer(AgentMCP{Transport: api, Context: t.Context(), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	server.Answer([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"workflow_list","arguments":{}}}`))
}

type roundTripper func(*http.Request) (*http.Response, error)

func (call roundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return call(request)
}

// What the editor works out for a person, the description tells an agent: which
// ports are not fixed, which operations belong to which resource, the ways a
// resource is named, and the credential types beyond the listed ones.
func TestTheNodeDescriptionSaysWhatTheEditorWorksOut(t *testing.T) {
	described := func(t *testing.T, nodeType string) (map[string]any, map[string]map[string]any) {
		t.Helper()
		srv := bootCatalogueServer(t)
		code, _, stdout, stderr := runCLI(t, Env{Args: []string{"node", "describe", nodeType, "--json", "--url", srv.URL}, Getenv: homeEnv(t.TempDir(), nil)})
		if code != ExitOK {
			t.Fatalf("describe %s: exit %d (%s)", nodeType, code, stderr)
		}
		var answer struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(agentAnswer("node describe", stdout)), &answer); err != nil {
			t.Fatal(err)
		}
		parameters := map[string]map[string]any{}
		list, _ := answer.Data["parameters"].([]any)
		for _, entry := range list {
			parameter, _ := entry.(map[string]any)
			parameters[text(parameter["key"])] = parameter
		}

		return answer.Data, parameters
	}

	table, parameters := described(t, "kilasflow.datastore")
	if !strings.Contains(text(table["ports"]), "workflow_validate") {
		t.Errorf("a Data table's ports depend on its operation, and its description says %q", table["ports"])
	}
	options, _ := parameters["operation"]["options"].([]any)
	if len(options) != 2 {
		t.Fatalf("the operations = %v, want those of a row and those of a table", options)
	}
	for index, want := range []struct{ resource, operation string }{{"row", "upsert"}, {"table", "rename"}} {
		group, _ := options[index].(map[string]any)
		rule, _ := encodeAnswer(group["visibleWhen"])
		values, _ := group["values"].([]any)
		if !strings.Contains(rule, `"`+want.resource+`"`) || !slices.Contains(values, any(want.operation)) {
			t.Errorf("group %d = %v, want %s under resource %s", index, group, want.operation, want.resource)
		}
	}
	if modes, _ := parameters["dataTableId"]["modes"].([]any); !slices.Contains(modes, any("name")) {
		t.Errorf("the modes of a table = %v, want them named", modes)
	}

	request, _ := described(t, "kilasflow.httpRequest")
	if other, _ := request["otherCredentials"].(map[string]any); other["parameter"] != "nodeCredentialType" {
		t.Errorf("otherCredentials = %v, want the parameter that names any type", request["otherCredentials"])
	}
	if _, computed := request["ports"]; computed {
		t.Error("an HTTP Request's ports are fixed, and its description says they are not")
	}

	query, parameters := described(t, "kilasflow.mysql")
	if operations, _ := parameters["where"]["operations"].([]any); !slices.Contains(operations, any("like")) || slices.Contains(operations, any("startsWith")) {
		t.Errorf("the comparisons of a WHERE = %v, want its own", operations)
	}
	if _, all := query["conditionOperations"]; all {
		t.Error("a SQL node lists comparisons it refuses")
	}
	if filter, _ := described(t, "kilasflow.filter"); filter["conditionOperations"] == nil {
		t.Error("a Filter does not list its comparisons")
	}
}
