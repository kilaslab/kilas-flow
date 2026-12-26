package nodes

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// A quota that is used up for the day refuses every item of a step that goes on
// after an error. Only the first is worth the whole round of waits.
func TestAGoogleQuotaThatIsUsedUpIsWaitedForOnce(t *testing.T) {
	t.Parallel()
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	google := NewGoogleClient(safehttp.DefaultPolicy())
	google.client = server.Client()
	google.rateLimitWaits = []time.Duration{time.Millisecond, 2 * time.Millisecond}
	for _, step := range []struct {
		credential string
		want       int64
	}{{"tenant/mail", 3}, {"tenant/mail", 1}, {"tenant/other", 3}} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		asked.Store(0)
		response, err := google.send(request, step.credential)
		if err != nil || response.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("send() = %v, %v, want the refusal", response, err)
		}
		_ = response.Body.Close()
		if got := asked.Load(); got != step.want {
			t.Errorf("%s was asked for %d times, want %d", step.credential, got, step.want)
		}
	}
}
