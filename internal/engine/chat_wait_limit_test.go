package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The limit on a Respond to Chat node's wait (options.limitWaitTime), with
// the real nodes and a real store: SQLite always, PostgreSQL when
// KILASFLOW_TEST_POSTGRES_DSN names one.

// chatLimitSite is one database and what builds workers over it.
type chatLimitSite struct {
	ctx       context.Context
	db        *database.DB
	store     *repository.GORMExecutionStore
	catalog   *node.Registry
	executors *engine.Registry
	tenant    repository.TenantScope
	clock     *waitClock
}

func eachChatLimitSite(t *testing.T, run func(t *testing.T, site chatLimitSite)) {
	t.Run("sqlite", func(t *testing.T) {
		ctx, db, store, catalog, executors, _ := waitTestSetup(t)
		run(t, chatLimitSite{ctx, db, store, catalog, executors, repository.TenantScope{ID: "tenant-chat-limit"}, newWaitClock()})
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
		}
		ctx := context.Background()
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		db, err := database.Open(ctx, config.Database{Driver: "postgres", DSN: dsn}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatalf("Migrate() error = %v", err)
		}
		tenant := repository.TenantScope{ID: "drv-chat-limit"}
		t.Cleanup(func() {
			for _, table := range []string{"execution_node_runs", "execution_waits", "webhook_deliveries", "executions", "workflow_versions", "workflows"} {
				db.Exec("DELETE FROM "+table+" WHERE tenant_id = ?", tenant.ID)
			}
		})
		catalog, executors := node.NewRegistry(), engine.NewRegistry()
		if err := nodes.RegisterAll(catalog); err != nil {
			t.Fatalf("RegisterAll() error = %v", err)
		}
		if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
			t.Fatalf("RegisterExecutors() error = %v", err)
		}
		run(t, chatLimitSite{ctx, db, repository.NewExecutionStore(db.DB), catalog, executors, tenant, newWaitClock()})
	})
}

// worker is a fresh service over the site's database: what another worker,
// or the server after a restart, has. Its timers never fire by themselves.
func (site chatLimitSite) worker(t *testing.T, name string) *engine.Service {
	t.Helper()
	return waitTestServiceWithClock(t, site.store, site.catalog, site.executors, name, site.clock, &waitTimerStub{})
}

// ask runs a chat whose Respond to Chat node asks and waits, up to its
// question, and returns the run. limit is options.limitWaitTime's values,
// nil for none.
func (site chatLimitSite) ask(t *testing.T, service *engine.Service, limit map[string]any) string {
	t.Helper()
	link := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	ask := map[string]any{"operation": "sendAndWait", "message": "Which size?"}
	if limit != nil {
		ask["options"] = map[string]any{"limitWaitTime": map[string]any{"values": limit}}
	}
	workflows := repository.NewWorkflowStore(site.db.DB)
	stored, err := workflows.SaveDraft(site.ctx, site.tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_chat_limit", Name: "Chat with a limit",
		Nodes: []workflow.Node{
			{ID: "chat", Name: "Chat", Type: nodes.ChatTriggerNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{
				"public": true, "options": map[string]any{"responseMode": "responseNodes"}}},
			{ID: "ask", Name: "Ask", Type: nodes.RespondToChatNodeType, TypeVersion: workflow.V(1), Parameters: ask},
			{ID: "after", Name: "After", Type: nodes.RespondToChatNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{
				"message": map[string]any{"mode": "expression", "value": "Got {{ $json.chatInput }}"}}},
		},
		Connections: []workflow.Connection{link("chat", "ask"), link("ask", "after")},
		Settings:    map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if stored, err = workflows.Activate(site.ctx, site.tenant, stored.ID, site.catalog); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	queued, err := site.store.QueueTriggered(site.ctx, site.tenant, stored.ID, stored.ActiveVersion.ID, execution.TriggerWebhook, "chat",
		json.RawMessage(`{"action":"sendMessage","sessionId":"s-1","chatInput":"a shirt"}`))
	if err != nil {
		t.Fatalf("QueueTriggered() error = %v", err)
	}
	if record := site.work(t, service, queued.ID); record.Status != execution.StatusWaiting {
		t.Fatalf("status = %q (%s), want the run waiting for the reply", record.Status, record.Error)
	}
	return queued.ID
}

// work runs what is queued and reads the run back.
func (site chatLimitSite) work(t *testing.T, service *engine.Service, id string) execution.Record {
	t.Helper()
	if worked, err := service.RunOnce(site.ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want a run worked", worked, err)
	}
	record, err := service.Get(site.ctx, site.tenant, id)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	return record
}

func (site chatLimitSite) reply(service *engine.Service, token, text string) error {
	_, _, err := service.ResumeItems(site.ctx, site.tenant.ID, token, workflow.NodeOutput{{{JSON: map[string]any{
		"action": "sendMessage", "sessionId": "s-1", "chatInput": text}}}}, false)
	return err
}

func chatLimitNodeRun(t *testing.T, record execution.Record, nodeID string) execution.NodeRun {
	t.Helper()
	var found []execution.NodeRun
	for _, run := range record.NodeRuns {
		if run.NodeID == nodeID {
			found = append(found, run)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d runs of %q, want one", len(found), nodeID)
	}
	return found[0]
}

// At the limit the run goes on with the items the node was given, whichever
// process notices: the one that asked is gone, and nothing of the wait was in
// its memory. A reply from the limit on is refused, before and after the
// limit is settled, and the run is not resumed twice.
func TestChatWaitGoesOnAtItsLimitOnAnotherWorker(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		asked := site.clock.Now()
		id := site.ask(t, site.worker(t, "worker-1"), map[string]any{"resumeAmount": 10.0, "resumeUnit": "minutes"})

		service := site.worker(t, "worker-2")
		wait, err := service.ActiveWait(site.ctx, site.tenant, id)
		if err != nil || wait.Mode != engine.WaitModeChat {
			t.Fatalf("ActiveWait() = (%q, %v), want a chat wait", wait.Mode, err)
		}
		links, _ := service.WaitingLinks(site.ctx, site.tenant, id)
		if !links.ChatWait || links.ChatMessage != "Which size?" || links.ResumeURL != "" ||
			links.ResumeAt == nil || links.ResumeAt.Sub(asked.Add(10*time.Minute)).Abs() > time.Millisecond {
			t.Errorf("WaitingLinks() = %+v, want the question, no link, and the limit as when the run goes on", links)
		}
		if timedOut, err := service.ChatWaitTimedOut(site.ctx, site.tenant, id); err != nil || timedOut {
			t.Errorf("ChatWaitTimedOut() = (%v, %v) while the question is open", timedOut, err)
		}

		site.clock.Advance(10*time.Minute - time.Second)
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 0 {
			t.Fatalf("SweepWaits() before the limit = (%d, %v), want nothing settled", settled, err)
		}
		site.clock.Advance(time.Second)
		if err := site.reply(service, wait.ResumeToken, "Large"); !errors.Is(err, repository.ErrWaitExpired) {
			t.Errorf("a reply at the limit = %v, want %v", err, repository.ErrWaitExpired)
		}
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 1 {
			t.Fatalf("SweepWaits() at the limit = (%d, %v), want the wait settled", settled, err)
		}
		if err := site.reply(service, wait.ResumeToken, "Large"); !errors.Is(err, repository.ErrWaitConsumed) && !errors.Is(err, repository.ErrWaitNotFound) {
			t.Errorf("a reply after the limit was settled = %v, want it refused", err)
		}
		if settled, err := site.worker(t, "worker-3").SweepWaits(site.ctx); err != nil || settled != 0 {
			t.Errorf("a second sweep = (%d, %v), want nothing left", settled, err)
		}
		// The run is queued, on no message of the visitor's.
		if timedOut, err := service.ChatWaitTimedOut(site.ctx, site.tenant, id); err != nil || !timedOut {
			t.Errorf("ChatWaitTimedOut() = (%v, %v), want the question known to have gone unanswered", timedOut, err)
		}
		if timedOut, err := service.ChatWaitTimedOut(site.ctx, repository.TenantScope{ID: "another"}, id); err != nil || timedOut {
			t.Errorf("ChatWaitTimedOut() for another tenant = (%v, %v), want nothing said", timedOut, err)
		}

		finished := site.work(t, service, id)
		if finished.Status != execution.StatusSucceeded {
			t.Fatalf("status = %q (%s), want the run finished", finished.Status, finished.Error)
		}
		if items := waitNodeOutput(t, chatLimitNodeRun(t, finished, "ask").Output); len(items) != 1 || items[0]["chatInput"] != "a shirt" {
			t.Errorf("the node passed on %v, want the items it was given", items)
		}
		if response := string(chatLimitNodeRun(t, finished, "after").Response); !strings.Contains(response, "Got a shirt") {
			t.Errorf("the next node said %s, want it run on the passed items", response)
		}
	})
}

// The chat finds the run a reply belongs to by its session's claim, which its
// message renewed for the default wait. A longer limit keeps the claim as the
// run suspends, on the worker, with no stream there to do it: for the first
// question, and for one the run asks again after the first one's limit.
func TestChatWaitLongerThanTheSessionKeepsItsClaim(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		worker := site.worker(t, "worker-1")
		limit := map[string]any{"resumeAmount": 3.0, "resumeUnit": "days"}
		site.ask(t, worker, limit)
		// The same chat with a second question behind the first.
		workflows := repository.NewWorkflowStore(site.db.DB)
		stored, err := workflows.Get(site.ctx, site.tenant, "wf_chat_limit")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		document := stored.LatestVersion.Document
		for index := range document.Nodes {
			if document.Nodes[index].ID == "after" {
				document.Nodes[index].Parameters = map[string]any{"operation": "sendAndWait", "message": "Still there?",
					"options": map[string]any{"limitWaitTime": map[string]any{"values": limit}}}
			}
		}
		if _, err := workflows.SaveDraft(site.ctx, site.tenant, document); err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		if stored, err = workflows.Activate(site.ctx, site.tenant, stored.ID, site.catalog); err != nil {
			t.Fatalf("Activate() error = %v", err)
		}
		queued, err := site.store.QueueTriggered(site.ctx, site.tenant, stored.ID, stored.ActiveVersion.ID, execution.TriggerWebhook, "chat",
			json.RawMessage(`{"action":"sendMessage","sessionId":"s-2","chatInput":"a shirt"}`))
		if err != nil {
			t.Fatalf("QueueTriggered() error = %v", err)
		}
		const route, session = "route-chat-limit", "chat-session:s-2"
		if _, _, err := workflows.ClaimDeliveryRecord(site.ctx, site.tenant.ID, route, session, queued.ID, 25*time.Hour); err != nil {
			t.Fatalf("ClaimDeliveryRecord() error = %v", err)
		}
		kept := func(question string, asked time.Time) {
			t.Helper()
			found, claimed, err := workflows.ClaimDeliveryRecord(site.ctx, site.tenant.ID, route, session, "", time.Hour)
			if err != nil || claimed || found.ExecutionID != queued.ID {
				t.Fatalf("%s: the session's claim = (%+v, %v, %v), want it to name the run", question, found, claimed, err)
			}
			if want := asked.Add(72*time.Hour + engine.ChatSessionMargin); found.ExpiresAt.Sub(want).Abs() > time.Second {
				t.Errorf("%s: the session is kept until %v, want %v", question, found.ExpiresAt, want)
			}
		}

		asked := site.clock.Now()
		if record := site.work(t, worker, queued.ID); record.Status != execution.StatusWaiting {
			t.Fatalf("status = %q (%s), want the first question", record.Status, record.Error)
		}
		kept("the first question", asked)

		site.clock.Advance(72 * time.Hour)
		if _, err := worker.SweepWaits(site.ctx); err != nil {
			t.Fatalf("SweepWaits() error = %v", err)
		}
		// Both runs go on: the first chat's to its end, this one to its second
		// question.
		asked = site.clock.Now()
		site.work(t, worker, queued.ID)
		if record := site.work(t, worker, queued.ID); record.Status != execution.StatusWaiting {
			t.Fatalf("status = %q (%s), want the second question", record.Status, record.Error)
		}
		kept("the second question", asked)
	})
}

// A reply just before the limit is the node's output, and the limit then
// finds nothing to settle.
func TestChatReplyJustBeforeTheLimitWins(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		service := site.worker(t, "worker-1")
		id := site.ask(t, service, map[string]any{"resumeAmount": 10.0, "resumeUnit": "seconds"})
		wait, err := service.ActiveWait(site.ctx, site.tenant, id)
		if err != nil {
			t.Fatalf("ActiveWait() error = %v", err)
		}
		site.clock.Advance(10*time.Second - time.Millisecond)
		if err := site.reply(service, wait.ResumeToken, "Large"); err != nil {
			t.Fatalf("a reply a millisecond before the limit = %v, want it taken", err)
		}
		site.clock.Advance(time.Minute)
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 0 {
			t.Errorf("SweepWaits() after the reply = (%d, %v), want nothing settled", settled, err)
		}
		if timedOut, err := service.ChatWaitTimedOut(site.ctx, site.tenant, id); err != nil || timedOut {
			t.Errorf("ChatWaitTimedOut() = (%v, %v), want an answered question", timedOut, err)
		}
		finished := site.work(t, service, id)
		if response := string(chatLimitNodeRun(t, finished, "after").Response); finished.Status != execution.StatusSucceeded || !strings.Contains(response, "Got Large") {
			t.Errorf("run %s, next node said %s; want the reply used", finished.Status, response)
		}
	})
}

// The reply and the limit race on the store: one of them takes the wait, and
// the run continues once.
func TestChatReplyRacingTheLimitContinuesTheRunOnce(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		service := site.worker(t, "worker-1")
		id := site.ask(t, service, map[string]any{"resumeAmount": 10.0, "resumeUnit": "seconds"})
		wait, err := service.ActiveWait(site.ctx, site.tenant, id)
		if err != nil {
			t.Fatalf("ActiveWait() error = %v", err)
		}
		// Two workers whose clocks disagree about the limit by a moment, so
		// both consider the wait theirs to take.
		site.clock.Advance(10*time.Second - time.Millisecond)
		ahead := newWaitClock()
		ahead.now = site.clock.Now().Add(time.Millisecond)
		sweeper := waitTestServiceWithClock(t, site.store, site.catalog, site.executors, "worker-2", ahead, &waitTimerStub{})
		replied := make(chan error, 1)
		go func() { replied <- site.reply(service, wait.ResumeToken, "Large") }()
		settled, sweepErr := sweeper.SweepWaits(site.ctx)
		replyErr := <-replied
		if sweepErr != nil && !strings.Contains(sweepErr.Error(), "locked") {
			t.Fatalf("SweepWaits() error = %v", sweepErr)
		}
		if took := replyErr == nil; took == (settled == 1) {
			t.Fatalf("the reply = %v and the sweep settled %d, want exactly one to take the wait", replyErr, settled)
		}
		want := "Got a shirt"
		if replyErr == nil {
			want = "Got Large"
		}
		finished := site.work(t, service, id)
		if response := string(chatLimitNodeRun(t, finished, "after").Response); finished.Status != execution.StatusSucceeded || !strings.Contains(response, want) {
			t.Errorf("run %s, next node said %s; want %q", finished.Status, response, want)
		}
		if worked, err := service.RunOnce(site.ctx); err != nil || worked {
			t.Errorf("RunOnce() again = (%v, %v), want nothing left queued", worked, err)
		}
	})
}

// Without a limit nothing changed: the wait lasts a day, names no time the
// run goes on at, and then fails the run by name.
func TestChatWaitWithNoLimitStillFailsAfterADay(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		service := site.worker(t, "worker-1")
		id := site.ask(t, service, nil)
		if links, _ := service.WaitingLinks(site.ctx, site.tenant, id); links.ResumeAt != nil {
			t.Errorf("ResumeAt = %v, want none: the run fails then", links.ResumeAt)
		}
		site.clock.Advance(24*time.Hour - time.Second)
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 0 {
			t.Fatalf("SweepWaits() within the day = (%d, %v), want nothing settled", settled, err)
		}
		site.clock.Advance(time.Second)
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 1 {
			t.Fatalf("SweepWaits() after a day = (%d, %v), want the wait settled", settled, err)
		}
		record, err := service.Get(site.ctx, site.tenant, id)
		if err != nil || record.Status != execution.StatusFailed || !strings.Contains(string(record.Error), repository.WaitExpiredCode) {
			t.Errorf("run = %s, %s (%v); want it failed as %s", record.Status, record.Error, err, repository.WaitExpiredCode)
		}
	})
}

// The longest limit the node takes is one the service holds.
func TestChatWaitHoldsALimitOfSevenDays(t *testing.T) {
	eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
		service := site.worker(t, "worker-1")
		id := site.ask(t, service, map[string]any{"resumeAmount": 7.0, "resumeUnit": "days"})
		site.clock.Advance(engine.MaxWaitTTL)
		if settled, err := service.SweepWaits(site.ctx); err != nil || settled != 1 {
			t.Fatalf("SweepWaits() = (%d, %v), want the wait settled", settled, err)
		}
		if finished := site.work(t, service, id); finished.Status != execution.StatusSucceeded {
			t.Errorf("status = %q (%s), want the run finished", finished.Status, finished.Error)
		}
	})
}
