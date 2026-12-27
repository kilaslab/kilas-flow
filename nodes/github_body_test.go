package nodes_test

import (
	"encoding/base64"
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

// A commit's file is not encoded with the rest of the request. What GitHub gets is the
// same JSON all the same, also when it sends the write on to another address.
func TestAGitHubCommitSendsItsFileWhole(t *testing.T) {
	t.Parallel()
	const moved = "/moved"
	var seen []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		fields := map[string]any{}
		if err != nil || int64(len(body)) != r.ContentLength || json.Unmarshal(body, &fields) != nil {
			t.Errorf("%s %s sent %d bytes of %d, %v: %.200s", r.Method, r.URL.Path, len(body), r.ContentLength, err, body)
		}
		seen = append(seen, fields)
		if r.URL.Path != moved {
			w.Header().Set("Location", moved)
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, `{"content":{"sha":"1"}}`)
	}))
	t.Cleanup(server.Close)
	store := binaryStore(t)
	for name, contents := range map[string]string{"empty": "", "one byte": "\x00", "text": "line \"one\" <&>\n", "large": strings.Repeat("\xff\x00 no text", 100_000)} {
		for _, binary := range []bool{false, true} {
			parameters := map[string]any{"resource": "file", "operation": "create", "owner": "octo", "repository": "hello", "filePath": "a.bin",
				"commitMessage": "say \"hi\"", "additionalParameters": map[string]any{"branch": map[string]any{"branch": "dev"}}}
			item := workflow.Item{JSON: map[string]any{}}
			if parameters["binaryData"] = binary; binary {
				reference, err := store.Put("a.bin", "application/octet-stream", strings.NewReader(contents))
				if err != nil {
					t.Fatal(err)
				}
				item.Binary = map[string]workflow.BinaryRef{"data": reference}
			} else {
				parameters["fileContent"] = contents
			}
			seen = nil
			if _, err := nodes.NewGitHubExecutor(allowing(server)).Execute(t.Context(), ghIR(parameters), workflow.NodeInput{"main": {item}},
				engine.Request{Credentials: ghCredentials(server.URL), Binaries: store}); err != nil {
				t.Errorf("%s, binary %v: %v", name, binary, err)
				continue
			}
			want := map[string]any{"message": "say \"hi\"", "branch": "dev", "content": base64.StdEncoding.EncodeToString([]byte(contents))}
			if len(seen) != 2 || !reflect.DeepEqual(seen[0], want) || !reflect.DeepEqual(seen[1], want) {
				t.Errorf("%s, binary %v: GitHub got %.300s", name, binary, fmt.Sprint(seen))
			}
		}
	}
}
