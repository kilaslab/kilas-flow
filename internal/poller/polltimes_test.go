package poller_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// pollFixture is an RSS trigger on a real store, a clock the test moves, and a
// handler that notes when it was asked.
//
// The clock starts in 2030 so that every test runs ahead of the real time an
// activation stamps its cursor row with.
type pollFixture struct {
	t         *testing.T
	db        *database.DB
	workflows *repository.GORMWorkflowStore
	catalogue workflow.Catalog
	tenant    repository.TenantScope
	handler   *notingHandler

	mu  sync.Mutex
	now time.Time
}

type notingHandler struct {
	mu    sync.Mutex
	polls []time.Time
	// cursors holds what each poll was to go on from.
	cursors []string
	// answer replaces the default of no items and no error.
	answer func(claim poller.Claim) ([]workflow.Item, error)
}

func (handler *notingHandler) Poll(_ context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	handler.polls = append(handler.polls, claim.Now)
	handler.cursors = append(handler.cursors, claim.Cursor.Cursor)
	if handler.answer != nil {
		items, err := handler.answer(claim)
		return items, "read", err
	}
	return nil, "read", nil
}

func (fixture *pollFixture) polledAt(zone *time.Location) []string {
	fixture.handler.mu.Lock()
	defer fixture.handler.mu.Unlock()
	stamps := make([]string, 0, len(fixture.handler.polls))
	for _, at := range fixture.handler.polls {
		stamps = append(stamps, at.In(zone).Format("01-02 15:04"))
	}
	return stamps
}

func openPollStore(t *testing.T, driver string) *database.DB {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	settings := config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}
	if driver == "postgres" {
		dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
		}
		settings = config.Database{Driver: "postgres", DSN: dsn}
	}
	db, err := database.Open(context.Background(), settings, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return db
}

func newPollFixture(t *testing.T, driver string, start time.Time) *pollFixture {
	t.Helper()
	db := openPollStore(t, driver)
	catalogue := node.NewRegistry()
	if err := nodes.RegisterAll(catalogue); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	return &pollFixture{
		t: t, db: db, catalogue: catalogue, now: start, handler: &notingHandler{},
		workflows: repository.NewWorkflowStore(db.DB).WithPolls(nodes.ExtractPolls),
		tenant:    repository.TenantScope{ID: "poll-times"},
	}
}

func (fixture *pollFixture) clock() time.Time {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return fixture.now
}

func (fixture *pollFixture) set(now time.Time) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.now = now
}

func (fixture *pollFixture) publish(settings map[string]any, items ...any) {
	fixture.t.Helper()
	saved, err := fixture.workflows.SaveDraft(context.Background(), fixture.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_poll_times", Name: "Feed",
		Nodes: []workflow.Node{{
			ID: "rss", Name: "RSS Feed Trigger", Type: nodes.RssFeedReadTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"feedUrl": "https://example.com/feed", "pollTimes": map[string]any{"item": items}},
		}},
		Connections: []workflow.Connection{}, Settings: settings,
	})
	if err != nil {
		fixture.t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := fixture.workflows.Activate(context.Background(), fixture.tenant, saved.ID, fixture.catalogue); err != nil {
		fixture.t.Fatalf("Activate() error = %v", err)
	}
	fixture.t.Cleanup(func() {
		_, _ = fixture.workflows.Deactivate(context.Background(), fixture.tenant, saved.ID)
	})
}

// service is one server process on the fixture's database.
func (fixture *pollFixture) service(worker string, change ...func(*poller.Options)) *poller.Service {
	fixture.t.Helper()
	options := poller.Options{
		Cursors: repository.NewPollCursorStore(fixture.db.DB), Versions: fixture.workflows,
		Handlers: map[string]poller.Handler{nodes.RssFeedReadTriggerNodeType: fixture.handler},
		Queue:    func(context.Context, string, string, string, string, string, json.RawMessage) error { return nil },
		WorkerID: worker, Clock: fixture.clock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, apply := range change {
		apply(&options)
	}
	service, err := poller.New(options)
	if err != nil {
		fixture.t.Fatalf("New() error = %v", err)
	}
	return service
}

// runUntil ticks every service once a minute up to and including end.
func (fixture *pollFixture) runUntil(end time.Time, services ...*poller.Service) {
	fixture.t.Helper()
	for now := fixture.clock(); !now.After(end); now = now.Add(time.Minute) {
		fixture.set(now)
		for _, service := range services {
			if _, err := service.Tick(context.Background()); err != nil {
				fixture.t.Fatalf("Tick() error = %v", err)
			}
		}
	}
	fixture.set(end)
}

func (fixture *pollFixture) wantPolls(zone *time.Location, want ...string) {
	fixture.t.Helper()
	if got := fixture.polledAt(zone); !reflect.DeepEqual(got, want) {
		if len(got) > 12 {
			fixture.t.Fatalf("polled %d times, starting %v; want %v", len(got), got[:4], want)
		}
		fixture.t.Fatalf("polled at %v, want %v", got, want)
	}
}

// makeDue plans the trigger's next poll for now.
func (fixture *pollFixture) makeDue() {
	fixture.t.Helper()
	if err := fixture.db.DB.Table(fixture.db.DB.NamingStrategy.TableName("poll_cursors")).
		Where("tenant_id = ?", fixture.tenant.ID).Update("next_poll_at", fixture.clock()).Error; err != nil {
		fixture.t.Fatalf("make the poll due: %v", err)
	}
}

func everyDay(hour, minute float64) map[string]any {
	return map[string]any{"mode": "everyDay", "hour": hour, "minute": minute}
}

// A trigger set to 09:00 and activated at 10:00 looks at once, so what arrives
// before tomorrow is new tomorrow, and then once a day.
func TestADailyTriggerPollsOnceADay(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	fixture.runUntil(time.Date(2030, 1, 12, 12, 0, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-11 09:00", "01-12 09:00")
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q) error = %v", name, err)
	}
	return zone
}

// Times are read in the workflow's own zone, and in the server's default when
// the workflow names none.
func TestPollTimesAreReadInTheWorkflowsZone(t *testing.T) {
	jakarta := mustZone(t, "Asia/Jakarta")
	for name, settings := range map[string]map[string]any{
		"the workflow's":     {"timezone": "Asia/Jakarta"},
		"the server default": {},
		"n8n's DEFAULT":      {"timezone": "DEFAULT"},
	} {
		t.Run(name, func(t *testing.T) {
			instance := "Asia/Jakarta"
			if settings["timezone"] == "Asia/Jakarta" {
				instance = "America/New_York"
			}
			fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, jakarta))
			fixture.publish(settings, everyDay(9, 0))
			fixture.runUntil(time.Date(2030, 1, 11, 12, 0, 0, 0, jakarta),
				fixture.service("a", func(options *poller.Options) { options.DefaultTimezone = instance }))
			fixture.wantPolls(jakarta, "01-10 10:00", "01-11 09:00")
		})
	}
}

// Every rule in the list polls, each at its own time.
func TestSeveralPollTimesAreAllHonoured(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC)) // a Thursday
	fixture.publish(map[string]any{}, everyDay(9, 0),
		map[string]any{"mode": "everyWeek", "weekday": "5", "hour": 17.0, "minute": 30.0},
		map[string]any{"mode": "custom", "cronExpression": "15 12 11 1 *"})
	fixture.runUntil(time.Date(2030, 1, 12, 12, 0, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-11 09:00", "01-11 12:15", "01-11 17:30", "01-12 09:00")
}

// A restart keeps the trigger's place, and days spent switched off are one late
// poll, not one for each day missed.
func TestARestartKeepsThePlannedPollAndCatchesUpOnce(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	fixture.runUntil(time.Date(2030, 1, 10, 11, 0, 0, 0, time.UTC), fixture.service("a"))

	fixture.runUntil(time.Date(2030, 1, 10, 15, 0, 0, 0, time.UTC), fixture.service("restarted"))
	fixture.wantPolls(time.UTC, "01-10 10:00")

	fixture.set(time.Date(2030, 1, 14, 13, 0, 0, 0, time.UTC))
	fixture.runUntil(time.Date(2030, 1, 15, 10, 0, 0, 0, time.UTC), fixture.service("days later"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-14 13:00", "01-15 09:00")
}

// Two processes on one database poll each due time once between them.
func TestTwoProcessesPollADueTimeOnce(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := newPollFixture(t, driver, time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
			fixture.publish(map[string]any{}, everyDay(9, 0))
			services := []*poller.Service{fixture.service("a"), fixture.service("b"), fixture.service("c")}
			for _, now := range []time.Time{
				time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC),
				time.Date(2030, 1, 11, 8, 59, 45, 0, time.UTC),
				time.Date(2030, 1, 11, 9, 0, 0, 0, time.UTC),
				time.Date(2030, 1, 11, 9, 0, 15, 0, time.UTC),
				time.Date(2030, 1, 12, 9, 0, 7, 0, time.UTC),
			} {
				fixture.set(now)
				var group sync.WaitGroup
				for _, service := range services {
					group.Add(1)
					go func() {
						defer group.Done()
						if _, err := service.Tick(context.Background()); err != nil {
							t.Errorf("Tick() error = %v", err)
						}
					}()
				}
				group.Wait()
			}
			fixture.wantPolls(time.UTC, "01-10 10:00", "01-11 09:00", "01-12 09:00")
		})
	}
}

// 01:30 comes round twice the night the clocks go back and is polled once.
// 02:30 does not exist the night they go forward: that day has no poll, as a
// Schedule Trigger has no run, and the next one catches up.
func TestADailyPollAcrossClockChanges(t *testing.T) {
	newYork := mustZone(t, "America/New_York")
	settings := map[string]any{"timezone": "America/New_York"}

	back := newPollFixture(t, "sqlite", time.Date(2030, 11, 2, 12, 0, 0, 0, newYork))
	back.publish(settings, everyDay(1, 30))
	back.runUntil(time.Date(2030, 11, 4, 12, 0, 0, 0, newYork), back.service("a"))
	back.wantPolls(newYork, "11-02 12:00", "11-03 01:30", "11-04 01:30")

	forward := newPollFixture(t, "sqlite", time.Date(2030, 3, 9, 1, 0, 0, 0, newYork))
	forward.publish(settings, everyDay(2, 30))
	forward.runUntil(time.Date(2030, 3, 11, 12, 0, 0, 0, newYork), forward.service("a"))
	forward.wantPolls(newYork, "03-09 01:00", "03-09 02:30", "03-10 03:00", "03-11 02:30")
}

// A failed poll is tried again within minutes, not at the next poll time, and a
// failed baseline sooner still.
func TestAFailedDailyPollIsRetriedSoon(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	failures := map[string]bool{"01-10 10:00": true, "01-11 09:00": true, "01-11 09:05": true}
	fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
		if failures[claim.Now.Format("01-02 15:04")] {
			return nil, errors.New("503")
		}
		return nil, nil
	}
	fixture.runUntil(time.Date(2030, 1, 12, 10, 0, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-10 10:01", "01-11 09:00", "01-11 09:05", "01-11 09:15", "01-12 09:00")
}

// A poll that stopped at its batch limit is followed by the rest a minute
// later, so a daily trigger does not take one batch a day.
func TestABacklogIsFinishedBeforeTheNextPollTime(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	batches := 2
	fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
		if claim.Cursor.Cursor == "" {
			return nil, nil
		}
		if batches > 0 {
			batches--
			claim.LeaveBacklog()
		}
		return []workflow.Item{{JSON: map[string]any{"id": "x"}}}, nil
	}
	fixture.runUntil(time.Date(2030, 1, 12, 10, 0, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-11 09:00", "01-11 09:01", "01-11 09:02", "01-12 09:00")
}

// beforeValidateNew is the catalogue of a server from before poll times were
// checked.
type beforeValidateNew struct{ workflow.Catalog }

func (catalogue beforeValidateNew) Lookup(nodeType string, version workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	definition, found := catalogue.Catalog.Lookup(nodeType, version)
	definition.ValidateNew = nil
	return definition, found
}

// A workflow activated while bad poll times still passed keeps polling every
// minute, its runs still compile, and the log names it once. Activating it
// again is what is refused, and that leaves the active version alone.
func TestAnActiveWorkflowWithBadPollTimesKeepsPolling(t *testing.T) {
	ctx := context.Background()
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	checked := fixture.catalogue
	fixture.catalogue = beforeValidateNew{checked}
	fixture.publish(map[string]any{}, everyDay(25, 0))

	var logged bytes.Buffer
	service := fixture.service("a", func(options *poller.Options) {
		options.Logger = slog.New(slog.NewTextHandler(&logged, nil))
	})
	fixture.runUntil(time.Date(2030, 1, 10, 10, 2, 0, 0, time.UTC), service)
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-10 10:01", "01-10 10:02")
	if count := strings.Count(logged.String(), "poll times that cannot run"); count != 1 ||
		!strings.Contains(logged.String(), "wf_poll_times") || !strings.Contains(logged.String(), "hour") {
		t.Errorf("logged the bad poll times %d times, want once with the workflow and the reason:\n%s", count, logged.String())
	}

	stored, err := fixture.workflows.Get(ctx, fixture.tenant, "wf_poll_times")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if _, err := workflow.CompileAdmittedUnpinned(stored.LatestVersion.Document, checked); err != nil {
		t.Errorf("CompileAdmittedUnpinned() = %v, want a polled run to still start", err)
	}
	_, err = fixture.workflows.Activate(ctx, fixture.tenant, "wf_poll_times", checked)
	if err == nil || !strings.Contains(err.Error(), "poll time 1: the trigger hour must be in range 0-23") {
		t.Fatalf("Activate() = %v, want the bad hour refused by name", err)
	}
	fixture.runUntil(time.Date(2030, 1, 10, 10, 3, 0, 0, time.UTC), service)
	if polls := fixture.polledAt(time.UTC); polls[len(polls)-1] != "01-10 10:03" {
		t.Errorf("polled at %v, want the refused activation to leave the active version polling", polls)
	}
}

// Publishing other poll times takes effect now, not after the poll the old ones
// had planned. The cursor's planned time is ahead of the real clock publishing
// reads, so this one runs on real time.
func TestPublishingNewPollTimesReplansTheNextPoll(t *testing.T) {
	monthly := map[string]any{"mode": "everyMonth", "dayOfMonth": float64(time.Now().UTC().AddDate(0, 0, 14).Day())}
	fixture := newPollFixture(t, "sqlite", time.Time{})
	fixture.publish(map[string]any{}, monthly)
	start := time.Now().UTC()
	fixture.set(start)
	service := fixture.service("a")
	if _, err := service.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}

	fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
	fixture.set(start.Add(2 * time.Minute))
	if _, err := service.Tick(context.Background()); err != nil {
		t.Fatalf("Tick() error = %v", err)
	}
	if polls := fixture.polledAt(time.UTC); len(polls) != 2 {
		t.Fatalf("polled at %v, want the every-minute rule to poll two minutes after it was published", polls)
	}

	// The poll the every-minute rule had planned still comes, and no other.
	fixture.publish(map[string]any{}, monthly)
	for _, later := range []time.Duration{time.Hour, 2 * time.Hour} {
		fixture.set(start.Add(later))
		if _, err := service.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
	}
	if polls := fixture.polledAt(time.UTC); len(polls) != 3 {
		t.Fatalf("polled at %v, want one more poll and then the monthly rule", polls)
	}
}

// Publishing other poll times while a poll runs takes effect as it does at any
// other moment. The poll that was running used to write the old version's next
// time over the new one: a trigger moved from every month to every minute was
// not heard of again for a month.
func TestPublishingWhileAPollRunsReplansTheNextPoll(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		for name, failure := range map[string]error{"the poll succeeds": nil, "the poll fails": errors.New("503")} {
			t.Run(driver+", "+name, func(t *testing.T) {
				fixture := newPollFixture(t, driver, time.Now().UTC())
				fixture.publish(map[string]any{}, map[string]any{"mode": "everyMonth",
					"dayOfMonth": float64(time.Now().UTC().AddDate(0, 0, 14).Day())})
				start := time.Now().UTC()
				fixture.set(start)
				service := fixture.service("a")
				// The baseline first, so that what is published over is a cursor.
				if _, err := service.Tick(context.Background()); err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				fixture.makeDue()
				polls := 0
				fixture.handler.answer = func(poller.Claim) ([]workflow.Item, error) {
					if polls++; polls == 1 {
						fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
						return nil, failure
					}
					return nil, nil
				}
				if _, err := service.Tick(context.Background()); err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				for minute := 1; minute <= 10; minute++ {
					fixture.set(start.Add(time.Duration(minute) * time.Minute))
					if _, err := service.Tick(context.Background()); err != nil {
						t.Fatalf("Tick() error = %v", err)
					}
				}
				if polls < 10 {
					t.Fatalf("polled %d times in the ten minutes after every minute was published, want every minute", polls)
				}
			})
		}
	}
}

// Switching a workflow off while its poll runs leaves nothing to poll, and
// switching it back on takes a new baseline the old poll cannot write over.
func TestDeactivatingWhileAPollRuns(t *testing.T) {
	ctx := context.Background()
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := newPollFixture(t, driver, time.Now().UTC())
			fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
			fixture.set(time.Now().UTC())
			service := fixture.service("a")
			var cursors []string
			fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
				cursors = append(cursors, claim.Cursor.Cursor)
				if len(cursors) == 2 {
					if _, err := fixture.workflows.Deactivate(ctx, fixture.tenant, "wf_poll_times"); err != nil {
						t.Errorf("Deactivate() error = %v", err)
					}
				}
				return nil, nil
			}
			tick := func() {
				t.Helper()
				if _, err := service.Tick(ctx); err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
			}
			tick()
			fixture.makeDue()
			tick()
			fixture.set(fixture.clock().Add(time.Hour))
			tick()
			if len(cursors) != 2 {
				t.Fatalf("polled %d times, want none once the workflow is off", len(cursors))
			}
			fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
			fixture.set(time.Now().UTC().Add(time.Minute))
			tick()
			if want := []string{"", "read", ""}; !reflect.DeepEqual(cursors, want) {
				t.Errorf("polled from cursors %q, want %q: a new baseline", cursors, want)
			}
		})
	}
}

// An account that stays dead is tried less and less: a mailbox can lock one
// that keeps failing. Once it works again, the next failure is retried soon.
func TestAPollThatKeepsFailingIsRetriedLessAndLess(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	recovered := time.Date(2030, 1, 12, 9, 0, 0, 0, time.UTC)
	fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
		if claim.Cursor.Cursor == "" || claim.Now.Equal(recovered) || claim.Now.After(recovered.Add(24*time.Hour)) {
			return nil, nil
		}
		return nil, errors.New("invalid credentials")
	}
	fixture.runUntil(time.Date(2030, 1, 13, 10, 0, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00",
		"01-11 09:00", "01-11 09:05", "01-11 09:15", "01-11 09:35", "01-11 10:15", "01-11 11:35", "01-11 14:15",
		"01-11 18:15", "01-11 22:15", "01-12 02:15", "01-12 06:15",
		"01-12 09:00", "01-13 09:00", "01-13 09:05")
}

// Under an hourly rule the retries settle at the rule's own times, and a first
// look that keeps failing settles at every quarter of an hour.
func TestRepeatedFailuresSettleAtTheRulesOwnTimes(t *testing.T) {
	for name, most := range map[string]int{"after a baseline": 32, "without one": 100} {
		t.Run(name, func(t *testing.T) {
			baseline := name == "after a baseline"
			fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
			fixture.publish(map[string]any{}, map[string]any{"mode": "everyHour"})
			fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
				if baseline && claim.Cursor.Cursor == "" {
					return nil, nil
				}
				return nil, errors.New("invalid credentials")
			}
			fixture.runUntil(time.Date(2030, 1, 11, 10, 0, 0, 0, time.UTC), fixture.service("a"))
			if polls := len(fixture.polledAt(time.UTC)); polls > most {
				t.Errorf("a dead account was tried %d times in a day, want at most %d", polls, most)
			}
		})
	}
}

// Publishing again without other poll times does not push back a retry or the
// rest of a backlog.
func TestPublishingAgainKeepsAPendingRetry(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Time{})
	// Hours away, whatever the time of day.
	daily := everyDay(float64((time.Now().UTC().Hour()+12)%24), 0)
	fixture.publish(map[string]any{}, daily)
	start := time.Now().UTC()
	fixture.set(start)
	service := fixture.service("a")
	fail := true
	fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
		if fail && claim.Cursor.Cursor != "" {
			return nil, errors.New("503")
		}
		return nil, nil
	}
	tick := func() {
		t.Helper()
		if _, err := service.Tick(context.Background()); err != nil {
			t.Fatalf("Tick() error = %v", err)
		}
	}
	tick()
	fixture.makeDue()
	tick()
	fail = false
	fixture.publish(map[string]any{}, daily)
	fixture.set(start.Add(6 * time.Minute))
	tick()
	if polls := fixture.polledAt(time.UTC); len(polls) != 3 {
		t.Fatalf("polled at %v, want the retry five minutes after the failure", polls)
	}
}

// What arrives before the first poll has succeeded is not recorded as new, so
// that one never waits hours for its next try.
func TestAFirstPollThatKeepsFailingIsRetriedEveryQuarterOfAnHour(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	fixture.handler.answer = func(poller.Claim) ([]workflow.Item, error) { return nil, errors.New("503") }
	fixture.runUntil(time.Date(2030, 1, 10, 11, 20, 0, 0, time.UTC), fixture.service("a"))
	fixture.wantPolls(time.UTC, "01-10 10:00", "01-10 10:01", "01-10 10:03", "01-10 10:07", "01-10 10:15",
		"01-10 10:30", "01-10 10:45", "01-10 11:00", "01-10 11:15")
}

// A trigger whose cursor holds no moment goes on from its last poll, which is
// the last one that read something: a failed one has read nothing.
func TestAFailedPollIsNotTheLastPoll(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			fixture := newPollFixture(t, driver, time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
			fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
			var last []*time.Time
			fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
				last = append(last, claim.Cursor.LastPollAt)
				switch len(last) {
				case 2:
					return nil, errors.New("503")
				case 3:
					return []workflow.Item{{JSON: map[string]any{"id": "m1"}}}, nil
				}
				return nil, nil
			}
			full := false
			service := fixture.service("a", func(options *poller.Options) {
				options.Queue = func(context.Context, string, string, string, string, string, json.RawMessage) error {
					full = true
					return errors.New("queue down")
				}
			})
			for range 5 {
				if _, err := service.Tick(context.Background()); err != nil {
					t.Fatalf("Tick() error = %v", err)
				}
				fixture.set(fixture.clock().Add(time.Minute))
			}
			if len(last) != 5 || !full {
				t.Fatalf("polled %d times, queue asked: %v", len(last), full)
			}
			if last[0] != nil || last[1] == nil {
				t.Fatalf("last polls = %v, want none before the first and one after it", last)
			}
			if !last[2].Equal(*last[1]) || !last[3].Equal(*last[1]) {
				t.Errorf("last poll = %v after a failed poll and %v after a failed queue, want still %v", last[2], last[3], last[1])
			}
			if !last[4].After(*last[1]) {
				t.Errorf("last poll = %v after one that succeeded, want later than %v", last[4], last[1])
			}
		})
	}
}

// A poll that runs out of its time budget is tried again with the same cursor
// and a whole budget.
func TestAPollThatRunsOutOfTimeIsRetriedWithItsCursor(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	slow := &slowHandler{}
	service := fixture.service("a", func(options *poller.Options) {
		options.Handlers = map[string]poller.Handler{nodes.RssFeedReadTriggerNodeType: slow}
		options.Budget = 50 * time.Millisecond
	})
	fixture.runUntil(time.Date(2030, 1, 11, 10, 0, 0, 0, time.UTC), service)
	if want := []string{"01-10 10:00 from ", "01-11 09:00 from 1", "01-11 09:05 from 1"}; !reflect.DeepEqual(slow.polls, want) {
		t.Errorf("polls = %q, want %q", slow.polls, want)
	}
}

// slowHandler needs more than its budget the second time.
type slowHandler struct{ polls []string }

func (handler *slowHandler) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	handler.polls = append(handler.polls, claim.Now.Format("01-02 15:04")+" from "+claim.Cursor.Cursor)
	if len(handler.polls) == 2 {
		<-ctx.Done()
	}
	return nil, strconv.Itoa(len(handler.polls)), ctx.Err()
}

// A workspace without runs left for the month does not take what is new, so it stays
// with the service, and the cursor stays where it was. The first poll is made all the
// same: it starts nothing and notes where to begin. Later ones only look whether the
// service answers, as a first poll does.
func TestATriggerWithoutRunsLeftKeepsItsPlace(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 30, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, everyDay(9, 0))
	var left atomic.Bool
	queued := 0
	fixture.handler.answer = func(claim poller.Claim) ([]workflow.Item, error) {
		if claim.Cursor.Cursor == "" {
			return nil, nil
		}
		return []workflow.Item{{JSON: map[string]any{"id": claim.Cursor.Cursor}}}, nil
	}
	service := fixture.service("a", func(options *poller.Options) {
		options.Admit = func(_ context.Context, tenantID string) error {
			if tenantID != fixture.tenant.ID {
				t.Errorf("asked about %q", tenantID)
			}
			if left.Load() {
				return nil
			}
			return &execution.MonthlyLimitError{}
		}
		options.Queue = func(context.Context, string, string, string, string, string, json.RawMessage) error {
			queued++
			return nil
		}
	})
	fixture.runUntil(time.Date(2030, 1, 31, 23, 0, 0, 0, time.UTC), service)
	fixture.wantPolls(time.UTC, "01-30 10:00", "01-31 09:00")
	if last := fixture.handler.cursors; !slices.Equal(last, []string{"", ""}) {
		t.Errorf("polled from %q, want no cursor that could use something up", last)
	}
	statuses, err := repository.NewPollCursorStore(fixture.db.DB).TriggerStatuses(t.Context(), fixture.tenant, "wf_poll_times")
	if err != nil || len(statuses) != 1 || statuses[0].Problem != "" {
		t.Errorf("statuses = %+v, %v; want nothing wrong with the service", statuses, err)
	}
	left.Store(true)
	fixture.runUntil(time.Date(2030, 2, 1, 10, 0, 0, 0, time.UTC), service)
	fixture.wantPolls(time.UTC, "01-30 10:00", "01-31 09:00", "02-01 09:00")
	if queued != 1 {
		t.Errorf("%d runs were queued, want the new item's", queued)
	}
}

// A login that is refused shows while the workspace has no runs left, too, and stays
// until it works: the trigger is looked after once an hour, more seldom while it
// fails, and at once when somebody repaired a credential.
func TestATriggerWithoutRunsLeftShowsItsOwnProblem(t *testing.T) {
	fixture := newPollFixture(t, "sqlite", time.Date(2030, 1, 30, 10, 0, 0, 0, time.UTC))
	fixture.publish(map[string]any{}, map[string]any{"mode": "everyMinute"})
	var refused atomic.Bool
	fixture.handler.answer = func(poller.Claim) ([]workflow.Item, error) {
		if refused.Load() {
			return nil, triggerproblem.As(triggerproblem.LoginRefused, errors.New("535"))
		}
		return nil, nil
	}
	service := fixture.service("a", func(options *poller.Options) {
		options.Admit = func(context.Context, string) error { return &execution.MonthlyLimitError{} }
		options.Queue = func(context.Context, string, string, string, string, string, json.RawMessage) error {
			t.Error("a run was queued")
			return nil
		}
	})
	store := repository.NewPollCursorStore(fixture.db.DB)
	problem := func() triggerproblem.Code {
		t.Helper()
		statuses, err := store.TriggerStatuses(t.Context(), fixture.tenant, "wf_poll_times")
		if err != nil || len(statuses) != 1 {
			t.Fatalf("statuses = %+v, %v", statuses, err)
		}
		return statuses[0].Problem
	}
	tick := func(until string) {
		t.Helper()
		end, err := time.ParseInLocation("2006-01-02 15:04", "2030-01-30 "+until, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		for now := fixture.clock(); !now.After(end); now = now.Add(time.Minute) {
			fixture.set(now)
			_, _ = service.Tick(t.Context())
		}
	}
	tick("10:30")
	fixture.wantPolls(time.UTC, "01-30 10:00", "01-30 10:01")
	refused.Store(true)
	tick("11:00")
	if got := problem(); got != triggerproblem.None {
		t.Errorf("problem = %q before anybody looked", got)
	}
	tick("13:30")
	fixture.wantPolls(time.UTC, "01-30 10:00", "01-30 10:01", "01-30 11:01", "01-30 12:01", "01-30 13:01")
	if got := problem(); got != triggerproblem.LoginRefused {
		t.Errorf("problem = %q, want the refused login, which no later tick clears", got)
	}
	refused.Store(false)
	fixture.makeDue()
	tick("13:32")
	if got := problem(); got != triggerproblem.None {
		t.Errorf("problem = %q after the credential was repaired", got)
	}
}

// Due polls are looked for every 15 seconds, give or take. A trigger that polls every
// two minutes does so all the same, and not every 135 seconds.
func TestPollsKeepTheirDistance(t *testing.T) {
	start := time.Date(2030, 1, 10, 10, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		item map[string]any
		want time.Duration
	}{
		{map[string]any{"mode": "everyMinute"}, time.Minute},
		{map[string]any{"mode": "everyX", "value": 2.0, "unit": "minutes"}, 2 * time.Minute},
	} {
		fixture := newPollFixture(t, "sqlite", start)
		fixture.publish(map[string]any{}, test.item)
		service := fixture.service("a")
		for tick := range 240 {
			jitter := time.Duration(tick*7%5) * time.Millisecond
			fixture.set(start.Add(time.Duration(tick)*poller.TickResolution + jitter))
			if _, err := service.Tick(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := len(fixture.handler.polls), int(time.Hour/test.want); got < want-1 || got > want {
			t.Errorf("%v: %d polls in an hour, want %d", test.item, got, want)
		}
	}
}
