package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A download joins the item it is for. A step from before puts out the file alone.
func TestAFileAnswerKeepsWhatTheItemHad(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n")
	}))
	t.Cleanup(server.Close)
	store, _ := downloads(t)
	item := workflow.Item{JSON: map[string]any{"sku": "KB-01"}, Binary: map[string]workflow.BinaryRef{"invoice": {ID: "bin_1"}, "data": {ID: "bin_2"}}}

	for name, test := range map[string]struct {
		parameters, settings map[string]any
		fields, files        []string
	}{
		"as a file":        {map[string]any{"responseFormat": "file", "outputPropertyName": "photo"}, nil, []string{"sku"}, []string{"data", "invoice", "photo"}},
		"autodetected":     {nil, nil, []string{"sku"}, []string{"data", "invoice"}},
		"with its headers": {map[string]any{"fullResponse": true}, nil, []string{"headers", "statusCode", "statusMessage"}, []string{"data", "invoice"}},
		"from before":      {nil, map[string]any{workflow.OldResultsSetting: true}, nil, []string{"data"}},
	} {
		parameters := map[string]any{"url": server.URL}
		maps.Copy(parameters, test.parameters)
		ir := httpNode(parameters)
		ir.Settings = test.settings
		output, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := output[0][0]
		if fields, files := slices.Sorted(maps.Keys(got.JSON)), slices.Sorted(maps.Keys(got.Binary)); !slices.Equal(fields, test.fields) || !slices.Equal(files, test.files) {
			t.Errorf("%s: fields %v and files %v, want %v and %v", name, fields, files, test.fields, test.files)
		}
		if name != "as a file" && got.Binary["data"].ID == "bin_2" {
			t.Errorf("%s: data is still the item's own file", name)
		}
	}
	if len(item.Binary) != 2 || item.Binary["data"].ID != "bin_2" {
		t.Errorf("the step before has %v now", item.Binary)
	}
}

// A service may take null for "empty this field", so a field without a value is not
// sent as one. What is null is.
func TestABodyFieldWithoutAValueIsNotSent(t *testing.T) {
	t.Parallel()
	expr := func(template string) map[string]any {
		return map[string]any{"mode": "expression", "value": template}
	}
	fields := map[string]any{"name": "Ada", "phone": expr("{{ $json.phone }}"), "note": expr("{{ $json.note }}"), "greeting": expr("Hi{{ $json.phone }}"), "typed": nil}
	old := map[string]any{workflow.OldResultsSetting: true}
	for name, test := range map[string]struct {
		bodyType       string
		fields         map[string]any
		settings, want map[string]any
	}{
		"json":             {"json", fields, nil, map[string]any{"name": "Ada", "note": nil, "greeting": "Hi", "typed": nil}},
		"json from before": {"json", fields, old, map[string]any{"name": "Ada", "phone": nil, "note": nil, "greeting": "Hi", "typed": nil}},
		"json, none left":  {"json", map[string]any{"phone": expr("{{ $json.phone }}")}, nil, map[string]any{}},
		"form":             {"form", fields, nil, map[string]any{"name": "Ada", "note": "", "greeting": "Hi", "typed": ""}},
		"form from before": {"form", fields, old, map[string]any{"name": "Ada", "phone": "", "note": "", "greeting": "Hi", "typed": ""}},
	} {
		upstream := newRequestRecorder(t)
		ir := httpNode(map[string]any{"method": "POST", "url": upstream.server.URL, "sendBody": true, "bodyType": test.bodyType, "bodyFields": test.fields, "body": `{"left":"over"}`})
		ir.Settings = test.settings
		if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{"note": nil}}}}, engine.Request{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, got := string(upstream.sent()[0].body), map[string]any{}
		if test.bodyType == "json" {
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("%s: %q: %v", name, body, err)
			}
		} else {
			for _, pair := range strings.Split(body, "&") {
				key, value, _ := strings.Cut(pair, "=")
				got[key] = value
			}
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: sent %v, want %v", name, got, test.want)
		}
	}
}
