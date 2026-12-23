package eino_test

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

type memStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memStore) Get(_ context.Context, id string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	return v, ok, nil
}
func (s *memStore) Set(_ context.Context, id string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id] = v
	return nil
}

type rawModel struct{ calls int32 }

func (m *rawModel) Generate(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	atomic.AddInt32(&m.calls, 1)
	if in[len(in)-1].Role == schema.Tool {
		return schema.AssistantMessage("finished: "+in[len(in)-2].Content+"|"+in[len(in)-1].Content, nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{
		{ID: "a", Function: schema.FunctionCall{Name: "safe", Arguments: "{}"}},
		{ID: "b", Function: schema.FunctionCall{Name: "pay", Arguments: `{"amount":5}`}},
	}), nil
}
func (m *rawModel) Stream(ctx context.Context, in []*schema.Message, o ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	r, err := m.Generate(ctx, in, o...)
	return schema.StreamReaderFromArray([]*schema.Message{r}), err
}

type rawTool struct {
	name string
	runs *int32
	gate bool
}

func (t rawTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name, Desc: "d"}, nil
}
func (t rawTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	if t.gate {
		if was, _, _ := tool.GetInterruptState[string](ctx); !was {
			return "", tool.StatefulInterrupt(ctx, "approve "+args, args)
		}
		if target, _, ok := tool.GetResumeContext[string](ctx); !target || ok == "" {
			return "", tool.StatefulInterrupt(ctx, "approve "+args, args)
		}
	}
	atomic.AddInt32(t.runs, 1)
	time.Sleep(20 * time.Millisecond)
	return t.name + " ok", nil
}

// Pause on one tool, throw everything away but the checkpoint bytes, resume.
func TestInterruptAndResumeAcrossProcesses(t *testing.T) {
	ctx := context.Background()
	store := &memStore{m: map[string][]byte{}}
	var safe, pay int32
	m := &rawModel{}
	build := func() *adk.Runner {
		agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Name: "a", Description: "a", Model: m,
			ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{rawTool{"safe", &safe, false}, rawTool{"pay", &pay, true}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, CheckPointStore: store})
	}
	var target string
	events := build().Query(ctx, "SECRET-PROMPT", adk.WithCheckPointID("x"))
	for {
		e, ok := events.Next()
		if !ok {
			break
		}
		if e.Err != nil {
			t.Fatal(e.Err)
		}
		if e.Action != nil && e.Action.Interrupted != nil {
			for _, c := range e.Action.Interrupted.InterruptContexts {
				if c.IsRootCause {
					target = c.ID
				}
			}
		}
	}
	raw := store.m["x"]
	t.Logf("checkpoint %d bytes, safe ran %d, pay ran %d, holds prompt in clear: %v, target %s", len(raw), safe, pay, bytes.Contains(raw, []byte("SECRET-PROMPT")), target)
	it, err := build().ResumeWithParams(ctx, "x", &adk.ResumeParams{Targets: map[string]any{target: "yes"}})
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	for {
		e, ok := it.Next()
		if !ok {
			break
		}
		if e.Err != nil {
			t.Fatal(e.Err)
		}
		if e.Output != nil && e.Output.MessageOutput != nil {
			last = e.Output.MessageOutput.Message.Content
		}
	}
	t.Logf("answer %q; safe ran %d, pay ran %d, model %d", last, safe, pay, m.calls)
	if safe != 1 || pay != 1 || m.calls != 2 {
		t.Fatal(fmt.Sprint("repeated work: ", safe, pay, m.calls))
	}
}
