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

// A text in another character set became one broken sign per letter outside ASCII, and
// one in UTF-16 a sign and a zero byte.
func TestHTTPResponseTextIsReadInItsCharacterSet(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ body, contentType, want string }{
		"Latin-1":              {"caf\xe9", "text/csv; charset=ISO-8859-1", "café"},
		"Windows-1252 JSON":    {"{\"price\":\"5 \x80\"}", "application/json; charset=windows-1252", `{"price":"5 €"}`},
		"Shift JIS":            {"\x83e\x83X\x83g", "text/plain; charset=Shift_JIS", "テスト"},
		"UTF-16":               {"a\x00,\x00b\x00", "text/csv; charset=utf-16le", "a,b"},
		"UTF-16 with a mark":   {"\xff\xfea\x00,\x00b\x00", "text/csv", "a,b"},
		"a page that says so":  {"<meta charset=\"iso-8859-2\"><p>\xb1", "text/html", "<meta charset=\"iso-8859-2\"><p>ą"},
		"UTF-8 all the same":   {"café", "text/html; charset=ISO-8859-1", "café"},
		"UTF-8":                {"café", "text/plain", "café"},
		"nobody knows the set": {"caf\xe9", "text/plain; charset=x-none", "caf\xe9"},
		"nobody said":          {"caf\xe9", "text/plain", "caf\xe9"},
		"no text":              {"\x89PNG\xff", "image/png; charset=ISO-8859-1", "\x89PNG\xff"},
	} {
		if got := string(inUTF8([]byte(test.body), test.contentType)); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}
