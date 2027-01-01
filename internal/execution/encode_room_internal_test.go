// The race detector makes the program allocate more, which this would measure.
//go:build !race

package execution

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A text is measured where it needs more room than there is, once, and no text that fits.
func TestATextIsMeasuredWhereItNeedsRoom(t *testing.T) {
	for name, test := range map[string]struct{ length, more, had, room, measured, atLeast int }{
		"short":              {100 << 10, 10, 101 << 10, 101 << 10, 0, 0},
		"long and fits":      {600 << 10, 10, 1 << 20, 1 << 20, 0, 0},
		"nearly full":        {600 << 10, 10, 610 << 10, 610 << 10, 1, 5 << 20},
		"no room for more":   {600 << 10, 10, 600 << 10, 600 << 10, 1, 5 << 20},
		"grew already":       {600 << 10, 10, 512 << 10, 1 << 20, 1, 5 << 20},
		"no room if escaped": {600 << 10, 100 << 10, 1 << 20, 1 << 20, 1, 5 << 20},
	} {
		asked := 0
		encoder := &ItemEncoder{had: test.had, length: func() int64 { asked++; return 5 << 20 }}
		text := make([]byte, test.length, test.room)
		for range 2 {
			text = encoder.room(text, test.more)
		}
		if asked != test.measured || cap(text) < test.atLeast || len(text) != test.length {
			t.Errorf("%s: measured %d times, and has room for %d", name, asked, cap(text))
		}
	}
}

// A long text takes about its size once, also where the buffer had room for a part of it.
func TestALongTextGrowsOnce(t *testing.T) {
	const megabyte = 1 << 20
	numbers := make([]any, 3000)
	for index := range numbers {
		numbers[index] = 1 / float64(index+3)
	}
	rows := make([]any, 400_000)
	for index := range rows {
		rows[index] = map[string]any{"id": float64(index), "done": true}
	}
	for name, test := range map[string]struct {
		items int
		value any
		most  int64
	}{
		"small rows after a long text": {1, []any{strings.Repeat("x", megabyte/2), rows}, 28},
		"small texts":                  {5000, strings.Repeat("x", 1000), 12},
		"escaped":                      {1, strings.Repeat("\x01", 2*megabyte), 22},
		"numbers":                      {300, numbers, 80},
	} {
		items := make([]workflow.Item, test.items)
		for index := range items {
			items[index].JSON = map[string]any{"value": test.value}
		}
		took := testing.Benchmark(func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				buffer := make([]byte, 0, 4*megabyte)
				buffers.Put(&buffer)
				if _, err := (&ItemEncoder{}).Output(workflow.NodeOutput{items}); err != nil {
					b.Fatal(err)
				}
			}
		}).AllocedBytesPerOp()
		if took -= 4 * megabyte; took > test.most*megabyte {
			t.Errorf("%s took %d MB", name, took/megabyte)
		}
	}
}
