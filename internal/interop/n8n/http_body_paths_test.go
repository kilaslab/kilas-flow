package n8n_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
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
		"a later row":     {4.2, `"sendBody":true,"bodyParameters":{"parameters":[{"name":"a.b","value":"1"},{"name":"a","value":"2"},{"name":"c.d","value":"3"}]}`, "", `{"a":"2","c":{"d":"3"}}`},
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

// A name with more steps than a body has, or places far down a list, stays as it
// is written, and the JSON of an import stays near the size of its file.
func TestHTTPRowNamesPastAnyBodyStayAsWritten(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]string{
		"many steps":  strings.Repeat("a.", 400) + "b",
		"many places": "a" + strings.Repeat("[99]", 300),
	} {
		imported, _ := importOne(t, "n8n-nodes-base.httpRequest", 4.2,
			`{"method":"POST","url":"https://example.com","sendBody":true,"bodyParameters":{"parameters":[{"name":"`+row+`","value":"1"}]}}`)
		if kept, _ := json.Marshal(imported.Parameters); len(kept) > 3*len(row) || !strings.Contains(string(kept), row) {
			t.Errorf("%s: %d bytes of a name of %d, want the name as it is", name, len(kept), len(row))
		}
	}
	rows := make([]string, 400)
	for index := range rows {
		rows[index] = fmt.Sprintf(`{"name":"r%d[99]","value":"1"}`, index)
	}
	imported, _ := importOne(t, "n8n-nodes-base.httpRequest", 4.2,
		`{"method":"POST","url":"https://example.com","sendBody":true,"bodyParameters":{"parameters":[`+strings.Join(rows, ",")+`]}}`)
	if kept, _ := json.Marshal(imported.Parameters); !strings.Contains(string(kept), "r399[99]") {
		t.Errorf("rows far down many lists became %d bytes, want the names as they are", len(kept))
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
