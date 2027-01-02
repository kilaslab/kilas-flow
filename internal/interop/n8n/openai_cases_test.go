package n8n_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	n8nOpenAI = "@n8n/n8n-nodes-langchain.openAi"
	n8nGemini = "@n8n/n8n-nodes-langchain.googleGemini"
)

func chosenModel(name string) string {
	return `"modelId":{"__rl":true,"mode":"list","value":"` + name + `"}`
}

func rowsOf(rows ...any) map[string]any { return map[string]any{"messageValues": rows} }

func rowOf(role, content string) map[string]any {
	row := map[string]any{"content": content}
	if role != "" {
		row["role"] = role
	}
	return row
}

// namedFields are the settings that a report names, with how much they matter.
func namedFields(result n8n.ImportResult) []string {
	named := []string{}
	for _, issue := range result.Unsupported {
		named = append(named, string(issue.Severity)+" "+issue.Field)
	}
	slices.Sort(named)
	return named
}

// The message of version 2 of n8n's OpenAI node, which a new node is, arrives
// as a message here, with what the model is asked and where its answer is read.
func TestAMessageOfTheOpenAINodesVersion2Imports(t *testing.T) {
	t.Parallel()
	const hello = chosenForMessage + `,"responses":{"values":[{"content":"Halo"}]}`
	for name, test := range map[string]struct {
		parameters string
		want       map[string]any
		report     []string
	}{
		"as the editor leaves it": {`{` + hello + `,"builtInTools":{},"options":{}}`,
			map[string]any{"messages": rowsOf(rowOf("", "Halo")), "answerAs": "output", "resource": "text", "operation": "message"}, nil},
		"the whole response": {`{` + hello + `,"simplify":false}`, map[string]any{"answerAs": "output"}, nil},
		"roles and an expression": {`{` + chosenForMessage + `,"responses":{"values":[{"type":"text","role":"system","content":"Singkat"},{"role":"assistant","content":"Hai"},{"content":"={{ $json.chat }}"}]}}`,
			map[string]any{"messages": rowsOf(rowOf("system", "Singkat"), rowOf("assistant", "Hai"), map[string]any{"content": expressionMarker("{{ $json.chat }}")})}, nil},
		"instructions come first": {`{` + hello + `,"options":{"instructions":"=Hari ini {{ $today }}"}}`,
			map[string]any{"messages": rowsOf(map[string]any{"role": "system", "content": expressionMarker("Hari ini {{ $today }}")}, rowOf("", "Halo"))}, nil},
		"options": {`{` + hello + `,"options":{"maxTokens":900,"temperature":0.2,"topP":0.8,"maxToolsIterations":4,"reasoning":{"reasoningOptions":{"effort":"low","summary":"auto"}},"store":true,"truncation":false,"serviceTier":"auto"}}`,
			map[string]any{"options": map[string]any{"maxTokens": 900.0, "temperature": 0.2, "topP": 0.8, "maxToolsIterations": 4.0, "reasoningEffort": "low"}}, nil},
		"a JSON object": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"json_object","verbosity":"medium"}}}}`,
			map[string]any{"jsonOutput": true, "jsonSchema": nil}, nil},
		"plain text": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"text","verbosity":"low"}}}}`,
			map[string]any{"jsonOutput": nil}, []string{"dropped options.textFormat"}},
		"a strict schema": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"json_schema","name":"pesanan","schema":"{\"type\":\"object\"}","strict":true}}}}`,
			map[string]any{"jsonOutput": true, "jsonSchema": `{"type":"object"}`, "jsonSchemaStrict": true}, nil},
		"a schema with advice": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"json_schema","schema":"{\"type\":\"object\"}","description":"Satu pesanan","strict":false}}}}`,
			map[string]any{"jsonSchema": "{\n  \"description\": \"Satu pesanan\",\n  \"type\": \"object\"\n}", "jsonSchemaStrict": nil}, nil},
		"a schema from an expression": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"json_schema","schema":"={{ $json.schema }}"}}}}`,
			map[string]any{"jsonSchema": expressionMarker("{{ $json.schema }}")}, nil},
		"n8n's example schema": {`{` + hello + `,"options":{"textFormat":{"textOptions":{"type":"json_schema"}}}}`,
			map[string]any{"jsonOutput": true}, []string{"blocking options.textFormat"}},
		"what the chat completion has nothing for": {`{` + hello + `,"options":{"promptCacheKey":"a","metadata":"{\"toko\":\"1\"}","topLogprobs":3,"conversationId":""}}`,
			map[string]any{"options": nil}, []string{"dropped options.metadata", "dropped options.promptCacheKey", "dropped options.topLogprobs"}},
		"work in the background": {`{` + hello + `,"options":{"backgroundMode":{"values":{"enabled":true,"timeout":600}}}}`,
			map[string]any{"options": nil}, []string{"lossy options.backgroundMode"}},
		"no work in the background": {`{` + hello + `,"options":{"backgroundMode":{"values":{"enabled":false}}}}`, map[string]any{"options": nil}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, n8nOpenAI, 2.1, test.parameters)
			if imported.Type != n8n.OpenAIAppNodeType {
				t.Fatalf("imported as %q: %+v", imported.Type, own.Unsupported)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if named := namedFields(own); !slices.Equal(named, test.report) {
				t.Errorf("the report names %v, want %v", named, test.report)
			}
		})
	}
}

const chosenForMessage = `"modelId":{"__rl":true,"mode":"list","value":"gpt-4.1-mini"}`

// What the model would read from OpenAI's side, or do there, is not left out in
// silence: the answer would be another.
func TestAVersion2MessageThatNeedsOpenAIsSideIsRefused(t *testing.T) {
	t.Parallel()
	const hello = chosenForMessage + `,"responses":{"values":[{"content":"Halo"}]}`
	for parameters, want := range map[string]string{
		`{` + hello + `,"builtInTools":{"webSearch":{"searchContextSize":"low","allowedDomains":"kilas.example"}}}`:                      "webSearch",
		`{` + hello + `,"builtInTools":{"codeInterpreter":true}}`:                                                                        "codeInterpreter",
		`{` + hello + `,"builtInTools":{"fileSearch":{"vectorStoreIds":"[\"vs_1\"]"}}}`:                                                  "fileSearch",
		`{` + hello + `,"options":{"conversationId":"={{ $json.conversation }}"}}`:                                                       "conversationId",
		`{` + hello + `,"options":{"previousResponseId":"resp_1"}}`:                                                                      "previousResponseId",
		`{` + hello + `,"options":{"promptConfig":{"promptOptions":{"promptId":"pmpt_1","variables":"{}"}}}}`:                            "promptConfig",
		`{` + chosenForMessage + `,"responses":{"values":[{"type":"image","imageType":"url","imageUrl":"https://toko.example/a.png"}]}}`: `"image"`,
		`{` + chosenForMessage + `,"responses":{"values":[{"content":"x"},{"type":"file","fileId":"file_1"}]}}`:                          `"file"`,
	} {
		imported, own := importOne(t, n8nOpenAI, 2.3, parameters)
		if imported.Type != n8n.UnsupportedNodeType || len(own.Unsupported) != 1 || !strings.Contains(own.Unsupported[0].Reason, want) {
			t.Errorf("%s imported as %q with %+v, want it refused for %s", parameters, imported.Type, own.Unsupported, want)
		}
	}
	// A switch that is off is no tool.
	if imported, _ := importOne(t, n8nOpenAI, 2.3, `{`+hello+`,"builtInTools":{"codeInterpreter":false}}`); imported.Type != n8n.OpenAIAppNodeType {
		t.Errorf("with the tool off it is %q", imported.Type)
	}
}

// Analyze image answers in three shapes, by the node's version and Simplify.
func TestAnImportedPictureAnswersWhereN8NDoes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version float64
		more    string
		answer  any
		report  []string
	}{
		{1.8, ``, nil, nil},
		{1.8, `,"simplify":false`, "choices", nil},
		{2.1, ``, "entries", nil},
		{2.1, `,"simplify":false,"options":{"detail":"auto","maxTokens":500}`, "output", nil},
		{1.8, `,"options":{"detail":"low"}`, nil, []string{"dropped options.detail"}},
	} {
		imported, own := importOne(t, n8nOpenAI, test.version,
			`{"resource":"image","operation":"analyze",`+chosenModel("gpt-4o")+`,"text":"Apa ini?","imageUrls":"https://toko.example/a.png"`+test.more+`}`)
		if imported.Parameters["answerAs"] != test.answer || !slices.Equal(namedFields(own), test.report) {
			t.Errorf("version %v %s: answers as %v, report %v, want %v and %v", test.version, test.more, imported.Parameters["answerAs"], namedFields(own), test.answer, test.report)
		}
	}
}

// The Gemini node's own names for its options, which were lost without a word,
// and the place where the steps after it read its answer.
func TestTheGeminiNodesSettingsArrive(t *testing.T) {
	t.Parallel()
	const hello = `"messages":{"values":[{"content":"Halo"}]}`
	flash := chosenModel("models/gemini-2.5-flash")
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       map[string]any
		report     []string
	}{
		"as the editor leaves it": {1.2, `{` + hello + `}`,
			map[string]any{"answerAs": "parts", "modelId": map[string]any{"__rl": true, "mode": "list", "value": "models/gemini-3-flash-preview"}}, nil},
		"the whole response": {1.1, `{` + flash + `,` + hello + `,"simplify":false}`, map[string]any{"answerAs": "candidates"}, nil},
		"options": {1.1, `{` + flash + `,` + hello + `,"options":{"maxOutputTokens":300,"temperature":0.3,"topP":0.9,"frequencyPenalty":0.5,"presencePenalty":0.2,"candidateCount":1,"includeMergedResponse":true}}`,
			map[string]any{"options": map[string]any{"maxTokens": 300.0, "temperature": 0.3, "topP": 0.9, "frequencyPenalty": 0.5, "presencePenalty": 0.2}}, nil},
		"the system's words": {1, `{` + flash + `,` + hello + `,"options":{"systemMessage":"=Kamu kasir {{ $json.toko }}","codeExecution":false}}`,
			map[string]any{"messages": rowsOf(map[string]any{"role": "system", "content": expressionMarker("Kamu kasir {{ $json.toko }}")}, rowOf("", "Halo"))}, nil},
		"no thinking":           {1.1, `{` + flash + `,` + hello + `,"options":{"thinkingBudget":0}}`, map[string]any{"options": map[string]any{"reasoningEffort": "none"}}, nil},
		"thinking as it likes":  {1.1, `{` + flash + `,` + hello + `,"options":{"thinkingBudget":-1}}`, map[string]any{"options": nil}, nil},
		"some thinking":         {1.1, `{` + flash + `,` + hello + `,"options":{"thinkingBudget":2000}}`, map[string]any{"options": map[string]any{"reasoningEffort": "medium"}}, []string{"lossy options.thinkingBudget"}},
		"what has no equal":     {1.1, `{` + flash + `,` + hello + `,"options":{"topK":20,"candidateCount":3}}`, map[string]any{"options": nil}, []string{"dropped options.candidateCount", "dropped options.topK"}},
		"switches that are off": {1.1, `{` + flash + `,` + hello + `,"builtInTools":{"googleSearch":false,"urlContext":false}}`, map[string]any{"answerAs": "parts"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, n8nGemini, test.version, test.parameters)
			if imported.Type != n8n.GoogleGeminiAppNodeType {
				t.Fatalf("imported as %q: %+v", imported.Type, own.Unsupported)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if named := namedFields(own); !slices.Equal(named, test.report) {
				t.Errorf("the report names %v, want %v", named, test.report)
			}
		})
	}
	for version, tools := range map[float64]string{
		1.1: `"builtInTools":{"googleMaps":{"latitude":-6.2,"longitude":106.8}}`,
		1.2: `"builtInTools":{"googleMaps":{"latitude":"","longitude":""}}`,
		1:   `"options":{"codeExecution":true}`,
	} {
		if imported, own := importOne(t, n8nGemini, version, `{`+flash+`,`+hello+`,`+tools+`}`); imported.Type != n8n.UnsupportedNodeType || len(own.Unsupported) != 1 {
			t.Errorf("%s imported as %q with %+v, want it refused", tools, imported.Type, own.Unsupported)
		}
	}
}

// What came from n8n's Gemini node goes back to it.
func TestTheGeminiNodesSettingsGoBack(t *testing.T) {
	t.Parallel()
	for simplify, answer := range map[string]string{`true`: "parts", `false`: "candidates"} {
		imported, _ := importOne(t, n8nGemini, 1.2, `{`+chosenModel("models/gemini-2.5-flash")+`,"simplify":`+simplify+`,
			"messages":{"values":[{"role":"user","content":"Halo"},{"role":"model","content":"Hai"}]},
			"options":{"systemMessage":"=Kasir {{ $json.toko }}","maxOutputTokens":300,"frequencyPenalty":0.5,"thinkingBudget":8192,"includeMergedResponse":true}}`)
		if imported.Parameters["answerAs"] != answer {
			t.Errorf("simplify %s answers as %v", simplify, imported.Parameters["answerAs"])
		}
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		back := exportedNode(t, exported.Document, imported.Name).Parameters
		wantOptions := map[string]any{"systemMessage": "=Kasir {{ $json.toko }}", "maxOutputTokens": 300.0, "frequencyPenalty": 0.5, "thinkingBudget": 8192.0, "includeMergedResponse": true}
		wantRows := map[string]any{"values": []any{rowOf("user", "Halo"), rowOf("model", "Hai")}}
		if !reflect.DeepEqual(back["options"], wantOptions) || !reflect.DeepEqual(back["messages"], wantRows) || (back["simplify"] == false) != (simplify == "false") || len(exported.Lossy) != 0 {
			t.Errorf("simplify %s went back as %#v, and the report says %+v", simplify, back, exported.Lossy)
		}
	}

	// n8n's older version, which the export writes, has the answer elsewhere.
	imported, _ := importOne(t, n8nOpenAI, 2.1, `{`+chosenForMessage+`,"responses":{"values":[{"content":"Halo"}]}}`)
	exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(exported.Lossy) != 1 || exported.Lossy[0].Field != "answerAs" || !strings.Contains(exported.Lossy[0].Reason, "$json.message.content") {
		t.Errorf("a version 2 message goes out with %+v, want where its answer is now", exported.Lossy)
	}
}

// A chat model that names none runs another model here than in n8n, whose own default
// moves with its version. The report has to say so.
func TestAnOpenAIChatModelWithoutAModelIsNamedInTheReport(t *testing.T) {
	model, own := importOne(t, "@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.2, `{"options":{}}`)
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "model" || !strings.Contains(own.Unsupported[0].Reason, "gpt-5-mini") {
		t.Errorf("issues = %+v with the model %v, want the model that it runs", own.Unsupported, model.Parameters["model"])
	}
	if _, named := importOne(t, "@n8n/n8n-nodes-langchain.lmChatOpenAi", 1.2, `{"model":{"__rl":true,"mode":"list","value":"gpt-5-mini"},"options":{}}`); len(named.Unsupported) != 0 {
		t.Errorf("a model that is named gives %+v", named.Unsupported)
	}
}
