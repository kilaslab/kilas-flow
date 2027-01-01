package nodes

import (
	"reflect"
	"testing"
)

func TestHTTPResponseJSONIsReadBehindAByteOrderMark(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]any{
		"\xef\xbb\xbf{\"a\":1}":    map[string]any{"a": 1.0},
		"\xef\xbb\xbf\r\n[1]":      []any{1.0},
		"\xef\xbb\xbf":             map[string]any{},
		"\xef\xbb\xbfnot JSON":     "\xef\xbb\xbfnot JSON",
		"{\"a\":\"\xef\xbb\xbf\"}": map[string]any{"a": "\ufeff"},
	} {
		if got := decodeBody([]byte(body), "autodetect", "application/json; charset=utf-8"); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %#v, want %#v", body, got, want)
		}
	}
}
