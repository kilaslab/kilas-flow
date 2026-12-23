package consumer

import (
	"encoding/json"
	"strings"
	"testing"
)

// What storing a message takes is asked for before the message is encoded, so
// the guess may not be too small.
func TestTheSizeOfAnEncodedMessageIsKnownBefore(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]any{
		"text":               strings.Repeat("order 42, ", 1000),
		"another language":   strings.Repeat("pesanan 四十二 ", 1000),
		"control characters": strings.Repeat("\x01\n", 1000),
		"tags":               strings.Repeat("<b>&", 1000),
		"quotes":             strings.Repeat(`"\`, 1000),
		"broken text":        strings.Repeat("\xff", 1000),
		"parsed":             json.RawMessage(`["` + strings.Repeat("<>& ", 1000) + `"]`),
		"bytes":              []byte(strings.Repeat("x", 1000)),
		"nested":             map[string]any{"headers": map[string]any{"list": []any{strings.Repeat("\x00", 500), int64(5), nil, true, 1.5}}},
	} {
		message := map[string]any{"content": content, "fields": map[string]any{"deliveryTag": uint64(1), "exchange": ""}}
		encoded, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		guessed, size := encodedSize(message), int64(len(encoded))
		if guessed < size || guessed > 2*size {
			t.Errorf("%s: guessed %d bytes for %d", name, guessed, size)
		}
	}
}

func TestTheWaitAfterAFailureDoublesUpToItsEnd(t *testing.T) {
	t.Parallel()
	for failures, minutes := range []float64{1, 2, 4, 8, 16, 30, 30} {
		if got := defaultLastingRetry.after(failures).Minutes(); got != minutes {
			t.Errorf("after %d failures: %v minutes, want %v", failures, got, minutes)
		}
	}
	for failures, seconds := range map[int]float64{0: 1, 3: 8, 5: 32, 6: 60, 1_000_000: 60} {
		if got := defaultRetry.after(failures).Seconds(); got != seconds {
			t.Errorf("after %d failures: %v seconds, want %v", failures, got, seconds)
		}
	}
}
