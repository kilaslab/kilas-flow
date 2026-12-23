package webhook

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

// A run is given its item without reading it back from its text only where that
// makes no difference.
func FuzzReadsBackAsItIs(f *testing.F) {
	for _, body := range []string{`{"a":[1,-0,1e400,2.5,null,true,"\u00e9\ud800<&>"],"b":{}}`, `[]`, `"x"`, `{"a":1,"a":2}`, "\"\xff\"", `123456789012345678901`} {
		f.Add([]byte(body), "text/plain")
		f.Add([]byte(body), "application/json")
	}
	f.Add([]byte("a=1&a=2&b=%ff"), "application/x-www-form-urlencoded")
	f.Add([]byte("<a b='1'>x</a>"), "application/xml")
	f.Fuzz(func(t *testing.T, raw []byte, contentType string) {
		item := map[string]any{"body": decodeBody(raw, contentType), "headers": map[string]any{"h": string(raw)}}
		text, err := json.Marshal(item)
		if err != nil {
			t.Skip()
		}
		var back map[string]any
		if err := json.Unmarshal(text, &back); err != nil {
			t.Skip()
		}
		if readsBackAsItIs(item) && !reflect.DeepEqual(item, back) {
			t.Fatalf("%#v reads back as %#v", item, back)
		}
	})
}

func TestWhatDoesNotReadBackAsItIsIsToldApart(t *testing.T) {
	for name, value := range map[string]any{
		"a whole number": 1, "text that is no text": "\xff", "a name that is no text": map[string]any{"\xff": 1.0}, "not a number": math.NaN(),
		"infinity": math.Inf(1), "a list of texts": []string{"a"}, "a map of texts": map[string]string{"a": "b"}, "no list": []any(nil),
		"no object": map[string]any(nil), "raw JSON": json.RawMessage(`1`), "one deep down": map[string]any{"a": []any{map[string]any{"b": int64(1)}}},
	} {
		if readsBackAsItIs(value) {
			t.Errorf("%s is taken for what it reads back as", name)
		}
	}
	if !readsBackAsItIs(map[string]any{"a": []any{1.5, "é", nil, true, map[string]any{}, []any{}}}) {
		t.Error("a decoded body is not taken as it is")
	}
}
