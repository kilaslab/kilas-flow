package webhook

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAHeaderIsSentTwiceUnlessItHoldsOneValue(t *testing.T) {
	t.Parallel()
	for name, once := range map[string]bool{
		"Set-Cookie": false, "set-cookie": false, "Link": false, "Vary": false, "X-Anything": false,
		"Content-Type": true, "content-type": true, "CONTENT-LENGTH": true, "Location": true, "ETag": true,
		"Access-Control-Allow-Origin": true, "content-security-policy": true, "x-content-type-options": true,
		"Cross-Origin-Opener-Policy": true, "cross-origin-resource-policy": true, "X-XSS-Protection": true,
	} {
		if got := SentOnce(name); got != once {
			t.Errorf("SentOnce(%q) = %v, want %v", name, got, once)
		}
		want := []string{"first", "second"}
		if once {
			want = want[1:]
		}
		for shape, configured := range map[string]any{
			"n8n's list": map[string]any{"entries": []any{
				map[string]any{"name": name, "value": "first"}, map[string]any{"name": name, "value": "second"},
			}},
			"a list under the name": map[string]any{name: []any{"first", "second"}},
		} {
			want := want
			if shape == "n8n's list" && !strings.EqualFold(name, "Set-Cookie") {
				want = []string{"second"}
			}
			if got := responseHeaderEntries(configured).Values(name); !slices.Equal(got, want) {
				t.Errorf("%s: %s = %q, want %q", shape, name, got, want)
			}
		}
	}
}

// Every shape an answer has been stored in reads the same, and the one written
// now still names each header once where an older server looks for it.
func TestAStoredAnswerIsReadInEveryShape(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		stored string
		want   http.Header
	}{
		"written before headers could repeat": {
			`{"statusCode":200,"headers":{"Set-Cookie":"a=1","content-type":"text/plain"},"body":""}`,
			http.Header{"Set-Cookie": {"a=1"}, "Content-Type": {"text/plain"}},
		},
		"with a repeated header": {
			`{"statusCode":200,"headers":{"Set-Cookie":"b=2","X-Id":"7"},"repeatedHeaders":{"Set-Cookie":["a=1","b=2"]},"body":""}`,
			http.Header{"Set-Cookie": {"a=1", "b=2"}, "X-Id": {"7"}},
		},
		"with a repeat of what is sent once": {
			`{"statusCode":200,"headers":{"Content-Type":"text/plain"},"repeatedHeaders":{"content-type":["text/html","text/css"]},"body":""}`,
			http.Header{"Content-Type": {"text/css"}},
		},
		"with a header that is called entries": {
			`{"statusCode":200,"headers":{"Set-Cookie":"b=2","entries":"y"},"repeatedHeaders":{"Set-Cookie":["a=1","b=2"],"entries":["x","y"]},"body":""}`,
			http.Header{"Set-Cookie": {"a=1", "b=2"}, "Entries": {"x", "y"}},
		},
		"without headers": {`{"statusCode":200,"body":""}`, http.Header{}},
		"with nothing":    {`null`, http.Header{}},
	} {
		response, ok := parseResponse(json.RawMessage(test.stored))
		if !ok || !reflect.DeepEqual(response.headers, test.want) {
			t.Errorf("%s: headers = %v, want %v", name, response.headers, test.want)
		}
	}
	for _, stored := range []string{`[]`, `"a"`, `{"statusCode":200`, ``} {
		if response, ok := parseResponse(json.RawMessage(stored)); ok {
			t.Errorf("read %q as the answer %v", stored, response)
		}
	}
}

func TestReplaceHeadersLeavesNothingOfTheOldValues(t *testing.T) {
	t.Parallel()
	target := http.Header{"Vary": {"Accept"}, "X-Kept": {"yes"}}
	replaceHeaders(target, http.Header{"Vary": {"Origin", "Cookie"}})
	if want := (http.Header{"Vary": {"Origin", "Cookie"}, "X-Kept": {"yes"}}); !reflect.DeepEqual(target, want) {
		t.Errorf("headers = %v, want %v", target, want)
	}
}
