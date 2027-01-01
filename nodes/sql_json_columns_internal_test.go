package nodes

import (
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// A json column or an array is its text until the node is asked for values.
func TestSQLRowsGiveJSONAndArraysAsTextOrValues(t *testing.T) {
	t.Parallel()

	columns := map[string]string{"meta": "JSONB", "tags": "_TEXT", "grid": "_INT4", "ids": "_INT8", "none": "_TEXT", "note": "TEXT", "sum": "NUMERIC"}
	row := func() map[string]any {
		return map[string]any{"meta": `{"city":"Solo","n":[1,null]}`, "tags": `{a,"b,c",NULL,"say \"hi\""}`, "grid": "{{1,2},{3,4}}",
			"ids": "{9007199254740993}", "none": "{}", "note": "{1}", "sum": "1.50"}
	}
	read := func(asValues bool) map[string]any {
		out := appendResultItems(nil, sqlnode.Result{Rows: []map[string]any{row()}, ColumnTypes: columns}, sqlOptions{JSONValues: asValues, LargeNumbersOutput: LargeNumbersAsText}, false)
		return out[0].JSON
	}
	if got := read(false); !reflect.DeepEqual(got, row()) {
		t.Errorf("as text = %#v", got)
	}
	want := map[string]any{"meta": map[string]any{"city": "Solo", "n": []any{1.0, nil}}, "tags": []any{"a", "b,c", nil, `say "hi"`},
		"grid": []any{[]any{1.0, 2.0}, []any{3.0, 4.0}}, "ids": []any{"9007199254740993"}, "none": []any{}, "note": "{1}", "sum": "1.50"}
	if got := read(true); !reflect.DeepEqual(got, want) {
		t.Errorf("as values = %#v\nwant %#v", got, want)
	}
}
