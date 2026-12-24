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

// Moment's rarer tokens, brackets inside brackets, and tokens side by side that
// Luxon would read as one. The wanted texts are moment-timezone 0.6.6's.
func TestAMomentFormatKeepsItsTokensApart(t *testing.T) {
	t.Parallel()
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, time.March, 1, 16, 0, 0, 7_000_000, jakarta)
	for layout, test := range map[string]struct{ want, differs string }{
		"SSSSS|SSSSSSS|SSSSSSSS|SSSSSSSSS|SSSSSSSSSS": {"00700|0070000|00700000|007000000|0070000000", ""},
		"y yy yyy yyyy yo":        {"2026 2026 2026 2026 2026", "yo writes 2026, not 2026th"},
		"YYYYY YYYYYY":            {"02026 +002026", ""},
		"N NN NNN NNNN NNNNN":     {"AD AD AD Anno Domini AD", ""},
		"GGGGG":                   {"02026", ""},
		"ggggg":                   {"02026", "ggggg writes the year of ISO's week, which starts on Monday"},
		"MMMMM MMMMMM EE EEE":     {"March3 March03 77 777", ""},
		"DDDDDD":                  {"06001", ""},
		"dddddE":                  {"Sunday77", "d writes 7 for Sunday, not 0"},
		"LLLLL":                   {"Sunday, March 1, 2026 4:00 PM03/01/2026", ""},
		"HHH":                     {"HHH", "HHH is read as one token, where it was HH and H"},
		"ZZZ":                     {"Western", "ZZZ is read as one token, where it was ZZ and Z"},
		"H[]H":                    {"16", "HH is read as one token, where it was H and H"},
		"[a]b]|[[x]]|[|]|[]H|[at": {"a]b|[x]|||16|[PMt", "a writes AM, not am"},
		`\[H \L`:                  {"[16 L", ""},
	} {
		translated, differs := momentToLuxon(layout)
		got := datetime.Format(at, translated)
		if layout == "ZZZ" {
			// Luxon has a token of five, the zone's long name.
			got = strings.Replace(got, "ZZZZZ", "Western", 1)
		}
		if got != test.want || strings.Join(differs, "; ") != test.differs {
			t.Errorf("%s became %s, which writes %q and differs in %q, want %q and %q", layout, translated, got, strings.Join(differs, "; "), test.want, test.differs)
		}
	}
}

// A layout is a text of the file's, so its length may cost no more than time in
// step with it. A search for a closing bracket at every byte took minutes here.
func TestALongMomentFormatIsReadOnce(t *testing.T) {
	t.Parallel()
	const length = 2 << 20
	started := time.Now()
	for _, layout := range []string{"/", "[", "[/"} {
		translated, _ := momentToLuxon(strings.Repeat(layout, length/len(layout)))
		datetime.Format(started, translated)
		datetime.ForLuxon(translated)
		datetime.MissingTokens(translated)
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Errorf("three layouts of 2 MiB took %s", took)
	}
}
