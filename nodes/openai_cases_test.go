package nodes_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// appCase is one run of a provider app node against a provider that answers
// every completion with reply.
type appCase struct {
	gemini     bool
	parameters map[string]any
	input      workflow.NodeInput
	store      engine.BinaryStore
	reply      string
}

func (test appCase) run(t *testing.T) ([]workflow.Item, []map[string]any, error) {
	t.Helper()
	provider, calls := fakeProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, test.reply)
	})
	nodeType, credentialType, credential := nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, openAICredentialWithURL(provider.URL)
	parameters := map[string]any{"modelId": modelLocator("gpt-4.1-mini"), "baseUrl": provider.URL}
	if test.gemini {
		nodeType, credentialType, credential = nodes.GoogleGeminiAppNodeType, nodes.GoogleGeminiCredentialType, geminiCredential()
		parameters["modelId"] = modelLocator("models/gemini-2.5-flash")
	}
	for key, value := range test.parameters {
		parameters[key] = value
	}
	if test.input == nil {
		test.input = workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	}
	output, err := runAppNode(t, nodeType, credentialType, parameters, test.input, engine.Request{Credentials: credential, Binaries: test.store})
	var bodies []map[string]any
	for _, call := range calls() {
		if strings.HasPrefix(call.contentType, "application/json") {
			bodies = append(bodies, jsonBody(t, call))
		}
	}
	if err != nil {
		return nil, bodies, err
	}
	return output[0], bodies, nil
}

func appMessages(rows ...any) map[string]any { return map[string]any{"messageValues": rows} }

func said(role, content string) map[string]any {
	return map[string]any{"role": role, "content": content}
}

// finished is a completion with this text and finish reason.
func finished(text, reason string) string {
	content, _ := json.Marshal(text)
	return fmt.Sprintf(`{"choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":%q}]}`, content, reason)
}

// at reads a path such as output.0.content.0.text in a value.
func at(value any, path string) any {
	for _, step := range strings.Split(path, ".") {
		switch typed := value.(type) {
		case map[string]any:
			value = typed[step]
		case []any:
			var index int
			if _, err := fmt.Sscan(step, &index); err != nil || index >= len(typed) {
				return nil
			}
			value = typed[index]
		default:
			return nil
		}
	}
	return value
}

// Steps made in n8n read the answer where the provider's own API has it: the
// Responses API's list of messages, or a Gemini candidate's parts.
func TestAppNodesWriteTheAnswerWhereTheProvidersAPIHasIt(t *testing.T) {
	t.Parallel()
	text := appMessages(said("user", "Ada stok kopi?"))
	picture := map[string]any{"resource": "image", "operation": "analyze", "text": "Apa ini?", "imageUrls": "https://toko.example/a.png"}
	with := func(parameters map[string]any, more map[string]any) map[string]any {
		merged := map[string]any{}
		for _, part := range []map[string]any{parameters, more} {
			for key, value := range part {
				merged[key] = value
			}
		}
		return merged
	}
	for name, test := range map[string]struct {
		gemini     bool
		parameters map[string]any
		reply      string
		want       map[string]any
	}{
		"a message as the Responses API": {false, map[string]any{"messages": text, "answerAs": "output"}, finished("Ada 12", "stop"),
			map[string]any{"output.0.content.0.text": "Ada 12", "output.0.type": "message", "output.0.role": "assistant", "output.0.status": "completed",
				"output.0.content.0.type": "output_text", "content": "Ada 12"}},
		"its JSON is parsed there": {false, map[string]any{"messages": text, "answerAs": "output", "jsonOutput": true}, finished(`{"stok":12}`, "stop"),
			map[string]any{"output.0.content.0.text.stok": 12.0}},
		"text that is no JSON stays text": {false, map[string]any{"messages": text, "answerAs": "output", "jsonOutput": true}, finished(`{"stok":`, "length"),
			map[string]any{"output.0.content.0.text": `{"stok":`, "output.0.status": "incomplete"}},
		"a picture as the list's entries": {false, with(picture, map[string]any{"answerAs": "entries"}), finished("Kopi", "stop"),
			map[string]any{"0.content.0.text": "Kopi", "content": "Kopi"}},
		"a picture as a choice": {false, with(picture, map[string]any{"answerAs": "choices"}), finished("Kopi", "stop"),
			map[string]any{"choices.0.message.content": "Kopi", "choices.0.finish_reason": "stop"}},
		"Gemini's parts": {true, map[string]any{"messages": text, "answerAs": "parts"}, finished("Ada 12", "stop"),
			map[string]any{"content.parts.0.text": "Ada 12", "content.role": "model", "finishReason": "STOP", "mergedResponse": "Ada 12"}},
		"Gemini's JSON stays text": {true, map[string]any{"messages": text, "answerAs": "parts", "jsonOutput": true}, finished(`{"stok":12}`, "stop"),
			map[string]any{"content.parts.0.text": `{"stok":12}`, "output.stok": 12.0}},
		"Gemini's candidates": {true, map[string]any{"messages": text, "answerAs": "candidates"}, finished("Ada", "length"),
			map[string]any{"candidates.0.content.parts.0.text": "Ada", "candidates.0.finishReason": "MAX_TOKENS", "content": "Ada"}},
		"Gemini's text alone": {true, map[string]any{"messages": text}, finished("Ada 12", "stop"),
			map[string]any{"content": "Ada 12", "candidates": nil, "mergedResponse": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			items, _, err := appCase{gemini: test.gemini, parameters: test.parameters, reply: test.reply}.run(t)
			if err != nil {
				t.Fatal(err)
			}
			for path, want := range test.want {
				if got := at(items[0].JSON, path); !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v, in %#v", path, got, want, items[0].JSON)
				}
			}
		})
	}
}

// What a message asks of the model goes out in the words of the chat
// completions API, and what nobody set does not go out.
func TestOpenAIAppSendsWhatAMessageAsks(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"type": "object", "properties": map[string]any{"kota": map[string]any{"type": "string"}}, "required": []any{"kota"}, "additionalProperties": false}
	written := `{"type":"object","properties":{"kota":{"type":"string"}},"required":["kota"],"additionalProperties":false}`
	for name, test := range map[string]struct {
		parameters map[string]any
		want       map[string]any
	}{
		"nothing more": {nil, map[string]any{"response_format": nil, "reasoning_effort": nil, "temperature": nil, "max_tokens": nil}},
		"JSON without a schema": {map[string]any{"jsonOutput": true, "jsonSchema": " "},
			map[string]any{"response_format": map[string]any{"type": "json_object"}}},
		"a schema as text": {map[string]any{"jsonOutput": true, "jsonSchema": written},
			map[string]any{"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "schema": schema}}}},
		"a strict schema as an object": {map[string]any{"jsonOutput": true, "jsonSchema": schema, "jsonSchemaStrict": true},
			map[string]any{"response_format": map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "schema": schema, "strict": true}}}},
		"a schema left from a JSON answer": {map[string]any{"jsonOutput": false, "jsonSchema": written}, map[string]any{"response_format": nil}},
		"options": {map[string]any{"options": map[string]any{"reasoningEffort": "low", "temperature": 0.0, "topP": 0.5, "maxTokens": 90.0}},
			map[string]any{"reasoning_effort": "low", "temperature": 0.0, "top_p": 0.5, "max_tokens": 90.0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parameters := map[string]any{"messages": appMessages(said("user", "Kota mana?"))}
			for key, value := range test.parameters {
				parameters[key] = value
			}
			_, bodies, err := appCase{parameters: parameters, reply: finished(`{"kota":"Solo"}`, "stop")}.run(t)
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range test.want {
				if got := bodies[0][key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
		})
	}
}

// A schema that is none is refused before anything is asked.
func TestOpenAIAppRefusesASchemaThatIsNone(t *testing.T) {
	t.Parallel()
	for written, want := range map[string]string{`{"type":`: "jsonSchema is not valid JSON", `["a"]`: "jsonSchema must be a JSON object"} {
		parameters := map[string]any{"messages": appMessages(said("user", "x")), "jsonOutput": true, "jsonSchema": written}
		if _, bodies, err := (appCase{parameters: parameters, reply: finished("{}", "stop")}).run(t); err == nil || !strings.Contains(err.Error(), want) || len(bodies) != 0 {
			t.Errorf("%s: %v after %d requests, want %q", written, err, len(bodies), want)
		}
		definition, _ := aiRegistry(t).Lookup(nodes.OpenAIAppNodeType, workflow.V(1))
		parameters["modelId"] = modelLocator("gpt-4.1-mini")
		err := definition.Validate(workflow.Node{Parameters: parameters, Credentials: map[string]string{nodes.OpenAICredentialType: "c"}})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("saved %s: %v, want %q", written, err, want)
		}
	}
}

// Several pictures go in one question, each from a field of its own, in the
// order that they are named in.
func TestOpenAIAppReadsSeveralPicturesOfOneItem(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	held := map[string]workflow.BinaryRef{}
	for key, media := range map[string]string{"depan": "image/png", "belakang": "image/jpeg", "a, b": "image/webp"} {
		reference, err := store.Put(key, media, bytes.NewReader(pngBytes))
		if err != nil {
			t.Fatal(err)
		}
		held[key] = reference
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: held}}}
	for named, want := range map[string][]string{
		" belakang , depan ,": {"image/jpeg", "image/png"},
		"depan":               {"image/png"},
		"a, b":                {"image/webp"},
	} {
		_, bodies, err := appCase{store: store, input: input, reply: finished("ok", "stop"),
			parameters: map[string]any{"resource": "image", "operation": "analyze", "text": "Bandingkan", "binaryInput": named}}.run(t)
		if err != nil {
			t.Errorf("%q: %v", named, err)
			continue
		}
		parts, _ := at(bodies[0], "messages.0.content").([]any)
		if len(parts) != len(want)+1 {
			t.Errorf("%q: %d parts, want the question and %d pictures", named, len(parts), len(want))
			continue
		}
		for index, media := range want {
			if address, _ := at(parts[index+1], "image_url.url").(string); !strings.HasPrefix(address, "data:"+media+";base64,") {
				t.Errorf("%q: picture %d is %.40q, want %s", named, index+1, address, media)
			}
		}
	}
	if _, bodies, err := (appCase{store: store, input: input, parameters: map[string]any{
		"resource": "image", "operation": "analyze", "text": "x", "binaryInput": "depan, samping",
	}}).run(t); err == nil || !strings.Contains(err.Error(), `"samping"`) || len(bodies) != 0 {
		t.Errorf("a missing field: %v after %d requests, want it named and nothing asked", err, len(bodies))
	}
}

// Addresses may have spaces around them, and an empty one between two commas
// is no picture. A question of spaces is none.
func TestOpenAIAppReadsTheAddressesAndTheQuestion(t *testing.T) {
	t.Parallel()
	_, bodies, err := appCase{reply: finished("ok", "stop"), parameters: map[string]any{
		"resource": "image", "operation": "analyze", "text": "Apa ini?", "imageUrls": " https://toko.example/a.png ,, https://toko.example/b.png ",
		"options": map[string]any{"maxTokens": 120.0},
	}}.run(t)
	if err != nil {
		t.Fatal(err)
	}
	parts, _ := at(bodies[0], "messages.0.content").([]any)
	if len(parts) != 3 || at(parts[1], "image_url.url") != "https://toko.example/a.png" || at(parts[2], "image_url.url") != "https://toko.example/b.png" ||
		bodies[0]["max_tokens"] != 120.0 {
		t.Errorf("sent %#v, want both addresses and the limit", bodies[0])
	}
	for name, parameters := range map[string]map[string]any{
		"picture":  {"resource": "image", "operation": "analyze", "text": " \n ", "imageUrls": "https://toko.example/a.png"},
		"messages": {"messages": appMessages(said("system", "  "), said("user", "\t"))},
	} {
		if _, bodies, err := (appCase{parameters: parameters}).run(t); err == nil || !strings.Contains(err.Error(), "empty") || len(bodies) != 0 {
			t.Errorf("%s: %v after %d requests, want nothing asked", name, err, len(bodies))
		}
	}
}

// The speech endpoints read the sound of a video, and a recording may come
// with a type that says neither.
func TestOpenAIAppTranscribesRecordingsOfEveryKind(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	for _, test := range []struct{ media, name, sent string }{
		{"video/mp4", "rapat.mp4", "rapat.mp4"},
		{"video/mp4", "", "audio.mp4"},
		{"video/webm; codecs=vp9", "layar", "layar.webm"},
		{"application/ogg", "suara", "suara.ogg"},
		{"application/octet-stream", "telepon.wav", "telepon.wav"},
		{"audio/mpeg", "pagi", "pagi.mp3"},
		{"application/pdf", "nota.pdf", ""},
		{"image/png", "foto.png", ""},
		{"text/plain", "catatan.txt", ""},
	} {
		reference, err := store.Put("x", test.media, strings.NewReader("\x00\x01\x02"))
		if err != nil {
			t.Fatal(err)
		}
		reference.MediaType, reference.FileName = test.media, test.name
		sent := ""
		provider, _ := fakeProvider(t, func(w http.ResponseWriter, r *http.Request) {
			if _, header, err := r.FormFile("file"); err == nil {
				sent = header.Filename
			}
			_, _ = io.WriteString(w, `{"text":"selamat pagi"}`)
		})
		output, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType,
			map[string]any{"modelId": modelLocator("whisper-1"), "baseUrl": provider.URL, "resource": "audio", "operation": "transcribe"},
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}},
			engine.Request{Credentials: openAICredentialWithURL(provider.URL), Binaries: store})
		switch {
		case test.sent == "":
			if err == nil || !strings.Contains(err.Error(), "rather than audio") || sent != "" {
				t.Errorf("%s: %v, sent as %q, want it refused", test.media, err, sent)
			}
		case err != nil || sent != test.sent || output[0][0].JSON["text"] != "selamat pagi":
			t.Errorf("%s %q: %v, sent as %q, want %q", test.media, test.name, err, sent, test.sent)
		}
	}
}

// Gemini may answer 200 with nothing in it, and says why where it can.
func TestGeminiAppSaysWhyThereIsNoAnswer(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ reply, want string }{
		"no choices":          {`{"object":"chat.completion","model":"gemini-2.5-flash"}`, "no choices"},
		"an empty list":       {`{"choices":[]}`, "no choices"},
		"a stopped answer":    {finished("", "content_filter: PROHIBITED_CONTENT"), "content filter"},
		"thinking took it":    {finished("", "length"), "Maximum number of tokens"},
		"an error inside 200": {`{"error":{"code":400,"message":"Model is overloaded","status":"UNAVAILABLE"}}`, "Model is overloaded"},
	} {
		if _, _, err := (appCase{gemini: true, reply: test.reply, parameters: map[string]any{"messages": appMessages(said("user", "x"))}}).run(t); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}

// The system's words, the assistant's and the user's go out in order, and the
// list prefix of a model's name does not.
func TestGeminiAppSendsTheWholeConversation(t *testing.T) {
	t.Parallel()
	_, bodies, err := appCase{gemini: true, reply: finished("ok", "stop"), parameters: map[string]any{
		"messages": appMessages(said("system", "Jawab singkat"), said("user", "Halo"), said("user", "  "), said("assistant", "Hai"), said("user", "Stok?")),
		"options":  map[string]any{"maxTokens": 300.0, "temperature": 0.3, "topP": 0.9, "reasoningEffort": "none"},
	}}.run(t)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{said("system", "Jawab singkat"), said("user", "Halo"), said("assistant", "Hai"), said("user", "Stok?")}
	if body := bodies[0]; body["model"] != "gemini-2.5-flash" || !reflect.DeepEqual(body["messages"], want) ||
		body["max_tokens"] != 300.0 || body["temperature"] != 0.3 || body["top_p"] != 0.9 || body["reasoning_effort"] != "none" {
		t.Errorf("sent %#v", body)
	}
}

// A step with tools asks every model call for the schema and the effort, and
// writes the last answer where the step asks for it.
func TestOpenAIAppHoldsAToolLoopToItsSchema(t *testing.T) {
	t.Parallel()
	provider := &toolLoopProvider{answers: []string{calculatorCall("call_1", "6 * 7"), finished(`{"jumlah":42}`, "stop")}}
	server := httptest.NewServer(http.HandlerFunc(provider.serve))
	t.Cleanup(server.Close)
	run, err := runOpenAIToolsDocument(t, openAIToolsDocument(server.URL, map[string]any{
		"jsonOutput": true, "jsonSchema": `{"type":"object"}`, "answerAs": "output", "options": map[string]any{"reasoningEffort": "high"},
	}), server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	for index, body := range provider.requests() {
		if at(body, "response_format.json_schema.schema.type") != "object" || body["reasoning_effort"] != "high" {
			t.Errorf("call %d asked for %#v, effort %v", index+1, body["response_format"], body["reasoning_effort"])
		}
	}
	if got := at(run.Output[0][0].JSON, "output.0.content.0.text.jumlah"); got != 42.0 || len(provider.requests()) != 2 {
		t.Errorf("output = %#v after %d calls", run.Output[0][0].JSON, len(provider.requests()))
	}
}
