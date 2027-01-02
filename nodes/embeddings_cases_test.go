package nodes_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/nodes"
)

// hangUp ends a request's connection without an answer.
func hangUp(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	connection, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	_ = connection.Close()
}

// One broken connection in the middle of a large insert does not end it, for
// every provider: the request is sent again, and only so often.
func TestEmbeddingsAreAskedForAgainWhenTheConnectionBreaks(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		breaks int64
		half   bool
		asked  int64
		ok     bool
	}{
		"twice":                     {breaks: 2, asked: 3, ok: true},
		"in the answer":             {breaks: 1, half: true, asked: 2, ok: true},
		"the provider is gone":      {breaks: 99, asked: 3},
		"a connection that is fine": {asked: 1, ok: true},
	} {
		var asked atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if asked.Add(1) <= test.breaks {
				if test.half {
					w.Header().Set("Content-Length", "500")
					_, _ = io.WriteString(w, `{"data":[`)
					return
				}
				hangUp(t, w)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[0.5,1]}]}`)
		}))
		t.Cleanup(server.Close)
		policy := allowing(server)
		executor := nodes.NewEmbeddingsExecutor(policy, availableVectorStub{}).
			WithClockForTest(time.Now, func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
		vectors, err := executor.EmbedFromDescriptor(t.Context(), "Store", map[string]any{"model": "text-embedding-3-small", "baseUrl": server.URL + "/v1"},
			vectorTenantRequest(nil), []string{"kopi susu"})
		if (err == nil) != test.ok || asked.Load() != test.asked || (test.ok && len(vectors) != 1) {
			t.Errorf("%s: %v, %v after %d requests, want %d", name, vectors, err, asked.Load(), test.asked)
		}
	}
}

// A run that has ended asks no more, and neither does one whose address is
// refused.
func TestEmbeddingsAreNotAskedForAgainInVain(t *testing.T) {
	t.Parallel()
	waits := 0
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		hangUp(t, w)
	}))
	t.Cleanup(server.Close)
	ask := func(ctx context.Context, address string) error {
		executor := nodes.NewEmbeddingsExecutor(allowing(server), availableVectorStub{}).
			WithClockForTest(time.Now, func(context.Context, time.Duration) error { waits++; return nil })
		_, err := executor.EmbedFromDescriptor(ctx, "Store", map[string]any{"model": "m", "baseUrl": address}, vectorTenantRequest(nil), []string{"a"})
		return err
	}
	if err := ask(ctx, server.URL); err == nil || waits != 0 {
		t.Errorf("after the run ended: %v with %d waits", err, waits)
	}
	if err := ask(t.Context(), "http://127.0.0.1:9/v1"); err == nil || waits != 0 || strings.Contains(err.Error(), "refused connection") {
		t.Errorf("a refused address: %v with %d waits", err, waits)
	}
}
