package safehttp_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Every request says that it waits, until the answer begins and while its body comes.
func TestARequestSaysThatItWaits(t *testing.T) {
	var waiting atomic.Int64
	during := make(chan int64, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		during <- waiting.Load()
		_, _ = io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		during <- waiting.Load()
		_, _ = io.WriteString(w, "last")
	}))
	defer server.Close()
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	ctx := awaiting.With(t.Context(), func() func() {
		waiting.Add(1)
		return func() { waiting.Add(-1) }
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := safehttp.NewClient(policy).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if now := waiting.Load(); now != 0 {
		t.Errorf("%d wait while the answer is looked at", now)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "firstlast" {
		t.Fatalf("the body is %q, %v", body, err)
	}
	if before, between := <-during, <-during; before != 1 || between != 1 || waiting.Load() != 0 {
		t.Errorf("%d waited for the answer, %d for the rest of it and %d still do", before, between, waiting.Load())
	}
}
