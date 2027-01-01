package plainjson_test

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/plainjson"
)

func TestUnmarshalExactKeepsLongIntegers(t *testing.T) {
	var texts plainjson.Texts
	for text, want := range map[string]any{
		`{"id":9007199254740993,"n":[1,-9007199254740993]}`: map[string]any{"id": int64(9007199254740993), "n": []any{float64(1), int64(-9007199254740993)}},
		`18446744073709551615`:                              uint64(18446744073709551615),
		`9007199254740992`:                                  float64(9007199254740992),
		`1234567890.1234567890123`:                          1234567890.1234567890123,
		`123456789012345678901234567890`:                    1.2345678901234568e+29,
		`{"a":"9007199254740993","b":1}`:                    map[string]any{"a": "9007199254740993", "b": float64(1)},
		`{"a":1}`:                                           map[string]any{"a": float64(1)},
		`null`:                                              nil,
	} {
		got, err := texts.UnmarshalExact([]byte(text))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, %v, want %#v", text, got, err, want)
		}
	}
	for _, text := range []string{``, `{`, `9007199254740993 1`, `{"a":1} x`, `[9007199254740993`} {
		if got, err := texts.UnmarshalExact([]byte(text)); err == nil {
			t.Errorf("%q = %#v, want an error", text, got)
		}
	}
}
