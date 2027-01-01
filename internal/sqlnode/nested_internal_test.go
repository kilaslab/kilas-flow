package sqlnode

import (
	"context"
	"reflect"
	"testing"
)

func unpacked(t *testing.T, driver Driver, columnType, text string) any {
	t.Helper()
	row := map[string]any{"v": text}
	if err := nestedColumns(driver, map[string]string{"v": columnType}).unpack(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	return row["v"]
}

// The server's text for an array, and what it is not: that stays as it came.
func TestTheTextOfAnArrayIsReadAsAList(t *testing.T) {
	for _, test := range []struct {
		columnType, text string
		want             any
	}{
		{"_TEXT", `{}`, []any{}},
		{"_TEXT", `{a,"b,c","d ""e}`, `{a,"b,c","d ""e}`},
		{"_TEXT", `{a,"b,c","","say \"hi\" \\ {x}",NULL,"NULL"}`, []any{"a", "b,c", "", `say "hi" \ {x}`, nil, "NULL"}},
		{"_TEXT", `{{a,b},{"c}",NULL}}`, []any{[]any{"a", "b"}, []any{"c}", nil}}},
		{"_INT4", `[0:1]={7,8}`, []any{int64(7), int64(8)}},
		{"_INT4", `[2:3][0:0]={{7},{8}}`, []any{[]any{int64(7)}, []any{int64(8)}}},
		{"_BOOL", `{t,f}`, []any{true, false}},
		{"_FLOAT8", `{1.5,NaN}`, []any{1.5, "NaN"}},
		{"_JSONB", `{"{\"a\": [1, 2]}",null,NULL}`, []any{map[string]any{"a": []any{float64(1), float64(2)}}, nil, nil}},
		{"_BOX", `{(1,1),(0,0);(3,3),(2,2)}`, []any{"(1,1),(0,0)", "(3,3),(2,2)"}},
		{"_TIMESTAMPTZ", `{"2026-01-02 03:04:05+07",infinity}`, []any{"2026-01-01T20:04:05Z", "infinity"}},
		{"_INT4", `{1,x}`, `{1,x}`},
		{"_INT4", `{1`, `{1`},
		{"_INT4", `{1}2`, `{1}2`},
		{"_INT4", ``, ``},
		// An array of an enum has a number for a name.
		{"16400", `{calm,cross}`, `{calm,cross}`},
		{"_UNHEARD", `{1}`, `{1}`},
		{"TEXT", `{"a":1}`, `{"a":1}`},
	} {
		if got := unpacked(t, DriverPostgres, test.columnType, test.text); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s %s = %#v, want %#v", test.columnType, test.text, got, test.want)
		}
	}
}

// The driver calls a MySQL column JSON. MariaDB has no such type, and calls it TEXT.
func TestAMySQLColumnOfJSONIsRead(t *testing.T) {
	for text, want := range map[string]any{
		`{"a": [1, null]}`: map[string]any{"a": []any{float64(1), nil}}, `"x"`: "x", `5`: float64(5), `null`: nil, `{`: `{`,
	} {
		if got := unpacked(t, DriverMySQL, "JSON", text); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", text, got, want)
		}
	}
	if got := unpacked(t, DriverMySQL, "TEXT", `{"a":1}`); got != `{"a":1}` {
		t.Errorf("a text column = %#v, want its text", got)
	}
}
