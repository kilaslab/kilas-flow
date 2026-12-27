package jsrun

import (
	"fmt"
	"strings"
	"testing"
)

func TestTheCacheHoldsABoundedAmountOfCode(t *testing.T) {
	cache := newProgramCache(4096, false)
	body := strings.Repeat("a", MaxSourceBytes-100)
	source := func(number int) string { return fmt.Sprintf("return '%s%d'", body, number) }
	const bodies = 3 * maxCachedText / MaxSourceBytes
	for number := range bodies {
		if _, err := cache.prepare(source(number), ModeAllItems); err != nil {
			t.Fatal(err)
		}
	}
	held := 0
	for _, element := range cache.entries {
		held += len(element.Value.(*cacheEntry).prepared.wrapped.text)
	}
	if held != cache.text || held > maxCachedText || held < maxCachedText/2 {
		t.Errorf("holds %d bytes and counts %d, want at most %d", held, cache.text, maxCachedText)
	}
	if cache.get(programKey(source(bodies-1), ModeAllItems)) == nil {
		t.Error("the newest body is gone")
	}
}
