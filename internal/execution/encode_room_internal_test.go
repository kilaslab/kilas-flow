package execution

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A text is measured where it needs more room than there is, once, and no text that fits.
func TestATextIsMeasuredWhereItNeedsRoom(t *testing.T) {
	for name, test := range map[string]struct{ length, room, measured, atLeast int }{
		"short":            {100 << 10, 101 << 10, 0, 0},
		"long and fits":    {600 << 10, 1 << 20, 0, 0},
		"nearly full":      {600 << 10, 610 << 10, 1, 5 << 20},
		"no room for more": {600 << 10, 600 << 10, 1, 5 << 20},
	} {
		asked := 0
		encoder := &ItemEncoder{length: func() int64 { asked++; return 5 << 20 }}
		text := make([]byte, test.length, test.room)
		for range 2 {
			text = encoder.room(text, 10)
		}
		if asked != test.measured || cap(text) < test.atLeast || len(text) != test.length {
			t.Errorf("%s: measured %d times, and has room for %d", name, asked, cap(text))
		}
	}
}

// A long text takes about its size once, whatever the buffer had room for.
func TestALongTextGrowsOnce(t *testing.T) {
	items := make([]workflow.Item, 5000)
	for index := range items {
		items[index].JSON = map[string]any{"text": strings.Repeat("x", 1000)}
	}
	output := workflow.NodeOutput{items}
	took := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encoder := &ItemEncoder{}
			if _, err := encoder.Output(output); err != nil {
				b.Fatal(err)
			}
		}
	}).AllocedBytesPerOp()
	// The text and the room it is written into, or one of them, and what is remembered.
	if took > 16<<20 {
		t.Errorf("5 MB of text took %d MB", took>>20)
	}
}
