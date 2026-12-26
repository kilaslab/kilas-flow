package ai_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

type countedRun struct{ waits, all atomic.Int64 }

func (run *countedRun) Waits(int64) func() {
	run.waits.Add(1)
	run.all.Add(1)
	return func() { run.waits.Add(-1) }
}

func (*countedRun) Got(int64) {}

func (*countedRun) Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, most)
}

func (*countedRun) Kept() {}

// A run only waits while its agent asks the model, and not while a tool works.
func TestAnAgentSaysThatItsRunWaitsForTheModel(t *testing.T) {
	t.Parallel()
	run := &countedRun{}
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "tool"}), openaitest.Text("done"))
	tool := funcTool{name: "tool", invoke: func(context.Context, string) (string, error) {
		if run.waits.Load() != 0 {
			t.Error("the run waits while a tool works")
		}
		return "", nil
	}}
	ctx, cancel := context.WithTimeout(awaiting.With(t.Context(), run), 10*time.Second)
	defer cancel()
	sink, _ := collect()
	result, err := ai.NewLoopRuntime().Run(ctx, agentOver(server, tool), sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "done" || run.all.Load() != 2 || run.waits.Load() != 0 {
		t.Errorf("the agent said %q after %d waits, and %d go on", result.Output, run.all.Load(), run.waits.Load())
	}
}

// lateRun has its place only a while after a step has waited.
type lateRun struct{ countedRun }

func (*lateRun) Waits(int64) func() { return func() { time.Sleep(300 * time.Millisecond) } }

// An answer that has come is one, also if the run then waits for its place for longer than
// the model may be silent.
func TestAnAnswerIsNoSilenceWhileTheRunWaitsForItsPlace(t *testing.T) {
	for _, end := range []string{"", "data: [DONE]\n\n"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"hello"}}]}`+"\n\n"+
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n"+end)
		}))
		ctx := awaiting.With(t.Context(), &lateRun{})
		answer, err := ai.NewOpenAICompatible(server.Client(), server.URL, "key").Stream(ctx, ai.ModelRequest{Model: "small", Timeout: 100 * time.Millisecond}, nil)
		if err != nil || answer.Message.Content != "hello" {
			t.Errorf("ending with %q: %q, %v", end, answer.Message.Content, err)
		}
		server.Close()
	}
}
