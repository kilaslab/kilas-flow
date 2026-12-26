package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// LoadResult is one measurement, by default closed-loop: a fixed number of
// callers, each sending its next request as soon as the previous one was
// answered in full. The latencies are those of the correct answers.
type LoadResult struct {
	Callers   int            `json:"callers"`
	Seconds   float64        `json:"seconds"`
	Completed int            `json:"completed"`
	PerSecond float64        `json:"perSecond"`
	P50       float64        `json:"p50Ms"`
	P95       float64        `json:"p95Ms"`
	P99       float64        `json:"p99Ms"`
	Max       float64        `json:"maxMs"`
	Errors    map[string]int `json:"errors,omitempty"`
}

// percentile is nearest-rank over an ascending slice.
func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[min(max(index, 0), len(sorted)-1)]
}

// checker accepts an answer that equals the expectation. An answer that is
// byte-identical to one already accepted skips the parse, which keeps the
// generator cheap on the large bodies.
type checker struct {
	want string
	mu   sync.RWMutex
	good []byte
}

func (c *checker) ok(body []byte) error {
	c.mu.RLock()
	same := c.good != nil && bytes.Equal(c.good, body)
	c.mu.RUnlock()
	if same {
		return nil
	}
	got, err := canonical(body)
	if err != nil {
		return fmt.Errorf("not JSON: %.120s", body)
	}
	if got != c.want {
		return fmt.Errorf("wrong answer: %.200s", got)
	}
	c.mu.Lock()
	c.good = bytes.Clone(body)
	c.mu.Unlock()
	return nil
}

func newClient(callers int) *http.Client {
	return &http.Client{
		Timeout:   60 * time.Second,
		Transport: &http.Transport{MaxIdleConns: callers, MaxIdleConnsPerHost: callers, DisableCompression: true},
	}
}

func deliver(ctx context.Context, client *http.Client, url string, payload []byte, check *checker) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d: %.120s", response.StatusCode, body)
	}
	return check.ok(body)
}

func (r LoadResult) failures() int {
	total := 0
	for _, count := range r.Errors {
		total += count
	}
	return total
}

// target is a webhook with the request it gets and the answer it owes.
type target struct {
	url string
	shot
}

// Drive runs callers against the targets, in turns, for the duration. Requests in
// flight at the end are finished and counted, and the clock stops when the last one
// lands, so a slow engine is not credited with work it had not done.
func Drive(ctx context.Context, targets []target, callers int, duration time.Duration) LoadResult {
	client := newClient(callers)
	defer client.CloseIdleConnections()
	samples := make([][]float64, callers)
	failures := map[string]int{}
	var mu sync.Mutex
	var stop atomic.Bool
	var turn atomic.Int64
	var wg sync.WaitGroup
	started := time.Now()
	timer := time.AfterFunc(duration, func() { stop.Store(true) })
	defer timer.Stop()
	for caller := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() && ctx.Err() == nil {
				at := targets[int(turn.Add(1)-1)%len(targets)]
				begin := time.Now()
				err := deliver(ctx, client, at.url, at.payload, at.check)
				if err != nil {
					message := err.Error()
					mu.Lock()
					failures[message[:min(len(message), 160)]]++
					mu.Unlock()
					time.Sleep(10 * time.Millisecond)
					continue
				}
				samples[caller] = append(samples[caller], float64(time.Since(begin).Microseconds())/1000)
			}
		}()
	}
	wg.Wait()
	return summary(callers, time.Since(started), slices.Concat(samples...), failures)
}

// summary sorts all, the latencies of the correct answers.
func summary(callers int, elapsed time.Duration, all []float64, failures map[string]int) LoadResult {
	slices.Sort(all)
	result := LoadResult{
		Callers: callers, Seconds: elapsed.Seconds(), Completed: len(all), PerSecond: float64(len(all)) / elapsed.Seconds(),
		P50: percentile(all, 0.50), P95: percentile(all, 0.95), P99: percentile(all, 0.99), Max: percentile(all, 1),
	}
	if len(failures) > 0 {
		result.Errors = failures
	}
	return result
}
