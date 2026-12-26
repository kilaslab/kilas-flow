package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// slowEngine does what the slow workflow does. mixed gives every caller the
// result of the next run.
func slowEngine(t *testing.T, stub string, mixed int) *httptest.Server {
	t.Helper()
	get := func(url string) map[string]any {
		response, err := http.Get(url)
		if err != nil {
			t.Error(err)
			return nil
		}
		defer response.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(response.Body).Decode(&body)
		return body
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct{ ID, Ms int }
		_ = json.NewDecoder(r.Body).Decode(&input)
		result := get(fmt.Sprintf("%s/slow?id=%d&ms=%d", stub, input.ID+mixed, input.Ms))
		result["done"] = "yes"
		_ = json.NewEncoder(w).Encode(result)
		get(fmt.Sprintf("%s/finish?id=%d&answer=%v", stub, input.ID, result["answer"]))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSlowRunsAreHeldToTheirOwnAnswer(t *testing.T) {
	t.Parallel()
	for _, check := range []struct{ mixed, right int }{{0, 5}, {1, 0}} {
		var options Options
		if err := startStub(&options, 0); err != nil {
			t.Fatal(err)
		}
		shots, err := slowShots(5, 20*time.Millisecond, 60*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		engine := slowEngine(t, "http://"+options.Stub, check.mixed)
		result := Burst(t.Context(), engine.URL, shots, time.Minute)
		if result.Completed != check.right || result.failures() != 5-check.right {
			t.Errorf("mixed by %d: %d right and %v, want %d right", check.mixed, result.Completed, result.Errors, check.right)
		}
		if check.right > 0 && (result.P50 < 20 || result.Max < 60) {
			t.Errorf("the answers took %v and %v ms, less than the service does", result.P50, result.Max)
		}
		engine.Close() // waits for the reports
		finished, last, wrong := options.slow.progress()
		if finished != check.right || wrong != 5-check.right || last.IsZero() != (check.right == 0) {
			t.Errorf("mixed by %d: %d finished, %d wrong, the last at %v", check.mixed, finished, wrong, last)
		}
	}
}

func TestSteadyDoesNotWaitForAnswers(t *testing.T) {
	t.Parallel()
	var arrived atomic.Int64
	release, stop := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if arrived.Add(1) == 10 {
			close(stop)
			close(release)
		}
		<-release
		_, _ = w.Write([]byte(`{"v":"ok"}`))
	}))
	defer server.Close()
	one, err := newShot(map[string]any{}, map[string]any{"v": "ok"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	result := Steady(ctx, server.URL, one, 100, stop)
	if result.Completed < 10 || int64(result.Completed) != arrived.Load() || result.failures() != 0 {
		t.Errorf("%d answers for %d requests, errors %v", result.Completed, arrived.Load(), result.Errors)
	}
}

// TestTheModelNeedsTheToolsResult plays an agent: the answer the check wants
// comes only from a conversation that ran the tool.
func TestTheModelNeedsTheToolsResult(t *testing.T) {
	t.Parallel()
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply { return answerChat(request, 0) })
	ask := func(messages ...map[string]any) map[string]any {
		body, _ := json.Marshal(map[string]any{"model": "stub-model", "messages": messages, "tools": []any{map[string]any{
			"type": "function", "function": map[string]any{"name": "Calculator", "parameters": map[string]any{
				"type": "object", "properties": map[string]any{"input": map[string]any{"type": "string"}},
			}},
		}}})
		response, err := http.Post(server.BaseURL()+"/chat/completions", "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		var answer struct {
			Choices []struct{ Message map[string]any }
		}
		if err := json.Unmarshal(raw, &answer); err != nil || len(answer.Choices) != 1 {
			t.Fatalf("%v: %s", err, raw)
		}
		return answer.Choices[0].Message
	}
	question := map[string]any{"role": "user", "content": "chat 5"}
	turn := ask(question)
	call := turn["tool_calls"].([]any)[0].(map[string]any)
	if got := call["function"].(map[string]any)["arguments"]; got != `{"input":"5 * 7 + 3"}` {
		t.Errorf("the tool is called with %v", got)
	}
	for result, right := range map[string]bool{"38": true, `[{"response":"38"}]`: true, "error": false} {
		answer := ask(question, turn, map[string]any{"role": "tool", "tool_call_id": call["id"], "content": result})
		shots, err := chatShots(6)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"output": answer["content"]})
		if err := shots[5].check.ok(body); (err == nil) != right {
			t.Errorf("a tool that says %s: %v", result, err)
		}
	}
}
