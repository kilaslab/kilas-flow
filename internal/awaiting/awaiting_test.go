package awaiting_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

// watched is a run that notes what its steps say.
type watched struct {
	mu         sync.Mutex
	now, all   int
	holds, got int64
}

func (run *watched) Waits(holds int64) func() {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.now, run.all, run.holds = run.now+1, run.all+1, holds
	return func() {
		run.mu.Lock()
		defer run.mu.Unlock()
		run.now--
	}
}

func (run *watched) Got(bytes int64) {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.got += bytes
}

func (*watched) Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, most)
}

func (run *watched) Kept() { run.Got(-run.got) }

func (run *watched) waits() bool {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.now == 1
}

// A step waits from its request until the last of the answer has come, and never where it
// said that it holds something.
func TestARequestWaitsUntilItsAnswerHasCome(t *testing.T) {
	run := &watched{}
	during := make(chan bool, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		during <- run.waits()
		if request.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		}
		_, _ = io.WriteString(w, strings.Repeat("x", 1024))
		w.(http.Flusher).Flush()
		time.Sleep(20 * time.Millisecond)
		during <- run.waits()
		if request.URL.Path != "/" {
			_, _ = io.WriteString(w, strings.Repeat("x", 199<<10))
		}
	}))
	defer server.Close()
	ask := func(ctx context.Context, path string, body io.Reader) *http.Response {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		response, err := awaiting.Do(server.Client(), request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	ctx := awaiting.With(t.Context(), run)
	for _, test := range []struct {
		name, path string
		ctx        context.Context
		body       io.Reader
		waits      bool
		holds, got int64
	}{
		{"nothing sent", "/", ctx, nil, true, 0, 1024},
		{"a long answer", "/long", ctx, strings.NewReader("1234"), true, 12, 200 << 10},
		{"events that stream", "/stream", ctx, nil, true, 0, 200 << 10 / 16},
		{"much sent", "/", ctx, strings.NewReader(strings.Repeat("x", 1<<20+1)), false, 0, 1024},
		{"nobody knows how much", "/", ctx, io.MultiReader(strings.NewReader("x")), false, 0, 1024},
		{"a step that others wait for", "/", awaiting.Stay(ctx), nil, false, 0, 0},
		{"nobody listens", "/", awaiting.Stay(t.Context()), nil, false, 0, 0},
	} {
		run.all, run.holds, run.got = 0, 0, 0
		response := ask(test.ctx, test.path, test.body)
		if first := <-during; first != test.waits {
			t.Errorf("%s: it waits for the answer: %t", test.name, first)
		}
		contents, err := io.ReadAll(response.Body)
		if second := <-during; second != test.waits {
			t.Errorf("%s: it waits for the rest: %t", test.name, second)
		}
		if err != nil || len(contents) < 1000 || run.waits() || run.holds != test.holds || run.got != test.got {
			t.Errorf("%s: %d bytes came with %v, of which it said %d. It held %d and still waits: %t", test.name, len(contents), err, run.got, run.holds, run.waits())
		}
		if response.Body.Close(); run.now != 0 {
			t.Errorf("%s: %d steps wait in the end", test.name, run.now)
		}
	}
	// One that reads no body goes on once it is closed, and one without an answer at once.
	response := ask(ctx, "/", nil)
	if !run.waits() {
		t.Error("it goes on before its answer has come")
	}
	response.Body.Close()
	server.Close()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if _, err := awaiting.Do(server.Client(), request); err == nil || run.now != 0 {
		t.Errorf("without an answer, %v: %d steps wait", err, run.now)
	}
}

func TestAPauseWaits(t *testing.T) {
	run := &watched{}
	ctx, cancel := context.WithCancel(awaiting.With(t.Context(), run))
	if err := awaiting.Pause(ctx, time.Millisecond); err != nil || run.all != 1 || run.now != 0 {
		t.Errorf("Pause() = %v, %d waited", err, run.all)
	}
	if err := awaiting.Pause(ctx, 0); err != nil || run.all != 1 {
		t.Errorf("no pause: %v, %d waited", err, run.all)
	}
	cancel()
	if err := awaiting.Pause(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled pause: %v", err)
	}
	if err := awaiting.Pause(t.Context(), time.Millisecond); err != nil {
		t.Error(err)
	}
}
