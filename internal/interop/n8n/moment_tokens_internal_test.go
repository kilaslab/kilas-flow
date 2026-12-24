package n8n

import (
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
)

// A format of version 1's writes what Moment wrote. The wanted texts are
// moment-timezone 0.6.6's own answers for this instant.
func TestAMomentFormatWritesWhatMomentWrote(t *testing.T) {
	t.Parallel()
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, time.March, 1, 16, 0, 0, 250_000_000, jakarta)
	for layout, want := range map[string]string{
		"YYYY-MM-DDTHH:mm:ssZ":        "2026-03-01T16:00:00+07:00",
		"YYYY-MM-DD[T]HH:mm:ss.SSSZZ": "2026-03-01T16:00:00.250+0700",
		"DD/MM/YYYY [at] HH[h]mm":     "01/03/2026 at 16h00",
		"[it's] HH [o'clock]":         "it's 16 o'clock",
		"HH'mm":                       "16'00",
		"YYYYMMDD_HHmmss":             "20260301_160000",
		"YYYY年M月D日":                   "2026年3月1日",
		"tuv [n] f":                   "tuv n f",
		`\HH HH`:                      "HH 16",
		"ddd DD MMM YY hh A":          "Sun 01 Mar 26 04 PM",
		"L | LL | LLL | LT | LTS | l": "03/01/2026 | March 1, 2026 | March 1, 2026 4:00 PM | 4:00 PM | 4:00:00 PM | 3/1/2026",
		"LLLL | llll":                 "Sunday, March 1, 2026 4:00 PM | Sun, Mar 1, 2026 4:00 PM",
		"X | x":                       "1772355600 | 1772355600250",
		"DDDD DDD Q W WW GGGG GG E Y": "060 60 1 9 09 2026 26 7 2026",
		"S SS SSS SSSS SSSSSS":        "2 25 250 2500 250000",
		"MM/DD/YYYY":                  "03/01/2026",
	} {
		translated, differs := momentToLuxon(layout)
		if got := datetime.Format(at, translated); got != want {
			t.Errorf("%s became %s, which writes %q, want %q", layout, translated, got, want)
		}
		if len(differs) > 0 {
			t.Errorf("%s: differs = %v, want none", layout, differs)
		}
	}
	translated, differs := momentToLuxon("dddd, MMMM Do YYYY, h:mm a z")
	if got, want := datetime.Format(at, translated), "Sunday, March 1 2026, 4:00 PM GMT+7"; got != want {
		t.Errorf("%s writes %q, want %q", translated, got, want)
	}
	if said := strings.Join(differs, "; "); said != "Do writes 1, not 1st; a writes AM, not am; z writes GMT+7, not WIB" {
		t.Errorf("differs = %s", said)
	}
}
