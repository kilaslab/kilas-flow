package nodes_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pngBytes is the smallest file that sniffs as a PNG: the signature and the
// start of a header chunk.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte{1}, 16)...)

// recordedCall is one request a fake provider received.
type recordedCall struct {
	method, path, contentType, auth string
	body                            []byte
}

// fakeProvider answers every request with the handler's reply and records it.
func fakeProvider(t *testing.T, reply func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, func() []recordedCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []recordedCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		mu.Lock()
		calls = append(calls, recordedCall{r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Authorization"), body})
		mu.Unlock()
		reply(w, r)
	}))
	t.Cleanup(server.Close)
	return server, func() []recordedCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]recordedCall(nil), calls...)
	}
}

func readStored(t *testing.T, store engine.BinaryStore, reference workflow.BinaryRef) []byte {
	t.Helper()
	body, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatalf("Get(%q) error = %v", reference.ID, err)
	}
	defer body.Close()
	contents, _ := io.ReadAll(body)
	return contents
}

func jsonBody(t *testing.T, call recordedCall) map[string]any {
	t.Helper()
	decoded := map[string]any{}
	if err := json.Unmarshal(call.body, &decoded); err != nil {
		t.Fatalf("request body %q is not JSON: %v", call.body, err)
	}
	return decoded
}

// Drawing with a gpt-image model: the prompt and the settings are sent, no
// response_format (those models refuse it and always answer with bytes), and
// each picture becomes its own item with the file stored under the chosen
// field and described on the JSON as n8n's binary metadata is.
func TestOpenAIAppDrawsPicturesAsStoredFiles(t *testing.T) {
	t.Parallel()

	second := append([]byte(nil), pngBytes...)
	second[len(second)-1] = 9
	provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{
			map[string]any{"b64_json": base64.StdEncoding.EncodeToString(pngBytes), "revised_prompt": "a red fox, watercolour"},
			map[string]any{"b64_json": base64.StdEncoding.EncodeToString(second)},
		}})
	})
	store := binaryStore(t)
	output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"modelId": modelLocator("gpt-image-1"), "baseUrl": provider.URL,
		"resource": "image", "operation": "generate", "text": "a fox",
		"imageCount": float64(2), "imageSize": "1536x1024", "imageQuality": "high", "binaryOutput": "art",
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"title": "fox"}}}},
		engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	recorded := calls()
	if len(recorded) != 1 || recorded[0].method != http.MethodPost || recorded[0].path != "/images/generations" {
		t.Fatalf("calls = %+v, want one POST to the image endpoint", recorded)
	}
	if recorded[0].auth != "Bearer sk-live-secret" || !strings.HasPrefix(recorded[0].contentType, "application/json") {
		t.Fatalf("auth/content type = %q/%q, want the key as a bearer and a JSON body", recorded[0].auth, recorded[0].contentType)
	}
	sent := jsonBody(t, recorded[0])
	want := map[string]any{"model": "gpt-image-1", "prompt": "a fox", "n": float64(2), "size": "1536x1024", "quality": "high"}
	for key, value := range want {
		if sent[key] != value {
			t.Errorf("sent %s = %#v, want %#v", key, sent[key], value)
		}
	}
	if _, has := sent["response_format"]; has {
		t.Errorf("sent response_format to a gpt-image model, which refuses it")
	}
	if len(sent) != len(want) {
		t.Errorf("sent %#v, want exactly %#v", sent, want)
	}

	items := output[0]
	if len(items) != 2 {
		t.Fatalf("items = %d, want one per picture", len(items))
	}
	for index, wantBytes := range [][]byte{pngBytes, second} {
		reference, has := items[index].Binary["art"]
		if !has {
			t.Fatalf("item %d binary = %#v, want the picture under the chosen field", index, items[index].Binary)
		}
		if got := readStored(t, store, reference); !bytes.Equal(got, wantBytes) {
			t.Errorf("item %d stored %q, want the decoded picture", index, got)
		}
		json := items[index].JSON
		if json["mimeType"] != "image/png" || json["fileName"] != "image.png" || json["fileSize"] != float64(len(wantBytes)) {
			t.Errorf("item %d JSON = %#v, want the file described", index, json)
		}
	}
	if items[0].JSON["revised_prompt"] != "a red fox, watercolour" {
		t.Errorf("item 0 JSON = %#v, want the revised prompt beside the file", items[0].JSON)
	}
	if _, has := items[1].JSON["revised_prompt"]; has {
		t.Errorf("item 1 carries a revised prompt it was not given")
	}

	// With several items each picture says which one it was drawn for.
	output, err = runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"modelId": modelLocator("gpt-image-1"), "baseUrl": provider.URL,
		"resource": "image", "operation": "generate", "text": "a fox", "imageCount": float64(2),
	}, workflow.NodeInput{"main": {{Paired: &workflow.PairedItem{SourceNodeID: "start"}}, {Paired: &workflow.PairedItem{SourceNodeID: "start", ItemIndex: 1}}}},
		engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
	if err != nil || len(output[0]) != 4 {
		t.Fatalf("output = %v, error %v, want four pictures", output, err)
	}
	for index, item := range output[0] {
		if item.Paired == nil || item.Paired.ItemIndex != index/2 {
			t.Errorf("picture %d is paired with %+v", index, item.Paired)
		}
	}
}

// A model that is not a gpt-image one is asked for the picture's bytes; an
// endpoint that answers with a link anyway has the link passed on rather than
// dropped.
func TestOpenAIAppAsksOtherImageModelsForBytesAndPassesLinksOn(t *testing.T) {
	t.Parallel()

	provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"url":"https://images.example/fox.png","revised_prompt":"fox"}]}`))
	})
	output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"modelId": modelLocator("flux-schnell"), "baseUrl": provider.URL,
		"resource": "image", "operation": "generate", "text": "a fox",
	}, workflow.NodeInput{}, engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: binaryStore(t)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if sent := jsonBody(t, calls()[0]); sent["response_format"] != "b64_json" {
		t.Fatalf("sent %#v, want the bytes asked for", sent)
	}
	item := output[0][0]
	if item.JSON["url"] != "https://images.example/fox.png" || item.JSON["revised_prompt"] != "fox" || len(item.Binary) != 0 {
		t.Fatalf("item = %#v, want the link passed on as it came", item)
	}
}

// What the image endpoint must not be sent, and what it may answer that is not
// a picture, each fail the node with the reason named and the key kept out.
func TestOpenAIAppImageGenerationFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		parameters map[string]any
		reply      string
		status     int
		noStore    bool
		want       string
		wantCalls  int
	}{
		{name: "empty prompt", parameters: map[string]any{"text": "  "}, want: "prompt is empty"},
		{name: "too many pictures", parameters: map[string]any{"text": "x", "imageCount": float64(11)}, want: "want 1 to 10"},
		{name: "no pictures", parameters: map[string]any{"text": "x", "imageCount": "0"}, want: "want 1 to 10"},
		{name: "half a picture count", parameters: map[string]any{"text": "x", "imageCount": 1.5}, want: "not a whole number"},
		{name: "a count that is not a number", parameters: map[string]any{"text": "x", "imageCount": "two"}, want: "not a number"},
		{name: "no binary storage", parameters: map[string]any{"text": "x"}, noStore: true, want: "binary"},
		{name: "a refusal", parameters: map[string]any{"text": "x"}, status: http.StatusBadRequest,
			reply: `{"error":{"message":"safety system"}}`, want: "status 400", wantCalls: 1},
		{name: "nothing drawn", parameters: map[string]any{"text": "x"}, reply: `{"data":[]}`, want: "no picture", wantCalls: 1},
		{name: "not base64", parameters: map[string]any{"text": "x"}, reply: `{"data":[{"b64_json":"%%%"}]}`, want: "not valid base64", wantCalls: 1},
		{name: "an empty entry", parameters: map[string]any{"text": "x"}, reply: `{"data":[{}]}`, want: "neither data nor a URL", wantCalls: 1},
		{name: "not JSON", parameters: map[string]any{"text": "x"}, reply: `<html>`, want: "decode the image response", wantCalls: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				if test.status != 0 {
					w.WriteHeader(test.status)
				}
				_, _ = w.Write([]byte(test.reply))
			})
			parameters := map[string]any{"modelId": modelLocator("gpt-image-1"), "baseUrl": provider.URL, "resource": "image", "operation": "generate"}
			for key, value := range test.parameters {
				parameters[key] = value
			}
			request := engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: binaryStore(t)}
			if test.noStore {
				request.Binaries = nil
			}
			_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters, workflow.NodeInput{}, request)
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "sk-live-secret") {
				t.Fatalf("Execute() = %v, want an error naming %q without the key", err, test.want)
			}
			if got := len(calls()); got != test.wantCalls {
				t.Fatalf("calls = %d, want %d: a misconfigured node spends nothing", got, test.wantCalls)
			}
		})
	}
}

// Speaking a text: the text, voice, format and speed are sent as JSON, and the
// audio answer is stored as one file labelled with its format.
func TestOpenAIAppSpeaksAText(t *testing.T) {
	t.Parallel()

	audio := []byte("ID3\x04fake-mp3-frames")
	provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	})
	store := binaryStore(t)
	output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"modelId": modelLocator("tts-1"), "baseUrl": provider.URL,
		"resource": "audio", "operation": "generate", "input": "Selamat pagi", "voice": "nova", "audioSpeed": "1.5",
		"binaryOutput": "voiceover",
	}, workflow.NodeInput{}, engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	recorded := calls()
	if len(recorded) != 1 || recorded[0].path != "/audio/speech" {
		t.Fatalf("calls = %+v, want one call to the speech endpoint", recorded)
	}
	sent := jsonBody(t, recorded[0])
	want := map[string]any{"model": "tts-1", "input": "Selamat pagi", "voice": "nova", "response_format": "mp3", "speed": 1.5}
	if len(sent) != len(want) {
		t.Errorf("sent %#v, want exactly %#v", sent, want)
	}
	for key, value := range want {
		if sent[key] != value {
			t.Errorf("sent %s = %#v, want %#v", key, sent[key], value)
		}
	}
	item := output[0][0]
	reference, has := item.Binary["voiceover"]
	if !has || !bytes.Equal(readStored(t, store, reference), audio) {
		t.Fatalf("item = %#v, want the audio stored under the chosen field", item)
	}
	if item.JSON["fileName"] != "audio.mp3" || item.JSON["mimeType"] != "audio/mpeg" || item.JSON["fileSize"] != float64(len(audio)) {
		t.Fatalf("item JSON = %#v, want the file described", item.JSON)
	}

	// Left unset, the voice is alloy, the format mp3 and no speed is sent.
	defaults, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("RIFF....WAVE"))
	})
	output, err = runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"modelId": modelLocator("tts-1"), "baseUrl": defaults.URL,
		"resource": "audio", "operation": "generate", "input": "hi", "audioFormat": "WAV",
	}, workflow.NodeInput{}, engine.Request{Credentials: openAICredentialWithURL(defaults.URL), Binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	sent = jsonBody(t, calls()[0])
	if sent["voice"] != "alloy" || sent["response_format"] != "wav" || sent["speed"] != nil {
		t.Fatalf("sent %#v, want alloy, the format lower-cased and no speed", sent)
	}
	if output[0][0].Binary["data"].MediaType != "audio/wav" {
		t.Fatalf("binary = %#v, want the default field labelled as WAV", output[0][0].Binary)
	}
}

func TestOpenAIAppSpeechFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		parameters  map[string]any
		contentType string
		reply       string
		want        string
		wantCalls   int
	}{
		{name: "nothing to say", parameters: map[string]any{"input": " "}, want: "text to speak is empty"},
		{name: "an unknown format", parameters: map[string]any{"input": "x", "audioFormat": "ogg"}, want: "audioFormat \"ogg\""},
		{name: "too fast", parameters: map[string]any{"input": "x", "audioSpeed": float64(5)}, want: "want 0.25 to 4"},
		{name: "too slow", parameters: map[string]any{"input": "x", "audioSpeed": 0.1}, want: "want 0.25 to 4"},
		{name: "a JSON envelope on success", parameters: map[string]any{"input": "x"}, contentType: "application/json; charset=utf-8",
			reply: `{"status":"queued"}`, want: "answered with JSON", wantCalls: 1},
		{name: "an empty answer", parameters: map[string]any{"input": "x"}, contentType: "audio/mpeg", want: "no audio", wantCalls: 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				_, _ = w.Write([]byte(test.reply))
			})
			parameters := map[string]any{"modelId": modelLocator("tts-1"), "baseUrl": provider.URL, "resource": "audio", "operation": "generate"}
			for key, value := range test.parameters {
				parameters[key] = value
			}
			_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters, workflow.NodeInput{},
				engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: binaryStore(t)})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() = %v, want an error naming %q", err, test.want)
			}
			if got := len(calls()); got != test.wantCalls {
				t.Fatalf("calls = %d, want %d", got, test.wantCalls)
			}
		})
	}
}

// Translation goes to its own endpoint, never sends the spoken-language hint
// (the answer is always English), and sends the temperature only when the
// node set one; transcription now sends the temperature too.
func TestOpenAIAppTranslatesAndTranscribesWithTheTemperatureAsked(t *testing.T) {
	t.Parallel()

	type form struct {
		path   string
		fields map[string]string
	}
	var mu sync.Mutex
	var forms []form
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fields := map[string]string{}
		for key, values := range r.MultipartForm.Value {
			fields[key] = values[0]
		}
		mu.Lock()
		forms = append(forms, form{r.URL.Path, fields})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"text":"good morning"}`))
	}))
	defer provider.Close()

	store := binaryStore(t)
	reference, err := store.Put("pagi.mp3", "audio/mpeg", strings.NewReader("ID3"))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}
	run := func(operation string, options map[string]any) workflow.NodeOutput {
		t.Helper()
		parameters := map[string]any{
			"modelId": modelLocator("whisper-1"), "baseUrl": provider.URL,
			"resource": "audio", "operation": operation, "language": "id",
		}
		if options != nil {
			parameters["options"] = options
		}
		output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters, input,
			engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
		if err != nil {
			t.Fatalf("Execute(%s) error = %v", operation, err)
		}
		return output
	}
	output := run("translate", map[string]any{"temperature": 0.3})
	if output[0][0].JSON["text"] != "good morning" {
		t.Fatalf("output = %#v, want the translation under n8n's key", output[0][0].JSON)
	}
	run("translate", nil)
	run("transcribe", map[string]any{"temperature": float64(0)})
	// A temperature set for a chat model, above the speech endpoints' 0 to 1,
	// is left out so the endpoint's default applies rather than a refusal.
	run("transcribe", map[string]any{"temperature": 1.5})

	if len(forms) != 4 {
		t.Fatalf("forms = %+v, want four calls", forms)
	}
	if _, has := forms[3].fields["temperature"]; has {
		t.Errorf("a temperature past the speech range was sent: %+v", forms[3].fields)
	}
	if forms[0].path != "/audio/translations" || forms[0].fields["model"] != "whisper-1" ||
		forms[0].fields["temperature"] != "0.3" || forms[0].fields["response_format"] != "json" {
		t.Errorf("translation form = %+v, want the model, JSON and the temperature", forms[0])
	}
	if _, has := forms[0].fields["language"]; has {
		t.Errorf("translation sent a language hint: %+v", forms[0].fields)
	}
	if _, has := forms[1].fields["temperature"]; has {
		t.Errorf("a temperature was sent though the node set none: %+v", forms[1].fields)
	}
	if forms[2].path != "/audio/transcriptions" || forms[2].fields["language"] != "id" || forms[2].fields["temperature"] != "0" {
		t.Errorf("transcription form = %+v, want the language and the temperature set to zero", forms[2])
	}
}

// The validator accepts the media operations, refuses the literal settings the
// provider would refuse, and leaves an expression to run time.
func TestOpenAIAppValidatesTheMediaOperations(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Lookup(nodes.OpenAIAppNodeType, workflow.V(1))
	validate := func(parameters map[string]any) error {
		parameters["modelId"] = modelLocator("m")
		return definition.Validate(workflow.Node{Parameters: parameters, Credentials: map[string]string{nodes.OpenAICredentialType: "cred"}})
	}
	accepted := []map[string]any{
		{"resource": "image", "operation": "generate", "text": "x"},
		{"resource": "image", "operation": "generate", "text": "x", "imageCount": map[string]any{"mode": "expression", "value": "{{ $json.n }}"}},
		{"resource": "audio", "operation": "generate", "input": "x", "voice": "Onyx", "audioFormat": "flac", "audioSpeed": float64(4)},
		{"resource": "audio", "operation": "generate", "input": "x", "voice": map[string]any{"mode": "expression", "value": "{{ $json.voice }}"}},
		{"resource": "audio", "operation": "translate"},
		{"resource": "audio"},
		{"resource": "image", "text": "x"},
	}
	for _, parameters := range accepted {
		if err := validate(parameters); err != nil {
			t.Errorf("Validate(%v) = %v, want it accepted", parameters, err)
		}
	}
	refused := []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "image", "operation": "generate", "text": "x", "imageCount": float64(0)}, "want 1 to 10"},
		{map[string]any{"resource": "audio", "operation": "generate", "input": "x", "voice": "robot"}, "voice \"robot\""},
		{map[string]any{"resource": "audio", "operation": "generate", "input": "x", "audioFormat": "ogg"}, "audioFormat \"ogg\""},
		{map[string]any{"resource": "audio", "operation": "generate", "input": "x", "audioSpeed": 0.2}, "want 0.25 to 4"},
		{map[string]any{"resource": "image", "operation": "edit"}, "image/edit does not exist"},
		{map[string]any{"resource": "audio", "operation": "dub"}, "audio/dub does not exist"},
	}
	for _, test := range refused {
		if err := validate(test.parameters); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Validate(%v) = %v, want an error naming %q", test.parameters, err, test.want)
		}
	}
}

// Each operation shows the fields it reads and none it ignores; an operation
// left to the resource still shows the input field and the spoken language.
func TestOpenAIAppShowsEachOperationItsOwnFields(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	definition, _ := registry.Get(nodes.OpenAIAppNodeType, workflow.V(1))
	compiled, _ := registry.Lookup(nodes.OpenAIAppNodeType, workflow.V(1))
	visible := func(parameters map[string]any) map[string]bool {
		filled := property.WithDefaults(definition.Parameters, parameters)
		shown := map[string]bool{}
		for _, parameter := range definition.Parameters {
			if property.VisibleProperty(parameter, filled, "1") {
				shown[parameter.Key] = true
			}
		}
		return shown
	}
	tests := []struct {
		parameters      map[string]any
		shown, notShown []string
	}{
		{map[string]any{"resource": "image", "operation": "generate"},
			[]string{"text", "imageCount", "imageSize", "imageQuality", "binaryOutput"}, []string{"binaryInput", "input", "voice", "messages"}},
		{map[string]any{"resource": "image"},
			[]string{"text", "binaryInput"}, []string{"imageCount", "binaryOutput"}},
		{map[string]any{"resource": "audio", "operation": "generate"},
			[]string{"input", "voice", "audioFormat", "audioSpeed", "binaryOutput"}, []string{"binaryInput", "language", "text", "imageSize"}},
		{map[string]any{"resource": "audio", "operation": "translate"},
			[]string{"binaryInput"}, []string{"language", "input", "binaryOutput"}},
		{map[string]any{"resource": "audio"},
			[]string{"binaryInput", "language"}, []string{"input", "binaryOutput"}},
		{map[string]any{"resource": "text"},
			[]string{"messages"}, []string{"binaryInput", "binaryOutput", "input", "imageCount"}},
	}
	for _, test := range tests {
		shown := visible(test.parameters)
		required := map[string]bool{}
		for _, key := range compiled.RequiredFor(test.parameters, workflow.V(1)) {
			required[key] = true
		}
		if test.parameters["operation"] == "generate" && test.parameters["resource"] == "image" && !required["text"] {
			t.Errorf("drawing does not require its prompt: %v", required)
		}
		if test.parameters["operation"] == "generate" && test.parameters["resource"] == "audio" && (!required["input"] || required["text"]) {
			t.Errorf("speaking requires %v, want its text input and not the image prompt", required)
		}
		if test.parameters["operation"] == "translate" && (required["input"] || required["text"]) {
			t.Errorf("translating requires %v, want neither prompt", required)
		}
		for _, key := range test.shown {
			if !shown[key] {
				t.Errorf("%v hides %s, want it shown", test.parameters, key)
			}
		}
		for _, key := range test.notShown {
			if shown[key] {
				t.Errorf("%v shows %s, want it hidden", test.parameters, key)
			}
		}
	}
}

// A provider error that echoes the request's key back is scrubbed before it
// becomes the node's error, for each media endpoint. The runner hands the
// executor its scrubber; the test hands it one that withholds the test key.
func TestOpenAIAppMediaErrorsKeepTheKeyOut(t *testing.T) {
	t.Parallel()

	provider, _ := fakeProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + r.Header.Get("Authorization") + `"}}`))
	})
	store := binaryStore(t)
	reference, err := store.Put("pagi.mp3", "audio/mpeg", strings.NewReader("ID3"))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	audio := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}
	for _, step := range []struct {
		parameters map[string]any
		input      workflow.NodeInput
	}{
		{map[string]any{"resource": "image", "operation": "generate", "text": "a fox"}, workflow.NodeInput{}},
		{map[string]any{"resource": "audio", "operation": "generate", "input": "hello"}, workflow.NodeInput{}},
		{map[string]any{"resource": "audio", "operation": "translate"}, audio},
	} {
		parameters := map[string]any{"modelId": modelLocator("m"), "baseUrl": provider.URL}
		for key, value := range step.parameters {
			parameters[key] = value
		}
		request := engine.Request{
			Credentials: openAICredentialWithURL(provider.URL), Binaries: store,
			ScrubSecrets: func(text string) string { return strings.ReplaceAll(text, "sk-live-secret", "[withheld]") },
		}
		_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters, step.input, request)
		if err == nil || !strings.Contains(err.Error(), "status 401") || !strings.Contains(err.Error(), "[withheld]") ||
			strings.Contains(err.Error(), "sk-live-secret") {
			t.Errorf("%v/%v: Execute() = %v, want the provider's error with the key withheld", step.parameters["resource"], step.parameters["operation"], err)
		}
	}
}

// The key is withheld before an error body is cut to its 500 bytes. Cut
// first, a key that straddles the cut leaves its first part in the error,
// where no exact match finds it again.
func TestOpenAIAppMediaErrorsWithholdAKeyTheCutWouldSplit(t *testing.T) {
	t.Parallel()

	// 480 bytes and "Bearer " put the key's first 13 bytes before the cut.
	padding := strings.Repeat("x", 480)
	failing, _ := fakeProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(padding + r.Header.Get("Authorization") + " and the rest"))
	})
	answeringJSON, _ := fakeProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(padding + r.Header.Get("Authorization") + " and the rest"))
	})
	for _, provider := range []struct {
		name string
		url  string
		want string
	}{
		{"refusal", failing.URL, "status 401"},
		{"JSON instead of audio", answeringJSON.URL, "answered with JSON rather than audio"},
	} {
		parameters := map[string]any{"modelId": modelLocator("m"), "baseUrl": provider.url, "resource": "audio", "operation": "generate", "input": "hello"}
		request := engine.Request{
			Credentials:  openAICredentialWithURL(provider.url),
			Binaries:     binaryStore(t),
			ScrubSecrets: func(text string) string { return strings.ReplaceAll(text, "sk-live-secret", "[withheld]") },
		}
		_, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, parameters, workflow.NodeInput{}, request)
		if err == nil || !strings.Contains(err.Error(), provider.want) {
			t.Fatalf("%s: Execute() error = %v, want %q", provider.name, err, provider.want)
		}
		if strings.Contains(err.Error(), "sk-live") || !strings.Contains(err.Error(), "[withheld]") {
			t.Errorf("%s: Execute() error = %q, want the key withheld whole", provider.name, err)
		}
	}
}
