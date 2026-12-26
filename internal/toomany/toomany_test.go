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
	server, _ := refusing(t, 1, "50")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := post(t, ctx, server, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the end of the run", err)
	}
}
