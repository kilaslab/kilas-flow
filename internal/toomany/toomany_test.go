package toomany

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

// refusing answers the first requests with 429 and header, then 200, and keeps
// each body it was sent.
func refusing(t *testing.T, times int, header string) (*httptest.Server, *[]string) {
	t.Helper()
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if len(bodies) <= times {
			if header != "" {
				w.Header().Set("Retry-After", header)
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	t.Cleanup(server.Close)
	return server, &bodies
}

func post(t *testing.T, ctx context.Context, server *httptest.Server, waits ...time.Duration) (int, error) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := Do(server.Client(), request, waits)
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func TestARateLimitIsWaitedOut(t *testing.T) {
	for name, test := range map[string]struct {
		refusals int
		header   string
		waits    []time.Duration
		status   int
		sent     int
	}{
		"the service says how long":       {2, "0.01", make([]time.Duration, 3), 200, 3},
		"the service says a passed date":  {1, "Wed, 21 Oct 2015 07:28:00 GMT", make([]time.Duration, 1), 200, 2},
		"the service says nothing":        {1, "", []time.Duration{time.Millisecond}, 200, 2},
		"it says nothing and nor do we":   {1, "", make([]time.Duration, 3), 429, 1},
		"it never lets up":                {9, "0", make([]time.Duration, 3), 429, 4},
		"it asks for longer than we wait": {1, "3600", make([]time.Duration, 3), 429, 1},
	} {
		t.Run(name, func(t *testing.T) {
			server, bodies := refusing(t, test.refusals, test.header)
			status, err := post(t, context.Background(), server, test.waits...)
			if err != nil || status != test.status || len(*bodies) != test.sent {
				t.Fatalf("status %d, error %v after %d requests, want %d after %d", status, err, len(*bodies), test.status, test.sent)
			}
			for _, body := range *bodies {
				if body != "hello" {
					t.Errorf("sent %q, want the whole body every time", body)
				}
			}
		})
	}
}

func TestAWaitEndsWithTheRun(t *testing.T) {
	server, bodies := refusing(t, 1, "50")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := post(t, ctx, server, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the end of the run", err)
	}

	// A run whose time is up before the wait is over hears of the limit, and
	// does not use up its time.
	*bodies = nil
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	started := time.Now()
	if status, err := post(t, ctx, server, 0); err != nil || status != http.StatusTooManyRequests || time.Since(started) > 5*time.Second {
		t.Errorf("status %d, error %v after %v, want the refusal at once", status, err, time.Since(started))
	}
}

// Every run that waits has one of the few places runs have, so a service that
// refuses everybody holds up only some of them.
func TestFewWaitLongAtOnce(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "50")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	refused, ended := make(chan int, 10), make(chan error, 10)
	for range 10 {
		go func() {
			status, err := post(t, ctx, server, 0)
			if err != nil {
				ended <- err
				return
			}
			refused <- status
		}()
	}
	for range 7 {
		select {
		case <-refused:
		case <-time.After(10 * time.Second):
			t.Fatal("more than three calls wait, want the others to hear of the limit")
		}
	}
	cancel()
	for range 3 {
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want the end of the run", err)
		}
	}
	if len(longWaits) != 0 {
		t.Errorf("%d places are still taken", len(longWaits))
	}
}

// waiting counts the runs that wait without a place.
type waiting struct{ now, most int }

func (run *waiting) Waits(int64) func() {
	run.now++
	run.most = max(run.most, run.now)
	return func() { run.now-- }
}
func (*waiting) Got(int64) {}
func (*waiting) Kept()     {}
func (*waiting) Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, most)
}

// A run needs no place while it waits for the answer, nor until it may ask again.
func TestARunWaitsWithoutItsPlace(t *testing.T) {
	server, bodies := refusing(t, 2, "0.01")
	run := &waiting{}
	status, err := post(t, awaiting.With(t.Context(), run), server, make([]time.Duration, 3)...)
	if err != nil || status != 200 || len(*bodies) != 3 {
		t.Fatalf("status %d, error %v after %d requests", status, err, len(*bodies))
	}
	if run.now != 0 || run.most != 1 {
		t.Errorf("it waited %d times at once and still does %d times, want one after the other", run.most, run.now)
	}
}
