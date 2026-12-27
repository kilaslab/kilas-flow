package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every workflow gets its turn, and one that answers for another is a failure.
func TestManyWorkflowsAreCalledInTurns(t *testing.T) {
	t.Parallel()
	calls := make([]int, 10)
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		var index int
		_, _ = fmt.Sscanf(r.URL.Path, "/many-%d", &index)
		mu.Lock()
		calls[index]++
		mu.Unlock()
		if index == 3 {
			index = 4
		}
		_, _ = fmt.Fprintf(w, `{"text":"ADA has %d in %d","name":"ADA","total":%d}`, 42+index, index, 42+index)
	}))
	defer server.Close()
	targets := make([]target, len(calls))
	for index := range targets {
		body, check, err := request(manyWorkload(index))
		if err != nil {
			t.Fatal(err)
		}
		targets[index] = target{fmt.Sprintf("%s/many-%d", server.URL, index), shot{body, check}}
	}
	result := Drive(t.Context(), targets, 4, 200*time.Millisecond)
	total := 0
	for index, count := range calls {
		total += count
		if count == 0 || count < calls[0]-1 || count > calls[0]+1 {
			t.Errorf("workflow %d got %d calls, the first %d", index, count, calls[0])
		}
	}
	if result.failures() != calls[3] || result.Completed != total-calls[3] {
		t.Errorf("%d right and %d wrong of %d, with %d from the wrong workflow", result.Completed, result.failures(), total, calls[3])
	}
	for message := range result.Errors {
		if !strings.HasPrefix(message, "wrong answer") {
			t.Error(message)
		}
	}
}
