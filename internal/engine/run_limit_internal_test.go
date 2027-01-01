package engine

import (
	"testing"
	"time"
)

func TestATimeInWords(t *testing.T) {
	for most, want := range map[time.Duration]string{
		50 * time.Millisecond: "0.05 seconds", time.Second: "1 second", 1500 * time.Millisecond: "1.5 seconds", 90 * time.Second: "1 minute 30 seconds",
		2 * time.Minute: "2 minutes", time.Hour: "1 hour", 90 * time.Minute: "1 hour 30 minutes", 48 * time.Hour: "48 hours",
	} {
		if got := inWords(most); got != want {
			t.Errorf("%s = %q, want %q", most, got, want)
		}
	}
}
