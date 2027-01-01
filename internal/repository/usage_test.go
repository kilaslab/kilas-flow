package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"gorm.io/gorm"
	"strconv"
	"sync/atomic"
)

// An execution meters itself once, when it becomes terminal, by trigger and
// final status, with its node runs and the model calls its call logs hold;
// a second settle of the same run meters nothing, and deleting the run keeps
// what was metered.
func TestUsageIsMeteredOnceWhenAnExecutionEnds(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		suffix, err := workflow.NewID("u")
		if err != nil {
			t.Fatal(err)
		}
		tenant := repository.TenantScope{ID: "drv-usage-" + suffix}
		other := repository.TenantScope{ID: "drv-usage-other-" + suffix}
		saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion,
			ID:            "drv_usage_wf_" + suffix, Name: "Usage",
			Nodes: []workflow.Node{{
				ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
			}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		executions := repository.NewExecutionStore(db.DB)
		usage := repository.NewUsageStore(db.DB)

		ran, err := executions.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", nil)
		if err != nil {
			t.Fatalf("QueueManualLatest() error = %v", err)
		}
		claimed, _, ok, err := executions.ClaimNext(ctx, "drv-usage-worker", time.Now().Add(time.Minute))
		if err != nil || !ok || claimed.ID != ran.ID {
			t.Fatalf("ClaimNext() = (%q, %v, %v), want %q", claimed.ID, ok, err, ran.ID)
		}
		aiLog := json.RawMessage(`{"entries":[` +
			`{"id":"a-1","kind":"model","name":"gpt-test","item":0,"status":"completed","startedAt":"2026-12-03T10:00:00Z","usage":{"promptTokens":30,"completionTokens":12,"totalTokens":42}},` +
			`{"id":"a-2","parentId":"a-1","kind":"tool","name":"fetch","item":0,"status":"completed","startedAt":"2026-12-03T10:00:01Z"},` +
			`{"id":"a-3","kind":"model","name":"gpt-test","item":0,"status":"completed","startedAt":"2026-12-03T10:00:02Z","usage":{"promptTokens":50,"completionTokens":8}},` +
			`{"id":"a-4","kind":"model","name":"local-llm","item":0,"status":"failed","startedAt":"2026-12-03T10:00:03Z"}` +
			`]}`)
		now := time.Now().UTC()
		if _, err := executions.CreateNodeRuns(ctx, tenant, []execution.NodeRun{
			{
				TenantID: tenant.ID, ExecutionID: ran.ID, NodeID: "manual", Attempt: 1, Sequence: 1,
				Status: execution.StatusSucceeded, Input: json.RawMessage(`{}`), Output: json.RawMessage(`[[{}]]`),
				StartedAt: now, FinishedAt: &now, LeaseOwner: claimed.LeaseOwner,
			},
			{
				TenantID: tenant.ID, ExecutionID: ran.ID, NodeID: "agent", Attempt: 1, Sequence: 2,
				Status: execution.StatusSucceeded, Input: json.RawMessage(`{}`), Output: json.RawMessage(`[[{}]]`),
				AILog: aiLog, StartedAt: now, FinishedAt: &now, LeaseOwner: claimed.LeaseOwner,
			},
		}); err != nil {
			t.Fatalf("CreateNodeRuns() error = %v", err)
		}
		claimed.Status = execution.StatusSucceeded
		claimed.Output = json.RawMessage(`[]`)
		claimed.Error = json.RawMessage(`null`)
		claimed.FinishedAt = &now
		settled, err := executions.UpdateRuntime(ctx, tenant, claimed)
		if err != nil {
			t.Fatalf("UpdateRuntime() error = %v", err)
		}
		// The same settle again, as after an answer that was lost, changes
		// nothing, so it must meter nothing either. Another one lost its lease.
		if again, err := executions.UpdateRuntime(ctx, tenant, claimed); err != nil || again.Status != settled.Status || string(again.Output) != string(settled.Output) {
			t.Fatalf("UpdateRuntime() again = %q, %v, want the run as it was settled", again.Status, err)
		}
		later, ended := now.Add(time.Second), claimed
		ended.FinishedAt, ended.Status = &later, execution.StatusFailed
		if _, err := executions.UpdateRuntime(ctx, tenant, ended); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("another UpdateRuntime() error = %v, want ErrNotFound", err)
		}

		// A queued run cancelled before any worker took it.
		dropped, err := executions.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", nil)
		if err != nil {
			t.Fatalf("QueueManualLatest() error = %v", err)
		}
		if cancelled, err := executions.Cancel(ctx, tenant, dropped.ID); err != nil || cancelled.Status != execution.StatusCancelled {
			t.Fatalf("Cancel() = (%q, %v), want cancelled", cancelled.Status, err)
		}
		if _, err := executions.Cancel(ctx, tenant, dropped.ID); err != nil {
			t.Fatalf("second Cancel() error = %v", err)
		}

		// Deleting a run does not take back what it used.
		if err := executions.DeleteFinished(ctx, tenant, settled.ID, func(string, string) error { return nil }); err != nil {
			t.Fatalf("DeleteFinished() error = %v", err)
		}

		day := settled.FinishedAt.UTC().Format(repository.UsageDayLayout)
		from := now.Add(-48 * time.Hour).Format(repository.UsageDayLayout)
		to := now.Add(48 * time.Hour).Format(repository.UsageDayLayout)
		got, err := usage.Usage(ctx, tenant, repository.UsageQuery{From: from, To: to, Granularity: repository.UsageTotal})
		if err != nil {
			t.Fatalf("Usage() error = %v", err)
		}
		wantRows := []repository.UsageRow{
			{Period: "total", Trigger: execution.TriggerManual, Status: execution.StatusCancelled, Executions: 1},
			{Period: "total", Trigger: execution.TriggerManual, Status: execution.StatusSucceeded, Executions: 1, NodeRuns: 2},
		}
		if len(got.Executions) != len(wantRows) {
			t.Fatalf("Usage().Executions = %+v, want %+v", got.Executions, wantRows)
		}
		for i, want := range wantRows {
			row := got.Executions[i]
			row.DurationMs = 0
			if row != want {
				t.Errorf("Usage().Executions[%d] = %+v, want %+v", i, row, want)
			}
		}
		wantModels := []repository.UsageModelRow{
			{Period: "total", Model: "gpt-test", Calls: 2, PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100},
			{Period: "total", Model: "local-llm", Calls: 1},
		}
		if len(got.Models) != len(wantModels) {
			t.Fatalf("Usage().Models = %+v, want %+v", got.Models, wantModels)
		}
		for i, want := range wantModels {
			if got.Models[i] != want {
				t.Errorf("Usage().Models[%d] = %+v, want %+v", i, got.Models[i], want)
			}
		}

		byDay, err := usage.Usage(ctx, tenant, repository.UsageQuery{From: day, To: day, Granularity: repository.UsageByDay})
		if err != nil {
			t.Fatalf("Usage(day) error = %v", err)
		}
		for _, row := range byDay.Executions {
			if row.Status == execution.StatusSucceeded && row.Period != day {
				t.Errorf("succeeded run filed under %q, want the day it finished, %q", row.Period, day)
			}
		}
		byMonth, err := usage.Usage(ctx, tenant, repository.UsageQuery{From: from, To: to, Granularity: repository.UsageByMonth})
		if err != nil {
			t.Fatalf("Usage(month) error = %v", err)
		}
		for _, row := range byMonth.Models {
			if row.Period != day[:7] && row.Period != now.Add(-48*time.Hour).Format("2006-01") && row.Period != now.Add(48*time.Hour).Format("2006-01") {
				t.Errorf("month period = %q, want a YYYY-MM month", row.Period)
			}
		}

		// Another tenant's ledger is its own.
		empty, err := usage.Usage(ctx, other, repository.UsageQuery{From: from, To: to, Granularity: repository.UsageTotal})
		if err != nil {
			t.Fatalf("Usage(other) error = %v", err)
		}
		if len(empty.Executions) != 0 || len(empty.Models) != 0 {
			t.Errorf("another tenant reads %+v, want nothing", empty)
		}

		if _, err := usage.Usage(ctx, tenant, repository.UsageQuery{From: from, To: to, Granularity: "hour"}); err == nil {
			t.Error("Usage(hour) succeeded, want an unknown granularity refused")
		}
	})
}

// Every run that ends asks for this, and a database may be far away: what a run used is
// one read, its call logs one more, and only a run that failed is read back.
func TestTheEndOfARunAsksTheDatabaseLittle(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-end-reads"}
		suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
		saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_end_wf_" + suffix, Name: "End",
			Nodes: []workflow.Node{{
				ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1),
			}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		executions := repository.NewExecutionStore(db.DB)
		var reads atomic.Int64
		name := "count_reads_" + suffix
		if err := db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
			// A statement inside another is only built, not sent.
			if !tx.DryRun {
				reads.Add(1)
			}
		}); err != nil {
			t.Fatal(err)
		}
		own := int64(0)
		if db.Dialector.Name() == "postgres" {
			own = 1 // whether the day's row is there
		}
		for status, most := range map[execution.Status]int64{execution.StatusSucceeded: 1, execution.StatusFailed: 5} {
			if _, err := executions.QueueManualLatest(ctx, tenant, saved.ID, driverCatalog(), "", nil); err != nil {
				t.Fatalf("QueueManualLatest() error = %v", err)
			}
			claimed, _, ok, err := executions.ClaimNext(ctx, "drv-end-worker", time.Now().Add(time.Minute))
			if err != nil || !ok {
				t.Fatalf("ClaimNext() = %v, %v", ok, err)
			}
			now := time.Now().UTC()
			claimed.Status, claimed.FinishedAt = status, &now
			claimed.Output, claimed.Error = json.RawMessage(`[]`), json.RawMessage(`null`)
			before := reads.Load()
			ended, err := executions.UpdateRuntime(ctx, tenant, claimed)
			if err != nil || ended.Status != status || ended.LeaseOwner != "" || ended.FinishedAt == nil {
				t.Fatalf("UpdateRuntime(%s) = %+v, %v", status, ended, err)
			}
			if asked := reads.Load() - before; asked > most+own {
				t.Errorf("the end of a run that %s read %d times, want at most %d", status, asked, most+own)
			}
		}
	})
}
