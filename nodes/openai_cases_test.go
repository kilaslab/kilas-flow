package nodes_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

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
