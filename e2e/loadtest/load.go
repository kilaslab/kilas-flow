package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SendResult is the generator's record of one delivery.
type SendResult struct {
	Tenant  int
	Stage   int
	At      time.Duration // scheduled offset
	Lag     time.Duration // how late the send started against the schedule
	Latency time.Duration // request written to response read
	Status  int           // 0 when the request failed at the transport
	Problem string        // body excerpt for a non-2xx, or the transport error
}

// RunLoad delivers the schedule open loop. Each arrival is sent at its
// scheduled instant on its own goroutine, up to maxInFlight at once; when the
// cap is reached the next send waits, and that wait shows up as Lag, so a
// generator that could not keep up is visible in the result instead of
// silently lowering the offered load.
func RunLoad(ctx context.Context, start time.Time, arrivals []Arrival, tenants []ProvisionedTenant, baseURL string, maxInFlight int) []SendResult {
	transport := &http.Transport{
		MaxIdleConns:        maxInFlight,
		MaxIdleConnsPerHost: maxInFlight,
		IdleConnTimeout:     90 * time.Second,
		DisableCompression:  true,
	}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	defer transport.CloseIdleConnections()

	results := make([]SendResult, len(arrivals))
	slots := make(chan struct{}, maxInFlight)
	var wg sync.WaitGroup
	for i, arrival := range arrivals {
		due := start.Add(arrival.At)
		if wait := time.Until(due); wait > 0 {
			select {
			case <-ctx.Done():
				wg.Wait()
				return results[:i]
			case <-time.After(wait):
			}
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(i int, arrival Arrival, due time.Time) {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = send(ctx, client, baseURL+tenants[arrival.Tenant].WebhookURL, i, arrival, due)
		}(i, arrival, due)
	}
	wg.Wait()
	return results
}

func send(ctx context.Context, client *http.Client, target string, seq int, arrival Arrival, due time.Time) SendResult {
	result := SendResult{Tenant: arrival.Tenant, Stage: arrival.Stage, At: arrival.At}
	sent := time.Now()
	result.Lag = sent.Sub(due)
	body := []byte(`{"seq":` + strconv.Itoa(seq) + `,"sentUnixNano":` + strconv.FormatInt(sent.UnixNano(), 10) + `}`)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		result.Problem = err.Error()
		return result
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		result.Latency = time.Since(sent)
		result.Problem = "transport: " + err.Error()
		return result
	}
	payload, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	response.Body.Close()
	result.Latency = time.Since(sent)
	result.Status = response.StatusCode
	if response.StatusCode/100 != 2 {
		result.Problem = strings.TrimSpace(string(payload))
		if retry := response.Header.Get("Retry-After"); retry != "" {
			result.Problem = "Retry-After: " + retry + "; " + result.Problem
		}
		if len(result.Problem) > 240 {
			result.Problem = result.Problem[:240]
		}
	}
	return result
}

// ProblemKey groups a failed delivery for counting: its status and, for a
// transport failure, the error with the request-specific URL left out.
func ProblemKey(result SendResult) string {
	if result.Status != 0 {
		return strconv.Itoa(result.Status)
	}
	problem := result.Problem
	// "Post \"http://…/webhook/<route>\": dial tcp …" → keep what follows the URL.
	if index := strings.Index(problem, "\": "); index >= 0 {
		problem = "transport: " + problem[index+3:]
	}
	return problem
}

func describeProblems(results []SendResult) (counts map[string]int, examples map[string]string) {
	counts = map[string]int{}
	examples = map[string]string{}
	for _, result := range results {
		if result.Status/100 == 2 {
			continue
		}
		key := ProblemKey(result)
		counts[key]++
		if _, seen := examples[key]; !seen {
			examples[key] = result.Problem
		}
	}
	return counts, examples
}

func ratePerSecond(count int, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return roundTo(float64(count)/window.Seconds(), 2)
}

func roundTo(value float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(value*scale) / scale
}

func formatDuration(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }
