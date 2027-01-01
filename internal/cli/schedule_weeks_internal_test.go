package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAScheduleSaysThatItLeavesWeeksOut(t *testing.T) {
	for answer, want := range map[string]bool{
		`{"id":"s","cron":"0 9 * * 1","everyWeeks":2,"active":true}`: true,
		`{"id":"s","cron":"0 9 * * 1","active":true}`:                false,
	} {
		var printed strings.Builder
		humanSchedule(&printed, json.RawMessage(answer))
		if strings.Contains(printed.String(), "2 weeks") != want {
			t.Errorf("%s prints\n%s", answer, printed.String())
		}
	}
}
