package engine

import (
	"fmt"
	"testing"
	"time"
)

func TestAMessageComesThroughOnceAMinute(t *testing.T) {
	var messages seldom
	start := time.Now()
	for _, step := range []struct {
		after   time.Duration
		message string
		want    bool
	}{
		{0, "read 127.0.0.1:4711: connection refused", true},
		{time.Second, "read 127.0.0.1:4712: connection refused", false},
		{2 * time.Second, "permission denied", true},
		{3 * time.Second, "read 127.0.0.1:4713: connection refused", false},
		{59 * time.Second, "permission denied", false},
		{61 * time.Second, "read 127.0.0.1:4714: connection refused", true},
		{62 * time.Second, "permission denied", true},
		{63 * time.Second, "permission denied", false},
	} {
		if got := messages.due(step.message, start.Add(step.after)); got != step.want {
			t.Errorf("%q after %v: due = %v, want %v", step.message, step.after, got, step.want)
		}
	}
	through := 0
	for index := range 1000 {
		if messages.due(fmt.Sprintf("message %c%c", 'a'+index/26%26, 'a'+index%26), start.Add(2*time.Hour)) {
			through++
		}
	}
	if through != 20 {
		t.Errorf("%d of 676 different messages came through in one moment, want 20", through)
	}
}
