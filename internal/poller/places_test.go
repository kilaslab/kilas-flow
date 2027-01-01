package poller_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// plannedCursors are triggers that are due at a time, the longest due first.
type plannedCursors struct {
	mu     sync.Mutex
	due    []repository.DuePoll
	leased map[string]bool
}

func (store *plannedCursors) plan(tenant, id, kind string, at time.Time) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.due = append(store.due, repository.DuePoll{WorkflowVersionID: "ver", Cursor: repository.PollCursor{
		ID: id, TenantID: tenant, WorkflowID: "wf", NodeID: kind, NodeType: kind, Cursor: "read", Interval: time.Hour, NextPollAt: &at,
	}})
}

func (store *plannedCursors) ClaimDue(_ context.Context, now time.Time, _ string, _ time.Duration, without ...string) ([]repository.DuePoll, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	slices.SortStableFunc(store.due, func(left, right repository.DuePoll) int {
		return left.Cursor.NextPollAt.Compare(*right.Cursor.NextPollAt)
	})
	for _, due := range store.due {
		if !due.Cursor.NextPollAt.After(now) && !store.leased[due.Cursor.ID] && !slices.Contains(without, due.Cursor.TenantID) {
			store.leased[due.Cursor.ID] = true
			return []repository.DuePoll{due}, nil
		}
	}
	return nil, nil
}

func (store *plannedCursors) Extend(context.Context, repository.DuePoll, time.Time, string) (bool, error) {
	return true, nil
}
func (store *plannedCursors) Release(context.Context, repository.DuePoll, string) error { return nil }
func (store *plannedCursors) Complete(_ context.Context, due repository.DuePoll, _ string, next time.Time, _ string) error {
	return store.end(due, next)
}
func (store *plannedCursors) Postpone(_ context.Context, due repository.DuePoll, next time.Time, _ string, _ triggerproblem.Code) error {
	return store.end(due, next)
}
func (store *plannedCursors) Defer(_ context.Context, due repository.DuePoll, next time.Time, _ string) error {
	return store.end(due, next)
}
func (store *plannedCursors) end(due repository.DuePoll, next time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	delete(store.leased, due.Cursor.ID)
	for index := range store.due {
		if store.due[index].Cursor.ID == due.Cursor.ID {
			store.due[index].Cursor.NextPollAt = &next
		}
	}
	return nil
}

// beside runs a poller whose "silent" triggers answer never and whose "quick" ones
// answer at once, and notes when each poll began.
type beside struct {
	cursors *plannedCursors
	service *poller.Service

	mu            sync.Mutex
	running, most int
	// began is each poll in its order, and at when each trigger polled first.
	start time.Time
	began []string
	at    map[string]time.Duration
}

// goOn runs the poller for a while. A trigger that fails is due again a minute
// later, so there is always more to do.
func (run *beside) goOn(period time.Duration) {
	ctx, stop := context.WithTimeout(context.Background(), period)
	defer stop()
	_, _ = run.service.Tick(ctx)
}

func newBeside(t *testing.T, places int) *beside {
	t.Helper()
	run := &beside{cursors: &plannedCursors{leased: map[string]bool{}}, start: time.Now(), at: map[string]time.Duration{}}
	poll := func(answer func(context.Context) error) pollFunc {
		return func(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
			run.mu.Lock()
			run.running++
			run.most = max(run.most, run.running)
			run.began = append(run.began, claim.Cursor.ID)
			if _, known := run.at[claim.Cursor.ID]; !known {
				run.at[claim.Cursor.ID] = time.Since(run.start)
			}
			run.mu.Unlock()
			defer func() {
				run.mu.Lock()
				run.running--
				run.mu.Unlock()
			}()
			return nil, "read", answer(ctx)
		}
	}
	service, err := poller.New(poller.Options{
		Cursors: run.cursors, Places: places, Logger: slog.New(slog.DiscardHandler), Clock: time.Now,
		Versions: memoryVersions{document: workflow.Document{Nodes: []workflow.Node{{ID: "silent"}, {ID: "quick"}}}},
		Handlers: map[string]poller.Handler{
			"silent": poll(func(ctx context.Context) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(30 * time.Second):
					return errors.New("no answer")
				}
			}),
			"quick": poll(func(context.Context) error { return nil }),
		},
		Queue: func(context.Context, string, string, string, string, json.RawMessage) error { return nil },
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	run.service = service
	return run
}

// However many services do not answer, no more polls run than there are places,
// and with one place they run one after the other.
func TestNoMorePollsRunThanThereArePlaces(t *testing.T) {
	for _, places := range []int{1, 3} {
		synctest.Test(t, func(t *testing.T) {
			run := newBeside(t, places)
			for index := range 9 {
				run.cursors.plan(fmt.Sprint("tenant", index%4), fmt.Sprint("silent", index), "silent", time.Now())
			}
			run.goOn(10 * time.Minute)
			if run.most != places || len(run.at) != 9 {
				t.Errorf("%d triggers polled, %d at once; want 9 and %d", len(run.at), run.most, places)
			}
		})
	}
}

// A workspace with half of the places comes after the others. It takes more only
// while nobody else waits, and gives them up as its polls end.
func TestOneWorkspaceDoesNotTakeEveryPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := newBeside(t, 4)
		now := time.Now()
		for index := range 40 {
			run.cursors.plan("dead", fmt.Sprintf("dead%02d", index), "silent", now.Add(-time.Minute))
		}
		run.cursors.plan("other", "first", "quick", now)
		run.cursors.plan("other", "later", "quick", now.Add(time.Minute))
		run.goOn(5 * time.Minute)
		if order := run.began[:4]; !slices.Equal(order, []string{"dead00", "dead01", "first", "dead02"}) {
			t.Errorf("polls began in the order %v", order)
		}
		// Forty dead services have work for every place all the time. A trigger of
		// another workspace that becomes due waits for the next of them to end.
		if waited := run.at["later"] - time.Minute; waited < 0 || waited > 30*time.Second {
			t.Errorf("the other workspace's trigger waited %v", waited)
		}
	})
}

// A poll whose claim ran out while it fetched stores nothing: the trigger was
// polled again by then, whether by this process or by another.
func TestAPollThatLostItsClaimStoresNothing(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		for _, second := range []string{"a", "b"} {
			t.Run(driver+"/"+second, func(t *testing.T) {
				fixture := newPollFixture(t, driver, time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
				fixture.publish(map[string]any{}, everyDay(9, 0))
				fixture.runUntil(fixture.clock(), fixture.service("a"))
				fixture.set(time.Date(2030, 1, 11, 9, 0, 0, 0, time.UTC))

				var mu sync.Mutex
				var queued []string
				handler := newHeldHandler(2)
				with := func(options *poller.Options) {
					options.Handlers = map[string]poller.Handler{"kilasflow.rssFeedReadTrigger": handler}
					options.Queue = func(_ context.Context, _, _, _, _ string, payload json.RawMessage) error {
						mu.Lock()
						defer mu.Unlock()
						queued = append(queued, string(payload))
						return nil
					}
				}
				first := fixture.service("a", with)
				again := first
				if second != "a" {
					again = fixture.service(second, with)
				}
				ended := make(chan error, 2)
				tick := func(service *poller.Service) { _, err := service.Tick(context.Background()); ended <- err }
				go tick(first)
				<-handler.fetching
				fixture.set(fixture.clock().Add(poller.DefaultLease + time.Second))
				go tick(again)
				<-handler.fetching
				// The first ends while the second has the trigger, and then the second.
				for poll := range 2 {
					close(handler.answers[poll])
					if err := <-ended; err != nil {
						t.Fatalf("Tick() error = %v", err)
					}
				}
				if !slices.Equal(queued, []string{`{"poll":2}`}) || fixture.cursor() != "poll 2" {
					t.Errorf("queued %v with the cursor %q, want the second poll's alone", queued, fixture.cursor())
				}
			})
		}
	}
}

// heldHandler has the first polls wait, each for its answer. Every poll reads one
// item.
type heldHandler struct {
	mu       sync.Mutex
	polls    int
	fetching chan struct{}
	answers  []chan struct{}
}

func newHeldHandler(polls int) *heldHandler {
	handler := &heldHandler{fetching: make(chan struct{}, polls)}
	for range polls {
		handler.answers = append(handler.answers, make(chan struct{}))
	}
	return handler
}

func (handler *heldHandler) Poll(context.Context, poller.Claim) ([]workflow.Item, string, error) {
	handler.mu.Lock()
	handler.polls++
	poll := handler.polls
	handler.mu.Unlock()
	if poll <= len(handler.answers) {
		handler.fetching <- struct{}{}
		<-handler.answers[poll-1]
	}
	return []workflow.Item{{JSON: map[string]any{"poll": poll}}}, fmt.Sprint("poll ", poll), nil
}

func (fixture *pollFixture) row() (row struct {
	Cursor, LeaseOwner string
	LeaseUntil         *time.Time
	NextPollAt         *time.Time
}) {
	fixture.t.Helper()
	if err := fixture.db.DB.Table(fixture.db.DB.NamingStrategy.TableName("poll_cursors")).
		Where("tenant_id = ?", fixture.tenant.ID).Take(&row).Error; err != nil {
		fixture.t.Fatalf("read the trigger's row: %v", err)
	}
	return row
}

func (fixture *pollFixture) cursor() string { return fixture.row().Cursor }

// A workflow that is switched off while its trigger polls starts no run, and one
// switched on again begins with a baseline of its own.
func TestATriggerSwitchedOffWhileItPollsStoresNothing(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := newPollFixture(t, driver, time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
			fixture.publish(map[string]any{}, everyDay(9, 0))
			fixture.runUntil(fixture.clock(), fixture.service("a"))
			fixture.set(time.Date(2030, 1, 11, 9, 0, 0, 0, time.UTC))
			handler := newHeldHandler(1)
			var queued []string
			var logged strings.Builder
			service := fixture.service("a", func(options *poller.Options) {
				options.Handlers = map[string]poller.Handler{"kilasflow.rssFeedReadTrigger": handler}
				options.Queue = func(_ context.Context, _, _, _, _ string, payload json.RawMessage) error {
					queued = append(queued, string(payload))
					return nil
				}
				options.Logger = slog.New(slog.NewTextHandler(&logged, nil))
			})
			ended := make(chan error, 1)
			go func() { _, err := service.Tick(context.Background()); ended <- err }()
			<-handler.fetching
			if _, err := fixture.workflows.Deactivate(t.Context(), fixture.tenant, "wf_poll_times"); err != nil {
				t.Fatalf("Deactivate() error = %v", err)
			}
			fixture.publish(map[string]any{}, everyDay(9, 0))
			close(handler.answers[0])
			if err := <-ended; err != nil {
				t.Fatalf("Tick() error = %v", err)
			}
			// The new trigger is due at once and is the second poll.
			if !slices.Equal(queued, []string{`{"poll":2}`}) || fixture.cursor() != "poll 2" {
				t.Errorf("queued %v with the cursor %q, want the new trigger's poll alone", queued, fixture.cursor())
			}
			if logged.Len() > 0 {
				t.Errorf("logged %s", logged.String())
			}
		})
	}
}

// lease_owner holds 128 characters, and --worker-id may have as many.
func TestAWorkerWithALongNamePolls(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := newPollFixture(t, driver, time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
			fixture.publish(map[string]any{}, everyDay(9, 0))
			owner := ""
			service := fixture.service(strings.Repeat("ü", 128), func(options *poller.Options) {
				options.Handlers = map[string]poller.Handler{"kilasflow.rssFeedReadTrigger": pollFunc(func(context.Context, poller.Claim) ([]workflow.Item, string, error) {
					owner = fixture.row().LeaseOwner
					return nil, "polled", nil
				})}
			})
			if _, err := service.Tick(t.Context()); err != nil {
				t.Fatalf("Tick() error = %v", err)
			}
			if length := len([]rune(owner)); length != 128 || fixture.cursor() != "polled" {
				t.Errorf("the owner has %d characters and the cursor is %q, want 128 and a poll", length, fixture.cursor())
			}
		})
	}
}

// The end of the server cuts off a fetch, whose trigger stays due for the next
// start, and lets a poll finish that has begun to start runs.
func TestCloseGivesPollsBackAndFinishesABatch(t *testing.T) {
	t.Run("a fetch", func(t *testing.T) {
		fixture := newPollFixture(t, "sqlite", time.Now().UTC())
		fixture.publish(map[string]any{}, everyDay(9, 0))
		planned := fixture.row().NextPollAt
		fetching := make(chan struct{})
		service := fixture.service("a", func(options *poller.Options) {
			options.Interval, options.Clock = 10*time.Millisecond, nil
			options.Handlers = map[string]poller.Handler{"kilasflow.rssFeedReadTrigger": pollFunc(func(ctx context.Context, _ poller.Claim) ([]workflow.Item, string, error) {
				close(fetching)
				<-ctx.Done()
				return nil, "", ctx.Err()
			})}
		})
		service.Start(t.Context())
		<-fetching
		service.Close()
		if row := fixture.row(); row.LeaseOwner != "" || row.LeaseUntil != nil || !row.NextPollAt.Equal(*planned) {
			t.Errorf("row = %+v, want it due and free", row)
		}
	})
	t.Run("a batch", func(t *testing.T) {
		fixture := newPollFixture(t, "sqlite", time.Now().UTC())
		fixture.publish(map[string]any{}, everyDay(9, 0))
		queued, queueing := 0, make(chan struct{})
		service := fixture.service("a", func(options *poller.Options) {
			options.Interval, options.Clock = 10*time.Millisecond, nil
			options.Handlers = map[string]poller.Handler{"kilasflow.rssFeedReadTrigger": onceHandler{items: make([]workflow.Item, 5)}}
			options.Queue = func(ctx context.Context, _, _, _, _ string, _ json.RawMessage) error {
				if queued == 0 {
					close(queueing)
					time.Sleep(50 * time.Millisecond)
				}
				queued++
				return ctx.Err()
			}
		})
		ctx, stop := context.WithCancel(t.Context())
		service.Start(ctx)
		<-queueing
		stop()
		service.Close()
		if queued != 5 || fixture.cursor() != "next" {
			t.Errorf("queued %d with the cursor %q, want all 5 and the poll stored", queued, fixture.cursor())
		}
	})
}
