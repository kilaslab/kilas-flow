package nodes

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// The text of a page can be many times as long as the page. It asks for its
// memory while it is written, and ends where there is none.
func TestTheTextOfAPageAsksForItsMemory(t *testing.T) {
	t.Parallel()
	const room = 16 << 20
	for name, page := range map[string]string{
		"wide numbers": strings.Repeat(`<ol start="2000000000"><li>`, 28) + strings.Repeat("a<br>", 200_000),
		"rules":        strings.Repeat("<hr>", 2_000_000),
		"quotes":       strings.Repeat("<blockquote>", 29) + strings.Repeat("a<br>", 400_000),
	} {
		document, err := html.Parse(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		account := runmemory.New(room, false).Account()
		ctx, step := runmemory.Begin(t.Context(), account)
		text, err := htmlLayoutText(document, &runmemory.Gatherer{Context: ctx})
		if !runmemory.Refused(err) || len(text) > 2*room {
			t.Errorf("%s: %d MB of text and error %v, want a refusal", name, len(text)>>20, err)
		}
		step.End()
		account.Close()
	}
}

// What a history was made of stays the same for a date, whose text has another
// end in UTC since 0.2.0.
func TestADateIsStillInTheHistoryOfEarlierRuns(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 2, 1, 9, 30, 0, 0, time.UTC)
	if dedupeDigest(at) != dedupeDigest("2026-02-01T09:30:00.000+00:00") {
		t.Error("a date in UTC counts as new")
	}
}

func TestUnixTimeInAText(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{"1767225600": true, " 1767225600000 ": true, "202602011200": false, "20260201": false, "-1767225600": false, "17672256000": false} {
		if unixTime.MatchString(text) != want {
			t.Errorf("%q is taken for Unix time: %v, want %v", text, !want, want)
		}
	}
}
