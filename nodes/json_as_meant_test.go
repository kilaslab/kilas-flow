package nodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What Edit Fields makes of a JSON body that is not quite JSON, and that one
// that is JSON is read as it always was.
func TestSetJSONBodyIsReadAsMeant(t *testing.T) {
	t.Parallel()
	item := map[string]any{
		"name": "Ana", "said": "one\n\"two\" \\ three", "n": 3.0, "yes": true,
		"order": map[string]any{"id": 7.0, "note": "it's"}, "tags": []any{"a", "b"},
		"answer": "```json\n{\"ok\": true,}\n```", "list": `[1,2]`,
	}
	for name, test := range map[string]struct{ body, want string }{
		"an object and a list":      {`{ "o": {{ $json.order }}, "l": {{ $json.tags }} }`, `{"l":["a","b"],"o":{"id":7,"note":"it's"}}`},
		"a line break and quotes":   {`{"text": "{{ $json.said }}", "n": {{ $json.n }}}`, `{"n":3,"text":"one\n\"two\" \\ three"}`},
		"beside escaped text":       {`{"a": "{{ JSON.stringify($json.said).slice(1,-1) }}", "b": "{{ $json.said }}"}`, `{"a":"one\n\"two\" \\ three","b":"one\n\"two\" \\ three"}`},
		"text without quotes":       {`{"name": {{ $json.name }}, "l": {{ $json.list }}}`, `{"l":[1,2],"name":"Ana"}`},
		"nothing there":             {`{"a": {{ $json.gone }}, "b": {{ $json.yes }}, "o": {{ $json.order }}}`, `{"a":null,"b":true,"o":{"id":7,"note":"it's"}}`},
		"a comma too many":          {`{"a": "{{ $json.name }}", "l": [1, 2, ], }`, `{"a":"Ana","l":[1,2]}`},
		"names without quotes":      {`{ first_name: "{{ $json.name }}", $n1 : 1e3, c: true, d: undefined }`, `{"$n1":1000,"c":true,"d":null,"first_name":"Ana"}`},
		"single quotes":             {`{ 'a': 'say "{{ $json.name }}", it\'s', "b": "it's" }`, `{"a":"say \"Ana\", it's","b":"it's"}`},
		"a line break as written":   {"{ \"a\": \"one\ntwo\", \"b\": \"x, }\" }", `{"a":"one\ntwo","b":"x, }"}`},
		"a model's answer":          {`{{ $json.answer }}`, `{"ok":true}`},
		"a list inside quotes":      {`{"a": "{{ $json.tags }}", }`, ``},
		"JSON already, backslashes": {`{"a": "{{ 'x\\ny' }}"}`, `{"a":"x\ny"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			set := func(body string) map[string]any {
				t.Helper()
				output, err := executeSet(context.Background(), workflow.IRNode{ID: "s", Name: "S", Parameters: map[string]any{
					"mode": "raw", "include": "none", "jsonOutput": map[string]any{"mode": "expression", "value": body},
				}}, workflow.NodeInput{"main": {{JSON: item}}}, engine.Request{})
				if err != nil {
					t.Fatalf("executeSet() error = %v", err)
				}
				return output[0][0].JSON
			}
			got, _ := json.Marshal(set(test.body))
			if test.want == "" {
				// The same as where the text around it is JSON.
				plain, _ := json.Marshal(set(strings.Replace(test.body, ", }", "}", 1)))
				test.want = string(plain)
			}
			if string(got) != test.want {
				t.Errorf("item = %s, want %s", got, test.want)
			}
		})
	}
}

func TestSetJSONBodyThatMeansNothingStillFails(t *testing.T) {
	t.Parallel()
	for _, body := range []any{
		`{"a": }`, `{"a": 1`, `[1,2]`, `hello`, `{"a": hello}`,
		map[string]any{"mode": "expression", "value": `{"a": "{{ $json.name }}`},
		map[string]any{"mode": "expression", "value": `{{ $json.name }}`},
	} {
		output, err := executeSet(context.Background(), workflow.IRNode{ID: "s", Name: "S", Parameters: map[string]any{
			"mode": "raw", "include": "none", "jsonOutput": body,
		}}, workflow.NodeInput{"main": {{JSON: map[string]any{"name": "Ana"}}}}, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), "the JSON body is not a valid object") {
			t.Errorf("%v: output %v, error %v, want it refused", body, output, err)
		}
	}
}
