package sqlnode_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// A phone number that arrived as a number goes into a text column, whichever
// way the query is sent.
func TestATextParameterTakesANumberABooleanAndAnObject(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	unpooled := live.guard
	unpooled.Pool = nil
	const read = "SELECT $1::text AS phone, $2::varchar AS price, $3::text AS paid, $4::text AS customer, $5::text[] AS tags"
	parameters := []any{float64(628123456789), 1.5, true, map[string]any{"id": "c1"}, []any{"new", float64(7)}}
	want := map[string]any{"phone": "628123456789", "price": "1.5", "paid": "true", "customer": `{"id":"c1"}`, "tags": "{new,7}"}
	for way, guard := range map[string]sqlnode.Guard{"pooled": live.guard, "of its own": unpooled} {
		connection := openWith(t, live.fields, guard)
		result, err := connection.Query(context.Background(), read, parameters, sqlnode.Limits{})
		if err != nil || len(result.Rows) != 1 || !reflect.DeepEqual(result.Rows[0], want) {
			t.Errorf("%s: %v, %v; want %v", way, result.Rows, err, want)
		}
		_ = connection.Close()
	}
}

// A date in a text column is ISO 8601, not Go's own writing with the name of the
// zone. A column that holds dates takes it as it did, to the microsecond.
func TestATextParameterTakesADate(t *testing.T) {
	live := newLivePostgres(t, 1, time.Minute)
	unpooled := live.guard
	unpooled.Pool = nil
	at := time.Date(2026, 2, 1, 0, 30, 0, 123_456_000, time.FixedZone("WIB", 7*3600))
	const read = "SELECT $1::text AS noted, $2::varchar AS short, $3::text[] AS list, $4::date AS day, $5::timestamp AS clock, $6::timestamptz AS moment, ($7::timestamptz[])[1] AS first"
	parameters := []any{at, at, []any{at}, at, at, at, []any{at}}
	want := map[string]any{
		"noted": "2026-02-01T00:30:00.123+07:00", "short": "2026-02-01T00:30:00.123+07:00", "list": "{2026-02-01T00:30:00.123+07:00}",
		"day": "2026-02-01T00:00:00Z", "clock": "2026-02-01T00:30:00.123456Z", "moment": "2026-01-31T17:30:00.123456Z", "first": "2026-01-31T17:30:00.123456Z",
	}
	for way, guard := range map[string]sqlnode.Guard{"pooled": live.guard, "of its own": unpooled} {
		connection := openWith(t, live.fields, guard)
		result, err := connection.Query(context.Background(), read, parameters, sqlnode.Limits{})
		if err != nil || len(result.Rows) != 1 || !reflect.DeepEqual(result.Rows[0], want) {
			t.Errorf("%s: %v, %v; want %v", way, result.Rows, err, want)
		}
		_ = connection.Close()
	}
}
