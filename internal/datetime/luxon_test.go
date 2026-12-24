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

// A run of any letter is Luxon's token, or is named as one the table lacks.
func TestMissingTokensAreTheOnesThatDiffer(t *testing.T) {
	t.Parallel()
	var layouts []string
	for _, letter := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		for width := 1; width <= 7; width++ {
			layouts = append(layouts, strings.Repeat(string(letter), width))
		}
	}
	encoded, err := json.Marshal(layouts)
	if err != nil {
		t.Fatal(err)
	}
	code := "return " + string(encoded) + ".map((layout) => ({ json: { value: DateTime.fromMillis(1772355600007).toFormat(layout) } }))"
	result, err := jsrun.NewRunner(jsrun.Options{}).Run(context.Background(), jsrun.Task{Source: code, Roots: jsrun.Roots{Timezone: "Asia/Jakarta"}})
	if err != nil || len(result.Items) != len(layouts) {
		t.Fatalf("Luxon answered %d: %v", len(result.Items), err)
	}
	zone, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	for index, layout := range layouts {
		got, want := datetime.Format(time.UnixMilli(1772355600007).In(zone), layout), result.Items[index].JSON["value"]
		if missing := datetime.MissingTokens(layout); (got != want) != (len(missing) == 1) {
			t.Errorf("%s writes %q and Luxon %q, and the missing ones are %v", layout, got, want, missing)
		}
	}
}

// The T of an ISO date needs no quotes before either hour, and Luxon gets them.
func TestABareTIsAText(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, time.March, 1, 16, 5, 0, 0, time.UTC)
	for layout, want := range map[string][2]string{
		"yyyy-MM-ddTHH:mm":   {"2026-03-01T16:05", "yyyy-MM-dd'T'HH:mm"},
		"yyyy-M-dTH:mm":      {"2026-3-1T16:05", "yyyy-M-d'T'H:mm"},
		"yyyy-MM-ddThh:mm a": {"2026-03-01T04:05 PM", "yyyy-MM-dd'T'hh:mm a"},
		"ddThTh":             {"01T416:054", "dd'T'hTh"},
		"dd THH":             {"01 16:0516", "dd THH"},
		"ddTTHH":             {"0116:05:0016", "ddTTHH"},
		"dd''THH":            {"01'16:0516", "dd''THH"},
		"'d'THH 'ddTHH":      {"d16:0516 ddTHH", "'d'THH 'ddTHH"},
	} {
		if got := [2]string{datetime.Format(at, layout), datetime.ForLuxon(layout)}; got != want {
			t.Errorf("%s: %q, want %q", layout, got, want)
		}
	}
}
