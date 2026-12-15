package endpoints

import (
	"errors"
	"testing"
	"time"
)

func TestAPublishedDocumentIsRebuiltWhenItIsStale(t *testing.T) {
	cache := newPublished()
	clock := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return clock }
	builds := 0
	build := func() ([]byte, error) { builds++; return []byte(`{"n":` + string(rune('0'+builds)) + `}`), nil }

	first, _ := cache.document("acme", build)
	if again, _ := cache.document("acme", build); builds != 1 || again.etag != first.etag {
		t.Fatalf("builds = %d, want the fresh document reused", builds)
	}
	if _, err := cache.document("globex", build); err != nil || builds != 2 {
		t.Fatalf("another workspace shared a document: builds = %d", builds)
	}
	clock = clock.Add(publishedFor)
	if stale, _ := cache.document("acme", build); builds != 3 || stale.etag == first.etag {
		t.Fatalf("a stale document was served: builds = %d", builds)
	}

	failing := func() ([]byte, error) { return nil, errors.New("down") }
	clock = clock.Add(publishedFor)
	if _, err := cache.document("acme", failing); err == nil {
		t.Fatal("a failed build was answered")
	}
	if _, err := cache.document("acme", build); err != nil || builds != 4 {
		t.Fatalf("a failed build was kept: builds = %d", builds)
	}
}

func TestThePublishedCacheIsBounded(t *testing.T) {
	cache := newPublished()
	build := func() ([]byte, error) { return []byte("{}"), nil }
	for index := range publishedLimit + 5 {
		_, _ = cache.document(string(rune(0x4e00+index)), build)
	}
	if size := len(cache.entries); size > publishedLimit {
		t.Fatalf("cache holds %d documents, want at most %d", size, publishedLimit)
	}
}
