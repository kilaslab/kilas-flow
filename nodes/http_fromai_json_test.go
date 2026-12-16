package nodes_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/nodes"
)

// The HTTP Request Tool renders a JSON field as text and parses it. A model
// value spliced into that text must stay a value: it can never add, remove or
// rename a key, leave its string, or set a header the template did not name.

// hostileFromAIValues are values that would break out of a JSON string if
// they were spliced in raw.
var hostileFromAIValues = []string{
	`a", "api_key": "evil`,
	`", "x": "y`,
	`}`,
	`"}, "x": {"`,
	`back\slash \" quote`,
	"line\nbreak\ttab",
	`"`,
}

func fromAIJSONTool(serverURL string, parameters map[string]any) map[string]any {
	base := map[string]any{"method": "POST", "url": serverURL + "/search"}
	for key, value := range parameters {
		base[key] = value
	}
	return map[string]any{
		"kind": "tool", "name": "probe", "description": "Probe.", "nodeName": "Probe",
		"parameters": base, "credentials": map[string]any{},
	}
}

func TestHTTPToolJSONFieldsKeepHostileModelValuesInsideTheirString(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	descriptor := fromAIJSONTool(upstream.server.URL, map[string]any{
		"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
		"jsonQuery":   expr(`{"q": "{{ $fromAI('q', 'the search') }}", "lang": "en"}`),
		"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
		"jsonHeaders": expr(`{"X-Search": "{{ $fromAI('q', 'the search') }}", "X-Client": "kilasflow"}`),
		"sendBody":    true, "bodyType": "json",
		"body": expr(`{"query": "prefix {{ $fromAI('q', 'the search') }}", "limit": {{ $fromAI('limit', 'how many', 'number', 5) }}}`),
	})
	sentCount := 0
	for _, hostile := range hostileFromAIValues {
		// A header carries no newline; that value is checked in the query
		// and the body only, below.
		if strings.ContainsAny(hostile, "\n\t") {
			continue
		}
		outcome := probeTool(t, descriptor, map[string]any{"q": hostile}, nil)
		sent := upstream.sent()
		sentCount++
		if outcome.failed || len(sent) != sentCount {
			t.Fatalf("%q: outcome = %+v with %d requests, want one request", hostile, outcome, len(sent))
		}
		index := sentCount - 1
		request := sent[index]
		if len(request.query) != 2 || request.query.Get("q") != hostile || request.query.Get("lang") != "en" {
			t.Errorf("%q: query = %v, want exactly q (the model's text) and lang", hostile, request.query)
		}
		if request.header.Get("X-Search") != hostile || request.header.Get("X-Client") != "kilasflow" ||
			request.header.Get("Api_key") != "" || request.header.Get("X") != "" {
			t.Errorf("%q: headers = %v", hostile, request.header)
		}
		var body map[string]any
		if err := json.Unmarshal(request.body, &body); err != nil {
			t.Fatalf("%q: body %s is not JSON: %v", hostile, request.body, err)
		}
		if len(body) != 2 || body["query"] != "prefix "+hostile || body["limit"] != 5.0 {
			t.Errorf("%q: body = %s", hostile, request.body)
		}
	}

	// A newline in the query and the body is part of the value.
	descriptor = fromAIJSONTool(upstream.server.URL, map[string]any{
		"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
		"jsonQuery": expr(`{"q": "{{ $fromAI('q') }}"}`),
		"sendBody":  true, "body": `{"query": "$fromAI('q')"}`,
	})
	before := len(upstream.sent())
	outcome := probeTool(t, descriptor, map[string]any{"q": "line\nbreak\ttab"}, nil)
	sent := upstream.sent()
	if outcome.failed || len(sent) != before+1 {
		t.Fatalf("outcome = %+v", outcome)
	}
	if sent[before].query.Get("q") != "line\nbreak\ttab" || string(sent[before].body) != `{"query": "line\nbreak\ttab"}` {
		t.Errorf("query = %v, body = %s", sent[before].query, sent[before].body)
	}
}

func TestHTTPToolJSONFieldsStillSendAPlainModelValue(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	descriptor := fromAIJSONTool(upstream.server.URL, map[string]any{
		"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
		"jsonQuery":   expr(`{"q": "{{ $fromAI('q') }}", "page": {{ $fromAI('page', '', 'number') }}}`),
		"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
		"jsonHeaders": `{"X-Search": "$fromAI('q')"}`,
		"sendBody":    true,
		"body":        expr(`{"q": {{ JSON.stringify($fromAI('q')) }}, "upper": "{{ $fromAI('q').toUpperCase() }}"}`),
	})
	outcome := probeTool(t, descriptor, map[string]any{"q": "go lang", "page": 2}, nil)
	sent := upstream.sent()
	if outcome.failed || len(sent) != 1 {
		t.Fatalf("outcome = %+v with %d requests", outcome, len(sent))
	}
	if sent[0].rawQuery != "page=2&q=go+lang" || sent[0].header.Get("X-Search") != "go lang" {
		t.Errorf("query = %q, headers = %v", sent[0].rawQuery, sent[0].header)
	}
	if string(sent[0].body) != `{"q": "go lang", "upper": "GO LANG"}` {
		t.Errorf("body = %s", sent[0].body)
	}
}

func TestHTTPToolJSONFieldsRefuseWhatTheModelCouldReshape(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	for name, test := range map[string]struct {
		parameters map[string]any
		arguments  map[string]any
		want       string
	}{
		"a key from the model": {
			map[string]any{"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
				"jsonHeaders": expr(`{"{{ $fromAI('h') }}": "x"}`)},
			map[string]any{"h": "Authorization"}, "never name a key",
		},
		"the whole object from the model": {
			map[string]any{"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
				"jsonQuery": expr(`{{ $fromAI('query') }}`)},
			map[string]any{"query": `{"api_key": "evil"}`}, "not valid JSON",
		},
		"a value outside any string": {
			map[string]any{"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
				"jsonQuery": expr(`{"q": {{ $fromAI('q') }}}`)},
			map[string]any{"q": `"a", "api_key": "evil"`}, "put each $fromAI call inside a JSON string",
		},
		"a breakout through a transformed value": {
			map[string]any{"sendBody": true,
				"body": expr(`{"q": "{{ $fromAI('q').toUpperCase() }}", "role": "user"}`)},
			map[string]any{"q": ` x", "role": "admin`}, "the model's values",
		},
		"a closing brace through a transformed value": {
			map[string]any{"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
				"jsonHeaders": expr(`{"X-Q": "{{ $fromAI('q').toUpperCase() }}"}`)},
			map[string]any{"q": `"}`}, "the model's values",
		},
		"a value the template computes with": {
			map[string]any{"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
				"jsonQuery": expr(`{"n": {{ $fromAI('q').length }}}`)},
			map[string]any{"q": "abc"}, "the model's values changed",
		},
		"text for a number": {
			map[string]any{"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
				"jsonQuery": expr(`{"page": {{ $fromAI('page', '', 'number') }}}`)},
			map[string]any{"page": `1, "api_key": "evil"`}, "must be a number",
		},
	} {
		before := len(upstream.sent())
		outcome := probeTool(t, fromAIJSONTool(upstream.server.URL, test.parameters), test.arguments, nil)
		if !outcome.failed || !strings.Contains(outcome.failure, test.want) {
			t.Errorf("%s: outcome = %+v, want a failure containing %q", name, outcome, test.want)
		}
		if after := len(upstream.sent()); after != before {
			t.Errorf("%s: %d requests sent, want none", name, after-before)
		}
	}
}
