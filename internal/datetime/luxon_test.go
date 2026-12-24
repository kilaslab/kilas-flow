package datetime_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// Every token is Luxon's own: the same instants and formats go through the
// Luxon that the Code node runs, in the same zones.
func TestFormatIsLuxons(t *testing.T) {
	t.Parallel()

	layouts := strings.Fields(`y yy yyyy yyyyyy M MM MMM MMMM MMMMM L LL LLL LLLL LLLLL d dd c ccc cccc ccccc E EEE EEEE EEEEE
		H HH h hh m mm s ss S SSS u uu uuu a Z ZZ ZZZ ZZZZ z q qq o ooo W WW kk kkkk X x G GG GGGGG
		D DD DDD DDDD t tt ttt T TT TTT f ff fff F FF FFF yyyy-MM-dd'T'HH:mm:ssZZ 'week'W,kkkk ddMMyy
		yyy MMMMMM SS cc EE oo Q w`)
	instants := []int64{1767229509007, 1772355600250, 1772953200000, 1782885600000, 1793512800000, 1798718399999, 946684800000, -70000000001}
	encoded, err := json.Marshal([]any{layouts, instants})
	if err != nil {
		t.Fatal(err)
	}
	code := "const [layouts, instants] = " + string(encoded) +
		"\nreturn instants.flatMap((at) => layouts.map((layout) => ({ json: { value: DateTime.fromMillis(at).toFormat(layout) } })))"
	for _, name := range []string{
		"UTC", "Asia/Jakarta", "Asia/Shanghai", "Asia/Kolkata", "Asia/Kathmandu", "America/New_York", "America/Los_Angeles",
		"America/St_Johns", "America/Sao_Paulo", "America/Havana", "Europe/London", "Europe/Berlin", "Australia/Sydney", "Pacific/Honolulu",
	} {
		zone, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		result, err := jsrun.NewRunner(jsrun.Options{}).Run(context.Background(), jsrun.Task{Source: code, Roots: jsrun.Roots{Timezone: name}})
		if err != nil || len(result.Items) != len(instants)*len(layouts) {
			t.Fatalf("%s: Luxon answered %d: %v", name, len(result.Items), err)
		}
		for index, item := range result.Items {
			at, layout := time.UnixMilli(instants[index/len(layouts)]).In(zone), layouts[index%len(layouts)]
			if got, want := datetime.Format(at, layout), item.JSON["value"]; got != want {
				t.Errorf("%s: Format(%s, %q) = %q, Luxon has %q", name, at, layout, got, want)
			}
		}
	}
}
