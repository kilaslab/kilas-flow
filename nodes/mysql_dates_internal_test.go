package nodes

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestADateTakesTheFormOfItsMySQLColumn(t *testing.T) {
	t.Parallel()
	jakarta := time.FixedZone("WIB", 7*60*60)
	at := func(text string) time.Time {
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	midnight, morning := time.Date(2026, 12, 28, 0, 0, 0, 0, jakarta), time.Date(2026, 12, 28, 5, 30, 0, 250_000_000, jakarta)
	for name, test := range map[string]struct {
		column          string
		value           any
		stored, compare any // nil for the value itself
	}{
		"a day, read":                      {"date", "2026-12-28T00:00:00Z", "2026-12-28", "2026-12-28"},
		"a day, read, with a fraction":     {"DATE", "2026-12-28T00:00:00.000Z", "2026-12-28", "2026-12-28"},
		"a time, read":                     {"datetime", "2026-12-28T07:30:00Z", at("2026-12-28T07:30:00Z"), at("2026-12-28T07:30:00Z")},
		"a time, read, to the microsecond": {"timestamp", "2026-12-28T07:30:00.123456Z", at("2026-12-28T07:30:00.123456Z"), at("2026-12-28T07:30:00.123456Z")},
		"today in Jakarta":                 {"date", midnight, "2026-12-28", "2026-12-28"},
		"today in Jakarta, as text":        {"date", "2026-12-28T00:00:00.000+07:00", "2026-12-28", "2026-12-28"},
		"now in Jakarta":                   {"date", morning, "2026-12-28", "2026-12-28 05:30:00.25"},
		"now in Jakarta, as text":          {"date", "2026-12-28T05:30:00.250+07:00", "2026-12-28", "2026-12-28 05:30:00.25"},
		"now, for a time":                  {"datetime", morning, nil, nil},
		"now as text, for a time":          {"datetime", "2026-12-28T05:30:00.250+07:00", nil, nil},
		"a moment in UTC, for a day":       {"date", "2026-12-28T22:30:00Z", nil, nil},
		"no such day":                      {"date", "2026-02-30T00:00:00Z", nil, nil},
		"no such day, for a time":          {"datetime", "2026-02-30T00:00:00Z", nil, nil},
		"no such hour":                     {"datetime", "2026-12-28T24:00:00Z", nil, nil},
		"the first date that Go knows":     {"datetime", "0001-01-01T00:00:00Z", nil, nil},
		"the first date, for a day":        {"date", "0001-01-01T00:00:00Z", nil, nil},
		"no date":                          {"datetime", "tomorrow", nil, nil},
		"an empty text":                    {"date", "", nil, nil},
		"a number":                         {"datetime", 20261228.0, nil, nil},
		"nothing":                          {"date", nil, nil, nil},
		"a day as MySQL writes it":         {"date", "2026-12-28", nil, nil},
		"a time as MySQL writes it":        {"datetime", "2026-12-28 07:30:00", nil, nil},
		"a text column":                    {"varchar", "2026-12-28T00:00:00Z", nil, nil},
		"a text column, a date":            {"text", midnight, nil, nil},
		"a json column":                    {"json", `"2026-12-28T00:00:00Z"`, nil, nil},
		"a time column":                    {"time", "2026-12-28T07:30:00Z", nil, nil},
		"a year column":                    {"year", "2026-12-28T07:30:00Z", nil, nil},
		"a list of names that hold a date": {"enum('date','datetime')", "2026-12-28T00:00:00Z", nil, nil},
	} {
		for _, compared := range []bool{false, true} {
			want := test.stored
			if compared {
				want = test.compare
			}
			if want == nil {
				want = test.value
			}
			if got := mysqlDate(test.column, test.value, compared); got != want {
				t.Errorf("%s, compared %v: %#v, want %#v", name, compared, got, want)
			}
		}
	}
}

func TestAStatementGetsItsDatesPerColumn(t *testing.T) {
	t.Parallel()
	types := map[string]string{"due": "date", "paid_at": "datetime", "note": "varchar"}
	options := sqlOptions{dates: func(column string, value any, compared bool) any {
		return mysqlDate(types[column], value, compared)
	}}
	read := map[string]any{"due": "2026-12-28T00:00:00Z", "note": "2026-12-28T00:00:00Z", "paid_at": "2026-12-28T07:30:00Z"}
	written := []any{"2026-12-28", "2026-12-28T00:00:00Z", time.Date(2026, 12, 28, 7, 30, 0, 0, time.UTC)}
	columns := map[string]any{"mappingMode": "autoMapInputData", "matchingColumns": []any{"paid_at"}}
	where := []any{
		map[string]any{"field": "due", "operator": "equals", "value": read["due"]},
		map[string]any{"field": "note", "operator": "equals", "value": read["note"]},
		map[string]any{"field": "due", "operator": "like", "value": read["due"]},
	}
	for operation, want := range map[string][]any{
		"insert": written, "update": written, "upsert": written,
		"select":      {"2026-12-28", read["note"], read["due"]},
		"deleteTable": {"2026-12-28", read["note"], read["due"]},
	} {
		statement, err := buildSQLStatement(sqlbuild.MySQL, map[string]any{
			"operation": operation, "table": map[string]any{"__rl": true, "mode": "name", "value": "invoices"},
			"columns": columns, "where": where, "returnAll": true,
		}, nil, workflow.Item{JSON: read}, options)
		if err != nil || len(statement.Parameters) != len(want) {
			t.Fatalf("%s: %q %#v, %v", operation, statement.SQL, statement.Parameters, err)
		}
		for index, value := range statement.Parameters {
			if value != want[index] {
				t.Errorf("%s: parameter %d of %q = %#v, want %#v", operation, index+1, statement.SQL, value, want[index])
			}
		}
	}
	if read["due"] != "2026-12-28T00:00:00Z" {
		t.Error("the item itself was changed")
	}
}
