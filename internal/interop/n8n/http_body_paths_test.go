package n8n_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What an imported HTTP Request sends is compared with what n8n sends for the
// same rows: a body name with dots or brackets is a path from version 4, and a
// query name used twice is a list from version 4.3.
func TestHTTPRowsAreSentAsN8NSendsThem(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version float64
		set     string
		query   string
		body    string
	}{
		"paths": {4.2, `"sendBody":true,"bodyParameters":{"parameters":[
			{"name":"customer.name","value":"={{ $json.name }}"},
			{"name":"customer.note","value":"=Hi {{ $json.text }}, {{ $json.n }}"},
			{"name":"lines[0].id","value":"={{ $json.n }}"},
			{"name":"lines[1].id","value":"fixed {{ text }}"},
			{"name":"tags","value":"={{ $json.tags }}"},
			{"name":"none.here","value":"={{ $json.missing }}"}]}`, "",
			`{"customer":{"name":"Ana \"A\"","note":"Hi a\n\"b\", 3"},"lines":[{"id":3},{"id":"fixed {{ text }}"}],"none":{"here":null},"tags":["x"]}`},
		"plain names":     {4.2, `"sendBody":true,"bodyParameters":{"parameters":[{"name":"a","value":"={{ $json.n }}"}]}`, "", `{"a":3}`},
		"before 4":        {3, `"sendBody":true,"bodyParameters":{"parameters":[{"name":"a.b","value":"1"}]}`, "", `{"a.b":"1"}`},
		"repeated query":  {4.3, `"sendQuery":true,"queryParameters":{"parameters":[{"name":"id","value":"={{ $json.n }}"},{"name":"q","value":"z"},{"name":"id","value":"2"}]}`, "id[0]=3&id[1]=2&q=z", ""},
		"repeated, plain": {4.4, `"sendQuery":true,"queryParameters":{"parameters":[{"name":"id","value":"1"},{"name":"id","value":"2"}]},"options":{"queryParameterArrays":"repeat"}`, "id=1&id=2", ""},
		"before 4.3":      {4.2, `"sendQuery":true,"queryParameters":{"parameters":[{"name":"id","value":"1"},{"name":"id","value":"2"}]}`, "id=2", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var query, body string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent, _ := io.ReadAll(r.Body)
				query, body = r.URL.Query().Encode(), string(sent)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()
			imported, own := importOne(t, "n8n-nodes-base.httpRequest", test.version, `{"method":"POST","url":"`+server.URL+`",`+test.set+`}`)
			if len(own.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", own.Unsupported)
			}
			definition, _ := registry(t).Lookup(imported.Type, imported.TypeVersion)
			policy := safehttp.Policy{AllowPrivateNetworks: true}
			_, err := nodes.NewHTTPExecutor(policy).Execute(context.Background(), workflow.IRNode{
				ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
				Parameters: imported.Parameters, Definition: definition,
			}, workflow.NodeInput{"main": {{JSON: map[string]any{
				"name": `Ana "A"`, "text": "a\n\"b\"", "n": 3.0, "tags": []any{"x"},
			}}}}, engine.Request{})
			if err != nil {
				t.Fatalf("Execute() error = %v, parameters %v", err, imported.Parameters)
			}
			if unescaped := unescapedQuery(t, query); unescaped != test.query {
				t.Errorf("query = %s, want %s", unescaped, test.query)
			}
			if test.body != "" && !sameJSON(t, body, test.body) {
				t.Errorf("body = %s, want %s", body, test.body)
			}
		})
	}
}

func unescapedQuery(t *testing.T, query string) string {
	t.Helper()
	plain, err := url.QueryUnescape(query)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func sameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	var left, right any
	if err := json.Unmarshal([]byte(got), &left); err != nil {
		t.Fatalf("not JSON: %s", got)
	}
	if err := json.Unmarshal([]byte(want), &right); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(left, right)
}
