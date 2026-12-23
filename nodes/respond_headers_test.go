package nodes_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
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
