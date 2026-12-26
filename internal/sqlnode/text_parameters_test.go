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
