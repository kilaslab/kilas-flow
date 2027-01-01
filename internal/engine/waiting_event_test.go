package engine_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What a restarted server says of a run that waits is what was said as it began to.
func TestTheWaitingEventIsMadeAgainFromTheRecord(t *testing.T) {
	for _, mode := range []string{engine.WaitModeInterval, engine.WaitModeApproval} {
		t.Run(mode, func(t *testing.T) {
			eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
				actingRun(t, site, false, func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					return nil, &engine.SuspendError{Mode: mode, ExpiresAt: time.Now().Add(time.Hour), ContinueAtLimit: mode == engine.WaitModeApproval}
				})
				id := site.queueActing(t)
				broker := events.NewBroker(events.BrokerOptions{})
				first, err := engine.NewService(engine.ServiceDeps{Executions: site.store, Catalog: site.catalog, Events: broker,
					Runner: engine.NewRunner(site.executors), WorkerID: "first", DefaultTimeout: time.Minute})
				if err != nil {
					t.Fatal(err)
				}
				if worked, err := first.RunOnce(site.ctx); !worked || err != nil {
					t.Fatal(worked, err)
				}
				var told events.Event
				feed := broker.Subscribe(site.tenant.ID, id, 0)
				defer feed.Close()
				for told.Type != engine.EventExecutionWaiting {
					select {
					case told = <-feed.Events():
					case <-time.After(5 * time.Second):
						t.Fatal("nobody was told that the run waits")
					}
				}
				record, err := site.store.Get(site.ctx, site.tenant, id)
				if err != nil || record.Status != execution.StatusWaiting {
					t.Fatal(record.Status, err)
				}
				again, found := site.process(t, "restarted", site.store, time.Minute).WaitingEvent(site.ctx, site.tenant, record)
				if !found || again.NodeID != told.NodeID || again.Status != told.Status || again.WorkflowID != told.WorkflowID || !sameJSON(again.Data, told.Data) {
					t.Errorf("said again: %+v %s, want %+v %s", again, again.Data, told, told.Data)
				}
				if _, err := site.store.Cancel(site.ctx, site.tenant, id); err != nil {
					t.Fatal(err)
				}
				if _, found := first.WaitingEvent(site.ctx, site.tenant, record); found {
					t.Error("a run that is over is said to wait")
				}
			})
		})
	}
}

func sameJSON(left, right json.RawMessage) bool {
	var one, other any
	if json.Unmarshal(left, &one) != nil || json.Unmarshal(right, &other) != nil {
		return false
	}
	first, _ := json.Marshal(one)
	second, _ := json.Marshal(other)
	return string(first) == string(second)
}
