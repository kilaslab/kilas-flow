package nodes_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
