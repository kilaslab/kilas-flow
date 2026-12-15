package n8n_test

// The n8n OpenAI node's media operations import onto the app node: drawing a
// picture, speaking a text, transcribing and translating a recording. Each
// test states the parameters as n8n stores them, including what n8n leaves
// out because it is the editor's default, since that is the shape templates
// arrive in.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func openAiIssue(result n8n.ImportResult, field string) (n8n.ImportIssue, bool) {
	for _, issue := range result.Unsupported {
		if issue.NodeName == "Legacy" && issue.Field == field {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
}

func importedOpenAi(t *testing.T, typeVersion float64, parameters string) (workflow.Node, n8n.ImportResult) {
	t.Helper()
	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", typeVersion, parameters))
	node := nodeByName(result.Document, "Legacy")
	if node.Type != n8n.OpenAIAppNodeType {
		t.Fatalf("imported as %q, want %q; issues %#v", node.Type, n8n.OpenAIAppNodeType, result.Unsupported)
	}
	return node, result
}

// validatesAsImported runs the node's own validator over the imported
// parameters with a credential attached, which is what activation does: an
// import that reports nothing blocking but leaves the node refusing to save
// would be a ready template that is not.
func validatesAsImported(t *testing.T, node workflow.Node) {
	t.Helper()
	definition, ok := registry(t).Resolve(n8n.OpenAIAppNodeType, workflow.V(1))
	if !ok {
		t.Fatal("the OpenAI app node is not registered")
	}
	compiled, _ := registry(t).Lookup(n8n.OpenAIAppNodeType, workflow.V(1))
	for _, key := range compiled.RequiredFor(node.Parameters, workflow.V(1)) {
		if value, present := node.Parameters[key]; !present || value == nil || value == "" {
			t.Fatalf("the imported node lacks %s, which it requires", key)
		}
	}
	if err := definition.Validate(workflow.Node{
		Parameters:  node.Parameters,
		Credentials: map[string]string{"openAiApi": "cred"},
	}); err != nil {
		t.Fatalf("Validate() = %v, want the imported node accepted", err)
	}
}

// expressionBody reads an expression this server stores as {mode, value}.
func expressionBody(value any) string {
	object, _ := value.(map[string]any)
	if object["mode"] != "expression" {
		return ""
	}
	body, _ := object["value"].(string)
	return body
}

func modelOf(t *testing.T, node workflow.Node) string {
	t.Helper()
	locator, _ := node.Parameters["modelId"].(map[string]any)
	name, _ := locator["value"].(string)
	return name
}

// A v1 image node that names no operation draws a picture (n8n's default for
// the image resource), and names no model either, so it asked DALL·E 3. That
// model is gone, so the step is pointed at its successor, and DALL·E 3's
// settings are carried onto the successor's scale.
func TestAnImageNodeWithNoOperationDrawsAndLeavesTheRetiredModel(t *testing.T) {
	t.Parallel()

	node, result := importedOpenAi(t, 1.8, `{"resource":"image","prompt":"={{ $json.title }} as a watercolour",
	  "options":{"dalleQuality":"hd","size":"1792x1024","style":"natural","binaryPropertyOutput":"cover"}}`)
	if node.Parameters["operation"] != "generate" || node.Parameters["resource"] != "image" {
		t.Fatalf("resource/operation = %v/%v, want image/generate written out", node.Parameters["resource"], node.Parameters["operation"])
	}
	if got := modelOf(t, node); got != "gpt-image-1" {
		t.Fatalf("model = %q, want the DALL·E successor", got)
	}
	text := expressionBody(node.Parameters["text"])
	if !strings.Contains(text, "$json.title") || !strings.Contains(text, "as a watercolour") {
		t.Fatalf("text = %#v, want the prompt carried with its expression", node.Parameters["text"])
	}
	for key, want := range map[string]any{"imageQuality": "high", "imageSize": "1536x1024", "binaryOutput": "cover"} {
		if node.Parameters[key] != want {
			t.Errorf("%s = %#v, want %#v", key, node.Parameters[key], want)
		}
	}
	if _, has := node.Parameters["imageStyle"]; has {
		t.Errorf("a style was carried; the successor takes none")
	}
	if issue, found := openAiIssue(result, "model"); !found || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "dall-e-3") {
		t.Errorf("model issue = %#v, want the retired model named as lossy", issue)
	}
	if issue, found := openAiIssue(result, "options.style"); !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("style issue = %#v, want it named as dropped", issue)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	validatesAsImported(t, node)
}

// The other DALL·E settings: standard quality is the successor's middle grade,
// the portrait size has its counterpart, and DALL·E 2's small squares have
// none, which is said rather than passed through to a refusal at run time.
func TestDallESettingsLandOnTheSuccessorsScale(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, parameters, wantSize, wantQuality, lossyField string
	}{
		{"standard portrait", `{"resource":"image","operation":"generate","model":"dall-e-3","prompt":"a fox",
		  "options":{"dalleQuality":"standard","size":"1024x1792"}}`, "1024x1536", "medium", ""},
		{"square", `{"resource":"image","operation":"generate","model":"dall-e-3","prompt":"a fox",
		  "options":{"size":"1024x1024"}}`, "1024x1024", "", ""},
		{"dall-e-2 small square", `{"resource":"image","operation":"generate","model":"dall-e-2","prompt":"a fox",
		  "options":{"size":"512x512","n":3}}`, "1024x1024", "", "options.size"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			node, result := importedOpenAi(t, 1.5, test.parameters)
			if node.Parameters["imageSize"] != test.wantSize {
				t.Errorf("imageSize = %#v, want %q", node.Parameters["imageSize"], test.wantSize)
			}
			if quality, _ := node.Parameters["imageQuality"].(string); quality != test.wantQuality {
				t.Errorf("imageQuality = %q, want %q", quality, test.wantQuality)
			}
			if test.lossyField != "" {
				if issue, found := openAiIssue(result, test.lossyField); !found || issue.Severity != n8n.SeverityLossy {
					t.Errorf("%s issue = %#v, want it named as lossy", test.lossyField, issue)
				}
			}
			validatesAsImported(t, node)
		})
	}
	node, _ := importedOpenAi(t, 1.5, tests[2].parameters)
	if node.Parameters["imageCount"] != 3.0 {
		t.Errorf("imageCount = %#v, want n carried", node.Parameters["imageCount"])
	}
}

// From 2.2 the model is a locator whose default is gpt-image-1-mini, and a
// gpt-image model's own settings carry unchanged.
func TestAV22ImageNodeKeepsItsGptImageModel(t *testing.T) {
	t.Parallel()

	node, result := importedOpenAi(t, 2.3, `{"resource":"image","prompt":"a lighthouse","options":{"quality":"low","size":"1024x1536"}}`)
	if got := modelOf(t, node); got != "gpt-image-1-mini" {
		t.Fatalf("model = %q, want n8n's 2.2 default", got)
	}
	if node.Parameters["imageQuality"] != "low" || node.Parameters["imageSize"] != "1024x1536" {
		t.Fatalf("settings = %v / %v, want them carried", node.Parameters["imageQuality"], node.Parameters["imageSize"])
	}
	if _, found := openAiIssue(result, "model"); found {
		t.Errorf("a current model was reported as changed")
	}
	validatesAsImported(t, node)

	named, _ := importedOpenAi(t, 2.2, `{"resource":"image","operation":"generate","prompt":"x",
	  "modelId":{"__rl":true,"mode":"list","value":"gpt-image-1"}}`)
	if got := modelOf(t, named); got != "gpt-image-1" {
		t.Fatalf("model = %q, want the locator's own model", got)
	}
}

// Links to the pictures only ever came from DALL·E. The step is refused rather
// than silently handed files where the next node reads $json.url.
func TestAnImageNodeThatAnsweredWithLinksIsRefused(t *testing.T) {
	t.Parallel()

	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", 1.8,
		`{"resource":"image","prompt":"a fox","options":{"returnImageUrls":true,"size":"1024x1024"}}`))
	blocking := blockingFor(result, "Legacy")
	if len(blocking) != 1 || blocking[0].Field != "options.returnImageUrls" || !strings.Contains(blocking[0].Reason, "$json.url") {
		t.Fatalf("blocking issues = %#v, want the link answer refused with what to change", blocking)
	}
	// Switched off, the option is nothing to report.
	off := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", 1.8,
		`{"resource":"image","prompt":"a fox","options":{"returnImageUrls":false}}`))
	if blocking := blockingFor(off, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none with the option off", blocking)
	}
}

// An audio node with no operation speaks a text with tts-1 (n8n's defaults),
// and its options land on the node's own keys; an option the speech call does
// not send is named.
func TestAnAudioNodeWithNoOperationSpeaks(t *testing.T) {
	t.Parallel()

	node, result := importedOpenAi(t, 1.8, `{"resource":"audio","input":"={{ $json.script }}","voice":"onyx",
	  "options":{"response_format":"opus","speed":1.25,"binaryPropertyOutput":"voiceover","seed":7}}`)
	if node.Parameters["operation"] != "generate" {
		t.Fatalf("operation = %#v, want generate written out", node.Parameters["operation"])
	}
	if got := modelOf(t, node); got != "tts-1" {
		t.Fatalf("model = %q, want n8n's default", got)
	}
	for key, want := range map[string]any{"voice": "onyx", "audioFormat": "opus", "audioSpeed": 1.25, "binaryOutput": "voiceover"} {
		if node.Parameters[key] != want {
			t.Errorf("%s = %#v, want %#v", key, node.Parameters[key], want)
		}
	}
	if input := expressionBody(node.Parameters["input"]); !strings.Contains(input, "$json.script") {
		t.Errorf("input = %#v, want the expression carried", node.Parameters["input"])
	}
	if issue, found := openAiIssue(result, "options.seed"); !found || issue.Severity != n8n.SeverityDropped {
		t.Errorf("seed issue = %#v, want it named as dropped", issue)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	validatesAsImported(t, node)

	named, _ := importedOpenAi(t, 1.8, `{"resource":"audio","operation":"generate","model":"tts-1-hd","input":"hi"}`)
	if got := modelOf(t, named); got != "tts-1-hd" {
		t.Fatalf("model = %q, want the node's own model", got)
	}
}

// Transcription and translation always ask whisper-1 in n8n and store no
// model; the import writes it, so the step does not fall to the node's chat
// default. The spoken language n8n keeps among the options lands where this
// node reads it.
func TestSpeechRecognitionAsksWhisperAndKeepsItsLanguage(t *testing.T) {
	t.Parallel()

	transcribe, result := importedOpenAi(t, 1.8, `{"resource":"audio","operation":"transcribe","binaryPropertyName":"voice",
	  "options":{"language":"id","temperature":0.2}}`)
	if got := modelOf(t, transcribe); got != "whisper-1" {
		t.Fatalf("model = %q, want whisper-1", got)
	}
	if transcribe.Parameters["language"] != "id" || transcribe.Parameters["binaryInput"] != "voice" {
		t.Fatalf("language/binaryInput = %v/%v, want both carried", transcribe.Parameters["language"], transcribe.Parameters["binaryInput"])
	}
	options, _ := transcribe.Parameters["options"].(map[string]any)
	if options["temperature"] != 0.2 {
		t.Fatalf("options = %#v, want the temperature carried", options)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	validatesAsImported(t, transcribe)

	translate, _ := importedOpenAi(t, 2.1, `{"resource":"audio","operation":"translate"}`)
	if translate.Parameters["operation"] != "translate" || modelOf(t, translate) != "whisper-1" {
		t.Fatalf("translate = %v with %q, want translate on whisper-1", translate.Parameters["operation"], modelOf(t, translate))
	}
	validatesAsImported(t, translate)
}

// The image reading keeps working as before, now with its operation written.
func TestAnImageReadingStillImports(t *testing.T) {
	t.Parallel()

	node, result := importedOpenAi(t, 1.8, `{"resource":"image","operation":"analyze",
	  "modelId":{"__rl":true,"mode":"list","value":"gpt-4o"},"text":"What is in this picture?","imageUrls":""}`)
	if node.Parameters["operation"] != "analyze" || node.Parameters["text"] != "What is in this picture?" {
		t.Fatalf("parameters = %#v, want analyze with its prompt", node.Parameters)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	validatesAsImported(t, node)
}

// Each media operation goes back out in n8n's spelling and comes back in the
// same, so a workflow taken to n8n and returned is the workflow it was.
func TestTheMediaOperationsRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, parameters string
		wantN8N          map[string]any
		wantOptions      map[string]any
	}{
		{
			name:        "image",
			parameters:  `{"resource":"image","operation":"generate","model":"gpt-image-1","prompt":"a fox","options":{"n":2,"quality":"high","size":"1536x1024","binaryPropertyOutput":"art"}}`,
			wantN8N:     map[string]any{"model": "gpt-image-1", "prompt": "a fox"},
			wantOptions: map[string]any{"n": 2.0, "quality": "high", "size": "1536x1024", "binaryPropertyOutput": "art"},
		},
		{
			name:        "speech",
			parameters:  `{"resource":"audio","operation":"generate","model":"tts-1-hd","input":"hello","voice":"nova","options":{"response_format":"wav","speed":0.5}}`,
			wantN8N:     map[string]any{"model": "tts-1-hd", "input": "hello", "voice": "nova"},
			wantOptions: map[string]any{"response_format": "wav", "speed": 0.5},
		},
		{
			name:        "transcription",
			parameters:  `{"resource":"audio","operation":"transcribe","binaryPropertyName":"rec","options":{"language":"nl","temperature":0.1}}`,
			wantN8N:     map[string]any{"binaryPropertyName": "rec"},
			wantOptions: map[string]any{"language": "nl", "temperature": 0.1},
		},
		{
			name:       "translation",
			parameters: `{"resource":"audio","operation":"translate","binaryPropertyName":"rec"}`,
			wantN8N:    map[string]any{"binaryPropertyName": "rec"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", 1.8, test.parameters))
			exported, err := n8n.Export(imported.Document, registry(t))
			if err != nil {
				t.Fatalf("Export() error = %v", err)
			}
			var out n8n.Node
			for _, candidate := range exported.Document.Nodes {
				if candidate.Name == "Legacy" {
					out = candidate
				}
			}
			if out.Type != "@n8n/n8n-nodes-langchain.openAi" {
				t.Fatalf("exported as %q, want n8n's OpenAI node", out.Type)
			}
			for key, want := range test.wantN8N {
				if out.Parameters[key] != want {
					t.Errorf("%s = %#v, want %#v", key, out.Parameters[key], want)
				}
			}
			options, _ := out.Parameters["options"].(map[string]any)
			if len(options) != len(test.wantOptions) {
				t.Errorf("options = %#v, want %#v", options, test.wantOptions)
			}
			for key, want := range test.wantOptions {
				if options[key] != want {
					t.Errorf("options.%s = %#v, want %#v", key, options[key], want)
				}
			}
			if _, has := out.Parameters["modelId"]; has {
				t.Errorf("modelId was written; n8n 1.8 stores a plain model string or none")
			}
			if out.Parameters["resource"] == nil || out.Parameters["operation"] == nil {
				t.Errorf("parameters = %#v, want the resource and operation written", out.Parameters)
			}
			// Back in again: the step reads the same as it did the first time.
			encoded, err := json.Marshal(out.Parameters)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			again := importFixture(t, legacyNodeFixture(out.Type, out.TypeVersion, string(encoded)))
			first, second := nodeByName(imported.Document, "Legacy"), nodeByName(again.Document, "Legacy")
			if !reflect.DeepEqual(first.Parameters, second.Parameters) {
				t.Errorf("re-imported parameters = %#v, want %#v", second.Parameters, first.Parameters)
			}
			if blocking := blockingFor(again, "Legacy"); len(blocking) != 0 {
				t.Errorf("re-import blocking = %#v, want none", blocking)
			}
		})
	}
}

// A transcription pointed at another model cannot say so in n8n, which always
// asks whisper-1; the export names what it leaves behind.
func TestAnExportedTranscriptionNamesTheModelItCannotCarry(t *testing.T) {
	t.Parallel()

	document := workflow.Document{Nodes: []workflow.Node{{
		ID: "t", Name: "Transcribe", Type: n8n.OpenAIAppNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"resource": "audio", "operation": "transcribe",
			"modelId": map[string]any{"__rl": true, "mode": "id", "value": "gpt-4o-transcribe"},
		},
	}}}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var named bool
	for _, lossy := range exported.Lossy {
		named = named || (lossy.NodeName == "Transcribe" && strings.Contains(lossy.Reason, "gpt-4o-transcribe"))
	}
	if !named {
		t.Fatalf("lossy = %#v, want the dropped model named", exported.Lossy)
	}
}

// A drawing with no prompt, or speech with no text, cannot run here or in n8n;
// it is refused at import rather than counted as ready.
func TestAMediaStepWithNothingToSendIsRefused(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ parameters, field string }{
		{`{"resource":"image","options":{}}`, "prompt"},
		{`{"resource":"image","prompt":"  "}`, "prompt"},
		{`{"resource":"audio","options":{}}`, "input"},
		{`{"resource":"audio","operation":"generate","input":""}`, "input"},
	} {
		result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", 1.8, test.parameters))
		blocking := blockingFor(result, "Legacy")
		if len(blocking) != 1 || blocking[0].Field != test.field {
			t.Errorf("%s: blocking = %#v, want the missing %s named", test.parameters, blocking, test.field)
		}
	}
	// An expression is a prompt, whatever it resolves to.
	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", 1.8, `{"resource":"image","prompt":"={{ $json.idea }}"}`))
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Errorf("blocking = %#v, want an expression prompt accepted", blocking)
	}
}

// A step built here that left its operation unset reads an image or
// transcribes audio. n8n reads the same gap as drawing or speaking, so the
// export writes the operation out, and the step comes back as it left.
func TestANativeMediaStepWithNoOperationKeepsItsMeaningInN8N(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		resource, wantOperation string
		parameters              map[string]any
	}{
		{"image", "analyze", map[string]any{"text": "what is in the picture?", "binaryInput": "photo"}},
		{"audio", "transcribe", map[string]any{"binaryInput": "rec", "language": "nl"}},
	} {
		parameters := map[string]any{
			"resource": test.resource,
			"modelId":  map[string]any{"__rl": true, "mode": "id", "value": "gpt-4o-mini"},
		}
		if test.resource == "audio" {
			parameters["modelId"] = map[string]any{"__rl": true, "mode": "id", "value": "whisper-1"}
		}
		for key, value := range test.parameters {
			parameters[key] = value
		}
		document := workflow.Document{Nodes: []workflow.Node{{
			ID: "n", Name: "Legacy", Type: n8n.OpenAIAppNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		}}}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		out := exported.Document.Nodes[0]
		if out.Parameters["operation"] != test.wantOperation {
			t.Errorf("%s: exported operation = %#v, want %q written out", test.resource, out.Parameters["operation"], test.wantOperation)
		}
		if _, set := document.Nodes[0].Parameters["operation"]; set {
			t.Errorf("%s: the export wrote the operation into the source document", test.resource)
		}
		encoded, _ := json.Marshal(out.Parameters)
		again := importFixture(t, legacyNodeFixture(out.Type, out.TypeVersion, string(encoded)))
		back := nodeByName(again.Document, "Legacy")
		if back.Parameters["operation"] != test.wantOperation || len(blockingFor(again, "Legacy")) != 0 {
			t.Errorf("%s: re-imported %#v with blocking %#v, want the %s step back", test.resource,
				back.Parameters, blockingFor(again, "Legacy"), test.wantOperation)
		}
		if back.Parameters["binaryInput"] != test.parameters["binaryInput"] {
			t.Errorf("%s: binaryInput = %#v, want %#v carried both ways", test.resource, back.Parameters["binaryInput"], test.parameters["binaryInput"])
		}
	}
}

// What the export cannot say in n8n's spelling is named: a picture model n8n's
// 1.8 list does not offer, and this node's timeout and retries, which n8n's
// media operations have no setting for. A step with no model writes none.
func TestAnExportedMediaStepNamesWhatN8NCannotHold(t *testing.T) {
	t.Parallel()

	export := func(parameters map[string]any) (n8n.Node, []n8n.Lossy) {
		t.Helper()
		document := workflow.Document{Nodes: []workflow.Node{{
			ID: "n", Name: "Draw", Type: n8n.OpenAIAppNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		}}}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		lossy := make([]n8n.Lossy, 0)
		for _, issue := range exported.Lossy {
			if issue.NodeName == "Draw" {
				lossy = append(lossy, issue)
			}
		}
		return exported.Document.Nodes[0], lossy
	}
	locator := func(name string) map[string]any { return map[string]any{"__rl": true, "mode": "id", "value": name} }

	_, lossy := export(map[string]any{"resource": "image", "operation": "generate", "text": "a fox", "modelId": locator("gpt-image-1-mini")})
	if len(lossy) != 1 || lossy[0].Field != "modelId" || !strings.Contains(lossy[0].Reason, "gpt-image-1-mini") {
		t.Errorf("lossy = %#v, want the unlisted model named", lossy)
	}
	if _, lossy := export(map[string]any{"resource": "image", "operation": "generate", "text": "a fox", "modelId": locator("gpt-image-1")}); len(lossy) != 0 {
		t.Errorf("lossy = %#v, want a listed model exported quietly", lossy)
	}
	_, lossy = export(map[string]any{
		"resource": "audio", "operation": "generate", "input": "hello", "modelId": locator("tts-1"),
		"options": map[string]any{"timeout": 30000.0, "maxRetries": 4.0},
	})
	if len(lossy) != 2 || lossy[0].Field != "options.maxRetries" || lossy[1].Field != "options.timeout" {
		t.Errorf("lossy = %#v, want the retries and the timeout named", lossy)
	}
	_, lossy = export(map[string]any{
		"resource": "audio", "operation": "translate", "modelId": locator("whisper-1"),
		"options": map[string]any{"temperature": 0.2},
	})
	if len(lossy) != 0 {
		t.Errorf("lossy = %#v, want a translation's temperature carried", lossy)
	}
	out, _ := export(map[string]any{"resource": "audio", "operation": "generate", "input": "hello"})
	if _, has := out.Parameters["model"]; has {
		t.Errorf("parameters = %#v, want no empty model written", out.Parameters)
	}
}

// A quality the step's model cannot use is named rather than carried: DALL·E
// 3's grade on a gpt-image model, the gpt-image grade beside a DALL·E one. A
// DALL·E step whose grade sits in the quality field is put on the
// successor's scale all the same.
func TestAQualityTheModelCannotUseIsNamed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, parameters, wantQuality, droppedField string
	}{
		{"dall-e grade in the quality field", `{"model":"dall-e-3","options":{"quality":"hd"}}`, "high", ""},
		{"standard in the quality field", `{"model":"dall-e-3","options":{"quality":"standard"}}`, "medium", ""},
		{"both grades on dall-e", `{"model":"dall-e-3","options":{"dalleQuality":"standard","quality":"high"}}`, "medium", "options.quality"},
		{"dall-e grade on gpt-image", `{"model":"gpt-image-1","options":{"dalleQuality":"hd"}}`, "", "options.dalleQuality"},
		{"gpt-image grade on gpt-image", `{"model":"gpt-image-1","options":{"quality":"low"}}`, "low", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			parameters := strings.Replace(test.parameters, "{", `{"resource":"image","operation":"generate","prompt":"a fox",`, 1)
			node, result := importedOpenAi(t, 1.8, parameters)
			if quality, _ := node.Parameters["imageQuality"].(string); quality != test.wantQuality {
				t.Errorf("imageQuality = %#v, want %q", node.Parameters["imageQuality"], test.wantQuality)
			}
			for _, field := range []string{"options.quality", "options.dalleQuality"} {
				issue, found := openAiIssue(result, field)
				if want := field == test.droppedField; found != want || (found && issue.Severity != n8n.SeverityDropped) {
					t.Errorf("%s issue = %#v (found %v), want found %v as dropped", field, issue, found, want)
				}
			}
			validatesAsImported(t, node)
		})
	}
}
