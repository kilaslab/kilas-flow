package nodes

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestThinkToolReadsTheThoughtHoweverItArrives(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		`{"thought":"plan"}`: "plan",
		`{"input":"plan"}`:   "plan",
		`"plan"`:             "plan",
		`{"idea":"plan"}`:    `{"idea":"plan"}`,
		``:                   "",
		`null`:               "",
		`{"thought":"日本語"}`:  "日本語",
	}
	for arguments, want := range cases {
		if got := thoughtFrom(json.RawMessage(arguments)); got != want {
			t.Errorf("thoughtFrom(%q) = %q, want %q", arguments, got, want)
		}
	}
}

func TestThinkToolCutsARunawayThoughtOnARuneBoundary(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("é", maxThoughtBytes) // two bytes each
	arguments, _ := json.Marshal(map[string]string{"thought": "x" + long})
	tool := &thinkTool{name: "think", description: "d"}
	result, err := tool.Invoke(context.Background(), arguments)
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("result %q is not JSON: %v", result, err)
	}
	thought := decoded["thought"]
	if len(thought) > maxThoughtBytes || !utf8.ValidString(thought) || !strings.HasPrefix(thought, "xé") {
		t.Fatalf("thought is %d bytes, valid=%v; want at most %d valid bytes", len(thought), utf8.ValidString(thought), maxThoughtBytes)
	}
}

func TestThinkToolStopsOnACancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&thinkTool{name: "think"}).Invoke(ctx, json.RawMessage(`{"thought":"x"}`)); err == nil {
		t.Fatal("Invoke() on a cancelled context succeeded")
	}
}
