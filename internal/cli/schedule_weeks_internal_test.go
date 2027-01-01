package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAScheduleSaysWhatItLeavesOut(t *testing.T) {
	for answer, want := range map[string]string{
		`{"id":"s","cron":"0 9 * * 1","everyWeeks":2,"active":true}`:       "2 weeks",
		`{"id":"s","cron":"0 9 */2 * *","everyDays":2,"active":true}`:      "2 days",
		`{"id":"s","cron":"0 */5 * * *","everyHours":5,"active":true}`:     "5 hours",
		`{"id":"s","cron":"*/45 * * * *","everyMinutes":45,"active":true}`: "45 minutes",
		`{"id":"s","cron":"0 9 * * 1","active":true}`:                      "",
	} {
		var printed strings.Builder
		humanSchedule(&printed, json.RawMessage(answer))
		if text := printed.String(); strings.Contains(text, "every") != (want != "") || !strings.Contains(text, want) {
			t.Errorf("%s prints\n%s", answer, printed.String())
		}
	}
}
