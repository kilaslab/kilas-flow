package runmemory

import (
	"testing"
	"time"
	_ "time/tzdata"
)

// All times share their zone, so one in a zone with a long history counts as one in UTC.
func TestATimeCountsWithoutItsZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	text, _ := now.In(berlin).MarshalJSON()
	for name, value := range map[string]any{
		"a time": now.In(berlin), "times in a list": []any{now.In(berlin)}, "a list of times": []time.Time{now.In(berlin)},
		"a pointer to one": new(now.In(berlin)),
	} {
		if size := Size(value); size < 24 || size > 24+2*elementBytes+8 {
			t.Errorf("%s counts as %d bytes, want about 24", name, size)
		}
		if long := TextOf(value); long < 20 || long > int64(len(text))+2*elementBytes+8 {
			t.Errorf("%s counts as %d bytes of text, want about %d", name, long, len(text))
		}
	}
}
