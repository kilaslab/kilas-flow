package templates

import (
	"encoding/json"
	"strconv"
	"testing"
)

// authored builds a KilasFlow-written fixture: a Manual Trigger feeding the
// given node types in a chain. No third-party workflow is needed to hold the
// instrument itself to account.
func authored(t *testing.T, template int, types ...string) fixture {
	t.Helper()
	nodes := []map[string]any{{
		"id": "trigger", "name": "Start", "type": "n8n-nodes-base.manualTrigger",
		"typeVersion": 1, "position": []float64{0, 0}, "parameters": map[string]any{},
	}}
	connections := map[string]any{}
	previous := "Start"
	for index, nodeType := range types {
		name := "Step " + string(rune('A'+index))
		nodes = append(nodes, map[string]any{
			"id": name, "name": name, "type": nodeType, "typeVersion": 1,
			"position":   []float64{float64(200 * (index + 1)), 0},
			"parameters": map[string]any{"resource": "thing", "operation": "get"},
		})
		connections[previous] = map[string]any{"main": [][]map[string]any{{{"node": name, "type": "main", "index": 0}}}}
		previous = name
	}
	payload, err := json.Marshal(map[string]any{"template": template, "nodes": nodes, "connections": connections})
	if err != nil {
		t.Fatal(err)
	}
	var current fixture
	if err := json.Unmarshal(payload, &current); err != nil {
		t.Fatal(err)
	}
	current.payload = payload
	return current
}

func TestMeasureSortsTemplatesAndRanksBlockers(t *testing.T) {
	fixtures := []fixture{
		authored(t, 1, "n8n-nodes-base.noOp"),
		authored(t, 2, "example.unknownA"),
		authored(t, 3, "example.unknownA", "example.unknownB"),
		authored(t, 4, "example.unknownB", "example.unknownC"),
	}
	measured := measure(fixtures, shippedCatalog(t))

	if measured.Total != 4 || measured.Imported != 4 || measured.Clean != 1 {
		t.Fatalf("tiers = total %d imported %d clean %d, want 4 4 1", measured.Total, measured.Imported, measured.Clean)
	}
	if !measured.Templates[0].Clean || measured.Templates[1].Clean {
		t.Fatalf("template scores = %+v", measured.Templates)
	}
	if got := measured.Templates[2].Blockers; len(got) != 2 || got[0] != "example.unknownA" || got[1] != "example.unknownB" {
		t.Fatalf("template 3 blockers = %v", got)
	}

	byType := map[string]blocker{}
	for _, entry := range measured.Blockers {
		byType[entry.Type] = entry
	}
	if entry := byType["example.unknownA"]; entry.Templates != 2 || entry.Only != 1 || entry.Instances != 2 {
		t.Fatalf("unknownA = %+v", entry)
	}
	if entry := byType["example.unknownA"]; entry.Operations["resource=thing operation=get"] != 2 || entry.ParameterKeys["operation"] != 2 || entry.Versions["1"] != 2 {
		t.Fatalf("unknownA shape = %+v", entry)
	}

	// A alone unlocks template 2; then B unlocks 3; then C unlocks 4.
	want := []greedyStep{{"example.unknownA", 1, 2}, {"example.unknownB", 1, 3}, {"example.unknownC", 1, 4}}
	if len(measured.Greedy) != len(want) {
		t.Fatalf("greedy = %+v, want %+v", measured.Greedy, want)
	}
	for index := range want {
		if measured.Greedy[index] != want[index] {
			t.Fatalf("greedy[%d] = %+v, want %+v", index, measured.Greedy[index], want[index])
		}
	}
	if markdown := renderMarkdown(measured); len(markdown) == 0 {
		t.Fatal("empty report")
	}
}

func TestManifestParses(t *testing.T) {
	pins := loadManifest(t)
	seen := map[int]bool{}
	for _, pin := range pins.Templates {
		if seen[pin.Template] || len(pin.SHA256) != 64 {
			t.Fatalf("bad pin %+v", pin)
		}
		seen[pin.Template] = true
	}
}

// A template n8n.io serves in a shape the importer refuses must be scored as
// refused, with the importer's reason, and must not stop the measurement of
// the others. Template 6976 carried a node whose credentials were a string.
func TestMalformedTemplateIsScoredNotFatal(t *testing.T) {
	malformed := []byte(`{"template": 7, "nodes": [
		{"name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": "1", "parameters": {}, "position": [0, 0]},
		{"name": "Fetch", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2, "credentials": "oops", "parameters": {"url": "https://example.com"}, "position": [200, 0]}
	], "connections": {}}`)
	var current fixture
	_ = json.Unmarshal(malformed, &current)
	current.payload = malformed
	if len(current.Nodes) != 2 || current.Nodes[0].TypeVersion != "1" || current.Nodes[1].TypeVersion != "4.2" {
		t.Fatalf("loose decode = %+v", current.Nodes)
	}

	measured := measure([]fixture{authored(t, 1, "n8n-nodes-base.noOp"), current}, shippedCatalog(t))
	if measured.Total != 2 || measured.Imported != 1 || measured.Clean != 1 {
		t.Fatalf("tiers = total %d imported %d clean %d, want 2 1 1", measured.Total, measured.Imported, measured.Clean)
	}
	refused := measured.Templates[1]
	if refused.Imported || refused.Clean || refused.Refusal == "" {
		t.Fatalf("malformed template score = %+v", refused)
	}
}

func TestNonObjectNodeDecodesEmpty(t *testing.T) {
	var current fixture
	if err := json.Unmarshal([]byte(`{"nodes": [42, {"name": "A", "type": "x.y", "typeVersion": 2}]}`), &current); err != nil {
		t.Fatalf("decode error = %v", err)
	}
	if len(current.Nodes) != 2 || current.Nodes[0].Name != "" || current.Nodes[1].TypeVersion != "2" {
		t.Fatalf("nodes = %+v", current.Nodes)
	}
}

// credentialed builds a fixture whose one step is a Telegram node that
// referenced the given n8n credential types, plus any extra steps after it.
func credentialed(t *testing.T, template int, credentialTypes []string, after ...string) fixture {
	t.Helper()
	references := map[string]any{}
	for _, credentialType := range credentialTypes {
		references[credentialType] = map[string]any{"id": "1", "name": "author's account"}
	}
	nodes := []map[string]any{
		{"id": "trigger", "name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": []float64{0, 0}, "parameters": map[string]any{}},
		{"id": "send", "name": "Send", "type": "n8n-nodes-base.telegram", "typeVersion": 1.2, "position": []float64{200, 0},
			"parameters": map[string]any{"chatId": "1", "text": "hi"}, "credentials": references},
	}
	connections := map[string]any{"Start": map[string]any{"main": [][]map[string]any{{{"node": "Send", "type": "main", "index": 0}}}}}
	previous := "Send"
	for index, nodeType := range after {
		name := "After " + string(rune('A'+index))
		nodes = append(nodes, map[string]any{"id": name, "name": name, "type": nodeType, "typeVersion": 1, "position": []float64{float64(400 + 200*index), 0}, "parameters": map[string]any{}})
		connections[previous] = map[string]any{"main": [][]map[string]any{{{"node": name, "type": "main", "index": 0}}}}
		previous = name
	}
	payload, err := json.Marshal(map[string]any{"template": template, "nodes": nodes, "connections": connections})
	if err != nil {
		t.Fatal(err)
	}
	var current fixture
	if err := json.Unmarshal(payload, &current); err != nil {
		t.Fatal(err)
	}
	current.Template = template
	current.payload = payload
	return current
}

func TestCredentialToAttachIsReadyNotAGap(t *testing.T) {
	measured := measure([]fixture{
		credentialed(t, 1, []string{"telegramApi"}),
		authored(t, 2, "n8n-nodes-base.noOp"),
	}, shippedCatalog(t))

	if measured.Ready != 2 || measured.Clean != 1 {
		t.Fatalf("ready %d clean %d, want 2 1", measured.Ready, measured.Clean)
	}
	credential := measured.Templates[0]
	if !credential.Ready || credential.Clean || len(credential.Blockers) != 0 {
		t.Fatalf("credentialed template = %+v, want ready, not clean, no blockers", credential)
	}
	if len(credential.Attach) != 1 || credential.Attach[0] != "telegramApi" {
		t.Fatalf("attach = %v, want [telegramApi]", credential.Attach)
	}
	if len(measured.Blockers) != 0 || len(measured.Greedy) != 0 {
		t.Fatalf("an attachable credential is not a gap: blockers %+v greedy %+v", measured.Blockers, measured.Greedy)
	}
	if noCredential := measured.Templates[1]; !noCredential.Ready || !noCredential.Clean || len(noCredential.Attach) != 0 {
		t.Fatalf("credential-free template = %+v", noCredential)
	}
}

func TestCredentialTheNodeCannotTakeIsAGap(t *testing.T) {
	measured := measure([]fixture{
		// openAiApi exists here, but the Telegram node does not take it.
		credentialed(t, 1, []string{"openAiApi"}),
		// No credential type of this name exists here at all.
		credentialed(t, 2, []string{"exampleNoSuchApi"}),
		// One attachable and one not: the template is still blocked, and
		// only the one it cannot take is named.
		credentialed(t, 3, []string{"exampleNoSuchApi", "telegramApi"}),
	}, shippedCatalog(t))

	if measured.Ready != 0 {
		t.Fatalf("ready = %d, want 0: %+v", measured.Ready, measured.Templates)
	}
	if len(measured.Blockers) != 1 || measured.Blockers[0].Type != "n8n-nodes-base.telegram" {
		t.Fatalf("blockers = %+v", measured.Blockers)
	}
	reasons := measured.Blockers[0].Reasons
	if reasons["credential openAiApi"] != 1 || reasons["credential exampleNoSuchApi"] != 2 || len(reasons) != 2 {
		t.Fatalf("reasons = %v", reasons)
	}
	for _, score := range measured.Templates {
		if len(score.Attach) != 0 {
			t.Fatalf("a blocked template lists nothing to attach: %+v", score)
		}
	}
}

func TestReasonsNameTheGapAndGreedyCountsReady(t *testing.T) {
	measured := measure([]fixture{
		// Ready only once the unknown node is covered: the credential on
		// the Telegram node does not hold it back.
		credentialed(t, 1, []string{"telegramApi"}, "example.unknownA"),
		authored(t, 2, "example.unknownA"),
	}, shippedCatalog(t))

	if measured.Ready != 0 || len(measured.Blockers) != 1 {
		t.Fatalf("ready %d blockers %+v", measured.Ready, measured.Blockers)
	}
	if got := measured.Blockers[0].Reasons; got["node type"] != 2 || len(got) != 1 {
		t.Fatalf("reasons = %v, want node type 2", got)
	}
	want := greedyStep{Type: "example.unknownA", Unlocks: 2, Ready: 2}
	if len(measured.Greedy) != 1 || measured.Greedy[0] != want {
		t.Fatalf("greedy = %+v, want [%+v]", measured.Greedy, want)
	}
}

func TestRegressionsHoldReadyAndClean(t *testing.T) {
	committed := coverage{Templates: []templateScore{
		{Template: 1, Imported: true, Ready: true, Clean: true},
		{Template: 2, Imported: true, Ready: true, Attach: []string{"telegramApi"}},
		{Template: 3, Imported: true, Ready: true},
		{Template: 4, Imported: true, Blockers: []string{"example.unknownA"}},
		{Template: 5, Imported: true, Ready: true, Clean: true},
	}}
	measured := coverage{Templates: []templateScore{
		// Clean before, now asks for a credential: a regression.
		{Template: 1, Imported: true, Ready: true, Attach: []string{"openAiApi"}},
		// Ready before and after: fine.
		{Template: 2, Imported: true, Ready: true, Attach: []string{"telegramApi"}},
		// Ready before, refused now: a regression that says why.
		{Template: 3, Refusal: "not JSON"},
		// Blocked before, ready now: a gain.
		{Template: 4, Imported: true, Ready: true},
		// Template 5 drifted upstream and was not measured: neither.
		// Template 6 is new to the ranking and ready: a gain.
		{Template: 6, Imported: true, Ready: true, Clean: true},
	}}
	regressed, gained := regressions(committed, measured)
	if len(regressed) != 2 ||
		regressed[0] != "template 1 needed no credential and now asks for openAiApi" ||
		regressed[1] != "template 3 is now blocked by an import refusal: not JSON" {
		t.Fatalf("regressed = %q", regressed)
	}
	if len(gained) != 2 || gained[0] != "4" || gained[1] != "6" {
		t.Fatalf("gained = %q", gained)
	}
}

// modelTemplate is Start → AI Agent ← one chat model that used credential.
func modelTemplate(t *testing.T, template int, modelType, credentialType string) fixture {
	t.Helper()
	payload := []byte(`{"template": ` + strconv.Itoa(template) + `, "nodes": [
    {"id": "m", "name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
    {"id": "a", "name": "AI Agent", "type": "@n8n/n8n-nodes-langchain.agent", "typeVersion": 1.7, "position": [200, 0],
     "parameters": {"promptType": "define", "text": "Say hello."}},
    {"id": "c", "name": "Model", "type": "` + modelType + `", "typeVersion": 1, "position": [200, 200],
     "parameters": {"options": {}}, "credentials": {"` + credentialType + `": {"id": "1", "name": "author's key"}}}
  ], "connections": {
    "Start": {"main": [[{"node": "AI Agent", "type": "main", "index": 0}]]},
    "Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]}
  }}`)
	var current fixture
	if err := json.Unmarshal(payload, &current); err != nil {
		t.Fatal(err)
	}
	current.Template = template
	current.payload = payload
	return current
}

// A Gemini, Mistral, Groq or DeepSeek key lands on the OpenAI-compatible chat
// model as a bearer token, so the template only asks for a credential to be
// attached. Before the importer named that equivalent, every one of them
// counted as blocked on a credential type KilasFlow does not have.
func TestAnEquivalentCredentialIsReady(t *testing.T) {
	measured := measure([]fixture{
		modelTemplate(t, 1, "@n8n/n8n-nodes-langchain.lmChatGoogleGemini", "googlePalmApi"),
		modelTemplate(t, 2, "@n8n/n8n-nodes-langchain.lmChatMistralCloud", "mistralCloudApi"),
		modelTemplate(t, 3, "@n8n/n8n-nodes-langchain.lmChatGroq", "groqApi"),
		modelTemplate(t, 4, "@n8n/n8n-nodes-langchain.lmChatDeepSeek", "deepSeekApi"),
		// The OpenAI chat model takes openAiApi under its own name; a
		// Gemini key there is still a gap, because nothing says it works.
		modelTemplate(t, 5, "@n8n/n8n-nodes-langchain.lmChatOpenAi", "googlePalmApi"),
	}, shippedCatalog(t))
	for _, score := range measured.Templates[:4] {
		if !score.Ready || len(score.Blockers) != 0 || len(score.Attach) != 1 {
			t.Errorf("template %d = %+v, want ready with one credential to attach", score.Template, score)
		}
	}
	if gap := measured.Templates[4]; gap.Ready || len(gap.Blockers) != 1 || gap.Blockers[0] != "@n8n/n8n-nodes-langchain.lmChatOpenAi" {
		t.Errorf("a credential the landing node has no equivalent for: %+v, want blocked on the OpenAI chat model alone", gap)
	}
	if measured.Ready != 4 {
		t.Errorf("ready = %d, want 4", measured.Ready)
	}
}

// httpCredentialed builds a fixture whose one step is an HTTP Request with the
// given parameters that listed the given n8n credential types.
func httpCredentialed(t *testing.T, template int, parameters map[string]any, credentialTypes ...string) fixture {
	t.Helper()
	references := map[string]any{}
	for _, credentialType := range credentialTypes {
		references[credentialType] = map[string]any{"id": "1", "name": "author's account"}
	}
	nodes := []map[string]any{
		{"id": "trigger", "name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": []float64{0, 0}, "parameters": map[string]any{}},
		{"id": "call", "name": "Call", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4.2, "position": []float64{200, 0},
			"parameters": parameters, "credentials": references},
	}
	connections := map[string]any{"Start": map[string]any{"main": [][]map[string]any{{{"node": "Call", "type": "main", "index": 0}}}}}
	payload, err := json.Marshal(map[string]any{"template": template, "nodes": nodes, "connections": connections})
	if err != nil {
		t.Fatal(err)
	}
	var current fixture
	if err := json.Unmarshal(payload, &current); err != nil {
		t.Fatal(err)
	}
	current.Template = template
	current.payload = payload
	return current
}

// n8n keeps a credential from an earlier authentication setting on an HTTP
// Request and never reads it, so the score does not hold a template back on
// it; a credential the node does use and cannot take still blocks.
func TestUnusedCredentialIsNotAGap(t *testing.T) {
	predefined := func(named string) map[string]any {
		return map[string]any{"url": "https://api.openai.com/v1/models", "authentication": "predefinedCredentialType", "nodeCredentialType": named}
	}
	measured := measure([]fixture{
		// Uses openAiApi; the stale type KilasFlow has no definition for.
		httpCredentialed(t, 1, predefined("openAiApi"), "openAiApi", "exampleNoSuchApi"),
		// Uses the type KilasFlow has no definition for; the stale one is
		// attachable and is not what holds it back.
		httpCredentialed(t, 2, predefined("exampleNoSuchApi"), "exampleNoSuchApi", "httpHeaderAuth"),
		// Sends no credential: every listed one is stale.
		httpCredentialed(t, 3, map[string]any{"url": "https://example.com", "authentication": "none"}, "exampleNoSuchApi"),
		// The mode is an expression, so every listed type may be read.
		httpCredentialed(t, 4, map[string]any{"url": "https://example.com", "authentication": "={{ $json.mode }}"}, "openAiApi", "exampleNoSuchApi"),
		// Lists only a stale type: the one its setting names is still read,
		// and it is attachable, so it is what the template asks for.
		httpCredentialed(t, 5, predefined("openAiApi"), "exampleNoSuchApi"),
		// Lists only a stale type that is attachable, and names one
		// KilasFlow has no definition for: that one holds it back.
		httpCredentialed(t, 6, predefined("exampleNoSuchApi"), "httpHeaderAuth"),
	}, shippedCatalog(t))

	ready := map[int]templateScore{}
	for _, score := range measured.Templates {
		ready[score.Template] = score
	}
	if score := ready[1]; !score.Ready || len(score.Attach) != 1 || score.Attach[0] != "openAiApi" {
		t.Errorf("template 1 = %+v, want ready, attach [openAiApi]", score)
	}
	if score := ready[2]; score.Ready {
		t.Errorf("template 2 = %+v, want blocked on the credential it uses", score)
	}
	if score := ready[3]; !score.Ready || !score.Clean || len(score.Attach) != 0 {
		t.Errorf("template 3 = %+v, want ready and clean, nothing to attach", score)
	}
	if score := ready[4]; score.Ready {
		t.Errorf("template 4 = %+v, want blocked: an expression-chosen mode keeps every type", score)
	}
	if score := ready[5]; !score.Ready || len(score.Attach) != 1 || score.Attach[0] != "openAiApi" {
		t.Errorf("template 5 = %+v, want ready, attach [openAiApi]: the type its setting names", score)
	}
	if score := ready[6]; score.Ready {
		t.Errorf("template 6 = %+v, want blocked on the credential it uses", score)
	}
	if len(measured.Blockers) != 1 || measured.Blockers[0].Type != "n8n-nodes-base.httpRequest" {
		t.Fatalf("blockers = %+v", measured.Blockers)
	}
	// Templates 2 and 6 name the type they use, listed or not; template 4
	// names every listed type the node cannot take. (Each also has the HTTP
	// Request's own blocker for its mode or type.)
	reasons := measured.Blockers[0].Reasons
	if reasons["credential exampleNoSuchApi"] != 2 || reasons["credential exampleNoSuchApi, openAiApi"] != 1 {
		t.Fatalf("reasons = %v", reasons)
	}
}
