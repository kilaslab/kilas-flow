// Package toomany waits out a service that answers "too many requests".
//
// A node that sends one message for each item reaches such a limit in the
// middle of its items. Failing there loses the rest, and running the workflow
// again sends the first ones a second time. A 429 is a refusal, so the same
// request can go again and nothing is done twice.
package toomany

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MaxWait is the longest wait a service may ask for and get. A longer one is
// left to the caller, whose error says how long the service asked for.
const MaxWait = time.Minute

// Do sends a request, and sends it again after the wait each 429 asks for in
// Retry-After, at most as many times as there are waits. An answer that asks
// for nothing is waited on for the wait at its place, and not at all when that
// is zero. The last answer is returned whatever it is.
func Do(client *http.Client, request *http.Request, waits []time.Duration) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		response, err := client.Do(request)
		if err != nil || response.StatusCode != http.StatusTooManyRequests || attempt >= len(waits) {
			return response, err
		}
		wait, asked := retryAfter(response.Header.Get("Retry-After"))
		if !asked {
			wait = waits[attempt]
		}
		if wait > MaxWait || (!asked && wait <= 0) {
			return response, nil
		}
		next := request.Clone(request.Context())
		if request.Body != nil && request.Body != http.NoBody {
			if request.GetBody == nil {
				return response, nil
			}
			if next.Body, err = request.GetBody(); err != nil {
				return response, nil
			}
		}
		// Read to its end, so the connection is used again.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
		_ = response.Body.Close()
		if err := sleep(request.Context(), wait); err != nil {
			return nil, err
		}
		request = next
	}
}

// retryAfter reads the header as seconds, whole or not, or as a date.
func retryAfter(header string) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseFloat(header, 64); err == nil && seconds >= 0 && seconds < 1e6 {
		return time.Duration(seconds * float64(time.Second)), true
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(time.Until(at), 0), true
	}
	return 0, false
}

func sleep(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
