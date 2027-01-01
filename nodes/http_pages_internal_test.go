package nodes

import (
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"testing"
)

func TestAnEndReadsAsInJavaScript(t *testing.T) {
	for _, no := range []any{nil, false, "", "false", 0.0, 0, int64(0), json.Number("0"), math.NaN()} {
		if isSo(no) {
			t.Errorf("%#v ends the pages", no)
		}
	}
	for _, yes := range []any{true, "done", 1.0, 2, json.Number("3"), []any{}, map[string]any{}} {
		if !isSo(yes) {
			t.Errorf("%#v does not end the pages", yes)
		}
	}
}

// What was typed for https does not go to the same host at http.
func TestANextPageAtHTTPIsAnotherService(t *testing.T) {
	first, next := &url.URL{Scheme: "https", Host: "api.example", User: url.User("me")}, &url.URL{Scheme: "http", Host: "api.example"}
	page := &httpPage{first: first, next: next}
	if page.keepUser(next); !page.leaves(next) || next.User != nil {
		t.Errorf("leaves = %v, user %v", page.leaves(next), next.User)
	}
	if err := page.notSentTo(next, "the body of this step", ""); !strings.Contains(err.Error(), "where the body of this step would go unencrypted") {
		t.Errorf("error = %v", err)
	}
}
