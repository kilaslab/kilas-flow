package poller_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

type memoryCursors struct {
	due      []repository.DuePoll
	complete []string
}

func (store *memoryCursors) ClaimDue(context.Context, time.Time, string, time.Duration, ...string) ([]repository.DuePoll, error) {
	if len(store.due) == 0 {
		return nil, nil
	}
	next := store.due[0]
	store.due = store.due[1:]
	return []repository.DuePoll{next}, nil
}

func (store *memoryCursors) Complete(_ context.Context, due repository.DuePoll, cursor string, _ time.Time, _ string) error {
	store.complete = append(store.complete, due.Cursor.ID+":"+cursor)
	return nil
}

func (store *memoryCursors) Postpone(_ context.Context, due repository.DuePoll, _ time.Time, _ string, problem triggerproblem.Code) error {
	store.complete = append(store.complete, due.Cursor.ID+" postponed: "+string(problem))
	return nil
}

func (store *memoryCursors) Defer(_ context.Context, due repository.DuePoll, _ time.Time, _ string) error {
	store.complete = append(store.complete, due.Cursor.ID+" deferred")
	return nil
}

func (store *memoryCursors) Extend(context.Context, repository.DuePoll, time.Time, string) (bool, error) {
	return true, nil
}

func (store *memoryCursors) Release(_ context.Context, due repository.DuePoll, _ string) error {
	store.complete = append(store.complete, due.Cursor.ID+" released")
	return nil
}

type memoryVersions struct {
	document workflow.Document
}

func (store memoryVersions) GetVersionByID(context.Context, repository.TenantScope, string, string) (workflow.Version, error) {
	return workflow.Version{Document: store.document}, nil
}

type onceHandler struct {
	items []workflow.Item
}

func (handler onceHandler) Poll(context.Context, poller.Claim) ([]workflow.Item, string, error) {
	return handler.items, "next", nil
}

func TestTickQueuesOneExecutionPerItemAndAdvancesTheCursor(t *testing.T) {
	t.Parallel()

	document := workflow.Document{
		Nodes: []workflow.Node{{
			ID: "gmail", Name: "Gmail Trigger", Type: "kilasflow.gmailTrigger", TypeVersion: workflow.V(1),
		}},
	}
	queued := 0
	service, err := poller.New(poller.Options{
		Cursors: &memoryCursors{due: []repository.DuePoll{{
			Cursor: repository.PollCursor{
				ID: "poll-1", TenantID: "t", WorkflowID: "wf", NodeID: "gmail",
				NodeType: "kilasflow.gmailTrigger", Interval: time.Minute,
			},
			WorkflowVersionID: "ver",
		}}},
		Versions: memoryVersions{document: document},
		Handlers: map[string]poller.Handler{
			"kilasflow.gmailTrigger": onceHandler{items: []workflow.Item{
				{JSON: map[string]any{"id": "m1"}},
				{JSON: map[string]any{"id": "m2"}},
			}},
		},
		Queue: func(context.Context, string, string, string, string, string, json.RawMessage) error {
			queued++
			return nil
		},
		Request:  func(string) engine.Request { return engine.Request{} },
		WorkerID: "test",
		Clock:    func() time.Time { return time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	count, err := service.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if count != 2 || queued != 2 {
		t.Fatalf("queued %d (return %d), want 2", queued, count)
	}
}

func TestTickKeepsTheOldCursorWhenQueueFails(t *testing.T) {
	t.Parallel()

	document := workflow.Document{
		Nodes: []workflow.Node{{
			ID: "gmail", Name: "Gmail Trigger", Type: "kilasflow.gmailTrigger", TypeVersion: workflow.V(1),
		}},
	}
	cursors := &memoryCursors{due: []repository.DuePoll{{
		Cursor: repository.PollCursor{
			ID: "poll-1", TenantID: "t", WorkflowID: "wf", NodeID: "gmail",
			NodeType: "kilasflow.gmailTrigger", Interval: time.Minute, Cursor: "old",
		},
		WorkflowVersionID: "ver",
	}}}
	service, err := poller.New(poller.Options{
		Cursors:  cursors,
		Versions: memoryVersions{document: document},
		Handlers: map[string]poller.Handler{
			"kilasflow.gmailTrigger": onceHandler{items: []workflow.Item{
				{JSON: map[string]any{"id": "m1"}},
			}},
		},
		Queue: func(context.Context, string, string, string, string, string, json.RawMessage) error {
			return errors.New("queue down")
		},
		Request:  func(string) engine.Request { return engine.Request{} },
		WorkerID: "test",
		Clock:    func() time.Time { return time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	count, err := service.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if count != 0 {
		t.Fatalf("queued %d, want 0", count)
	}
	if len(cursors.complete) != 1 || cursors.complete[0] != "poll-1 postponed: other" {
		t.Fatalf("complete = %v, want the old cursor retained", cursors.complete)
	}
}

type panickingHandler struct{}

func (panickingHandler) Poll(context.Context, poller.Claim) ([]workflow.Item, string, error) {
	panic("a bug")
}

// A trigger that panics while it is polled used to end the server. It is a
// failed poll: its cursor stays, and the other triggers get their turn.
func TestAPanicInAPollFailsThatPollAlone(t *testing.T) {
	t.Parallel()
	document := workflow.Document{Nodes: []workflow.Node{{ID: "bad", Type: "test.bad"}, {ID: "good", Type: "test.good"}}}
	due := func(id string) repository.DuePoll {
		return repository.DuePoll{WorkflowVersionID: "ver", Cursor: repository.PollCursor{ID: id, TenantID: "t", WorkflowID: "wf", NodeID: id, NodeType: "test." + id, Cursor: "old"}}
	}
	cursors, queued := &memoryCursors{due: []repository.DuePoll{due("bad"), due("good")}}, 0
	service, err := poller.New(poller.Options{
		Cursors: cursors, Versions: memoryVersions{document: document}, WorkerID: "test", Logger: slog.New(slog.DiscardHandler),
		Handlers: map[string]poller.Handler{"test.bad": panickingHandler{}, "test.good": onceHandler{items: []workflow.Item{{JSON: map[string]any{}}}}},
		Queue: func(context.Context, string, string, string, string, string, json.RawMessage) error {
			queued++
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if count, err := service.Tick(context.Background()); err != nil || count != 1 || queued != 1 {
		t.Errorf("Tick() = (%d, %v), queued = %d, want the good trigger's item", count, err, queued)
	}
	if !slices.Equal(cursors.complete, []string{"bad postponed: other", "good:next"}) {
		t.Errorf("complete = %v", cursors.complete)
	}
}

type pollFunc func(context.Context, poller.Claim) ([]workflow.Item, string, error)

func (poll pollFunc) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	return poll(ctx, claim)
}

// lockedCursors is memoryCursors for polls that run beside each other. It keeps
// the moment each was claimed at.
type lockedCursors struct {
	mu sync.Mutex
	memoryCursors
	claimed []time.Time
}

func (store *lockedCursors) ClaimDue(ctx context.Context, now time.Time, worker string, lease time.Duration, without ...string) ([]repository.DuePoll, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	due, err := store.memoryCursors.ClaimDue(ctx, now, worker, lease, without...)
	if len(due) > 0 {
		store.claimed = append(store.claimed, now)
	}
	return due, err
}

func (store *lockedCursors) Complete(ctx context.Context, due repository.DuePoll, cursor string, next time.Time, worker string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.memoryCursors.Complete(ctx, due, cursor, next, worker)
}

// A service that does not answer keeps only its own trigger waiting. The others
// poll meanwhile, and the lease of each counts from the moment it was claimed.
func TestASlowPollDoesNotHoldUpTheOthers(t *testing.T) {
	t.Parallel()

	due := func(id, kind string) repository.DuePoll {
		return repository.DuePoll{WorkflowVersionID: "ver", Cursor: repository.PollCursor{
			ID: id, TenantID: "t", WorkflowID: "wf", NodeID: id, NodeType: kind, Interval: time.Minute,
		}}
	}
	cursors := &lockedCursors{memoryCursors: memoryCursors{due: []repository.DuePoll{due("silent", "slow"), due("feed", "quick")}}}
	answered := make(chan struct{})
	service, err := poller.New(poller.Options{
		Cursors: cursors,
		Versions: memoryVersions{document: workflow.Document{Nodes: []workflow.Node{
			{ID: "silent", Name: "Silent", Type: "slow"}, {ID: "feed", Name: "Feed", Type: "quick"},
		}}},
		Handlers: map[string]poller.Handler{
			"slow": pollFunc(func(context.Context, poller.Claim) ([]workflow.Item, string, error) {
				select {
				case <-answered:
					return nil, "late", nil
				case <-time.After(15 * time.Second):
					return nil, "", errors.New("the other trigger never polled")
				}
			}),
			"quick": pollFunc(func(context.Context, poller.Claim) ([]workflow.Item, string, error) {
				close(answered)
				return nil, "read", nil
			}),
		},
		Queue: func(context.Context, string, string, string, string, string, json.RawMessage) error { return nil },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, err := service.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	slices.Sort(cursors.complete)
	if want := []string{"feed:read", "silent:late"}; !slices.Equal(cursors.complete, want) {
		t.Errorf("polls ended as %v, want %v", cursors.complete, want)
	}
	if len(cursors.claimed) != 2 || cursors.claimed[1].Sub(cursors.claimed[0]) < time.Second {
		t.Errorf("claimed at %v, want the second at its own moment", cursors.claimed)
	}
}
