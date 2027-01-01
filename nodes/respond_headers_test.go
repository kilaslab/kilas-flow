package nodes_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestRespondPublishesARepeatedHeaderInFullAndOnce(t *testing.T) {
	t.Parallel()
	expression := func(template string) map[string]any {
		return map[string]any{"mode": "expression", "value": template}
	}
	for name, test := range map[string]struct {
		configured any
		headers    map[string]any
		repeated   any
	}{
		"one value each": {
			map[string]any{"Set-Cookie": "a=1", "x-id": float64(7)},
			map[string]any{"Set-Cookie": "a=1", "x-id": "7"}, nil,
		},
		"two cookies": {
			map[string]any{"Set-Cookie": []any{"a=1", expression("b={{ $json.token }}")}},
			map[string]any{"Set-Cookie": "b=tok"},
			map[string]any{"Set-Cookie": []any{"a=1", "b=tok"}},
		},
		"two spellings are one name": {
			map[string]any{"Set-Cookie": "a=1", "set-cookie": "b=2"},
			map[string]any{"Set-Cookie": "b=2"},
			map[string]any{"Set-Cookie": []any{"a=1", "b=2"}},
		},
		"a header that is sent once keeps its last row": {
			map[string]any{"Content-Type": []any{"text/plain", "text/csv"}},
			map[string]any{"Content-Type": "text/csv"}, nil,
		},
		"a list from the data is still its text": {
			map[string]any{"X-Ids": expression("{{ $json.ids }}")},
			map[string]any{"X-Ids": "[1,2]"}, nil,
		},
		"a list of cookies from the data is one cookie each": {
			map[string]any{"Set-Cookie": expression("{{ $json.cookies }}")},
			map[string]any{"Set-Cookie": "b=2"},
			map[string]any{"Set-Cookie": []any{"a=1", "b=2"}},
		},
		"a row that comes out as a list is one cookie each, and an empty one none": {
			map[string]any{"Set-Cookie": []any{"first=0", expression("{{ $json.cookies }}"), expression("{{ $json.missing }}"), ""}},
			map[string]any{"Set-Cookie": "b=2"},
			map[string]any{"Set-Cookie": []any{"first=0", "a=1", "b=2"}},
		},
		"a list of numbers or objects is one value": {
			map[string]any{"X-Ids": []any{1.0, 2.0}, "X-Groups": []any{map[string]any{"g": 1.0}, map[string]any{"g": 2.0}}, "X-None": []any{}},
			map[string]any{"X-Ids": "[1,2]", "X-Groups": `[{"g":1},{"g":2}]`, "X-None": "[]"}, nil,
		},
		"a security policy is sent once": {
			map[string]any{"Cross-Origin-Opener-Policy": []any{"unsafe-none", "same-origin"}},
			map[string]any{"Cross-Origin-Opener-Policy": "same-origin"}, nil,
		},
		"no cookie is no header": {
			map[string]any{"Set-Cookie": []any{}, "X-Id": "7"},
			map[string]any{"X-Id": "7"}, nil,
		},
	} {
		detail, err := respondFixture(t, map[string]any{
			"respondWith": "text", "responseBody": "ok", "responseHeaders": test.configured,
		}, []workflow.Item{{JSON: map[string]any{"token": "tok", "ids": []any{1.0, 2.0}, "cookies": []any{"a=1", "b=2"}}}}, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(detail["headers"], any(test.headers)) || !reflect.DeepEqual(detail["repeatedHeaders"], test.repeated) {
			t.Errorf("%s: headers = %#v, repeated = %#v", name, detail["headers"], detail["repeatedHeaders"])
		}
	}
}

func TestARedirectGoesWhereTheNodeSaysUnderAnySpelling(t *testing.T) {
	t.Parallel()
	detail, err := respondFixture(t, map[string]any{
		"respondWith": "redirect", "redirectURL": "https://example.com/next",
		"responseHeaders": map[string]any{"location": "https://example.com/other", "Set-Cookie": []any{"a=1", "b=2"}},
	}, []workflow.Item{{JSON: map[string]any{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"Location": "https://example.com/next", "Set-Cookie": "b=2"}; !reflect.DeepEqual(detail["headers"], any(want)) {
		t.Errorf("headers = %#v, want %#v", detail["headers"], want)
	}
}

// An expression that found nothing was answered as if nobody had set the field: a 200, a
// redirect to nowhere, or the text from before the node was set to JSON.
func TestRespondDoesNotAnswerWithAnotherSettingThanItsOwn(t *testing.T) {
	t.Parallel()
	missing := expr("{{ $json.missing }}")
	for name, test := range map[string]struct {
		parameters map[string]any
		status     float64
		body, err  string
	}{
		"status":                 {map[string]any{"responseCode": missing}, 0, "", "responseCode is an expression that came out empty"},
		"status that is none":    {map[string]any{"responseCode": expr("{{ 'not found' }}")}, 0, "", "responseCode must be a whole number from 200 to 599"},
		"status from the item":   {map[string]any{"responseCode": expr("{{ $json.code }}"), "respondWith": "noData"}, 404, "", ""},
		"status left blank":      {map[string]any{"responseCode": "", "respondWith": "noData"}, 200, "", ""},
		"redirect to nowhere":    {map[string]any{"respondWith": "redirect", "redirectURL": missing}, 0, "", "redirectURL is an expression that came out empty"},
		"redirect from the form": {map[string]any{"respondWith": "redirect", "redirectURL": "https://example.com", "responseCode": 200.0}, 307, "", ""},
		"redirect with its own":  {map[string]any{"respondWith": "redirect", "redirectURL": "https://example.com", "responseCode": 303.0}, 303, "", ""},
		"JSON beside old text":   {map[string]any{"respondWith": "json", "responseBodyJSON": missing, "responseBody": "draft"}, 200, "", ""},
		"JSON in the old field":  {map[string]any{"respondWith": "json", "responseBodyJSON": "", "responseBody": `{"a":1}`}, 200, `{"a":1}`, ""},
	} {
		detail, err := respondFixture(t, test.parameters, []workflow.Item{{JSON: map[string]any{"code": 404.0}}}, nil)
		if test.err != "" {
			if err == nil || !strings.Contains(err.Error(), test.err) {
				t.Errorf("%s: error = %v, want %q", name, err, test.err)
			}
			continue
		}
		if err != nil || detail["statusCode"] != test.status || detail["body"] != test.body {
			t.Errorf("%s: %v %v, want %v with the body %q", name, detail, err, test.status, test.body)
		}
	}
}

func TestRespondRefusesAnAnswerThatWouldGoOutAsAnother(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		refused    string
	}{
		"status in words":   {map[string]any{"responseCode": "ok"}, "responseCode must be"},
		"status of 102":     {map[string]any{"responseCode": 102.0}, "responseCode must be"},
		"status of 201.5":   {map[string]any{"responseCode": 201.5}, "responseCode must be"},
		"status of 0":       {map[string]any{"responseCode": 0.0}, ""},
		"JSON that is none": {map[string]any{"respondWith": "json", "responseBodyJSON": `{"ok": true,}`}, "responseBodyJSON is not valid JSON"},
		"JSON":              {map[string]any{"respondWith": "json", "responseBodyJSON": `{"ok": true}`}, ""},
		"JSON, computed":    {map[string]any{"respondWith": "json", "responseBodyJSON": expr(`{"ok": {{ $json.ok }} }`)}, ""},
		"text":              {map[string]any{"respondWith": "text", "responseBodyJSON": `{"ok": true,}`}, ""},
	} {
		document := wired([]workflow.Node{plainNode("start", "kilasflow.webhook", map[string]any{"path": "a"}), plainNode("answer", nodes.RespondNodeType, test.parameters)}, "start>answer")
		_, err := workflow.Compile(document, registry)
		if (err == nil) != (test.refused == "") || err != nil && !strings.Contains(err.Error(), test.refused) {
			t.Errorf("%s: a new workflow: %v, want %q", name, err, test.refused)
		}
		if _, err := workflow.CompileAdmitted(document, registry); err != nil {
			t.Errorf("%s: an active workflow: %v", name, err)
		}
	}
}
