package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The runs that a stopping server cuts off are started again by another one, if they did
// nothing yet that would then happen twice and nobody waits for them at the first.
func TestAStoppingServerLeavesItsRunsToTheNextOne(t *testing.T) {
	for _, inline := range []bool{false, true} {
		for name, test := range map[string]struct {
			acts, waited, cancelled bool
			want                    execution.Status
		}{
			"only read":               {want: execution.StatusSucceeded},
			"did something":           {acts: true, want: execution.StatusCancelled},
			"somebody waits":          {waited: true, want: execution.StatusCancelled},
			"somebody cancels it too": {cancelled: true, want: execution.StatusCancelled},
		} {
			if inline && test.waited {
				continue // The caller of such a run was answered as it began.
			}
			t.Run(map[bool]string{false: "queued", true: "acknowledged"}[inline]+", "+name, func(t *testing.T) {
				eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
					definition := multiprocessDefinition("test.reads", "test.reads")
					definition.Harmless = func(map[string]any) bool { return !test.acts }
					definition.AsksFirst = test.acts
					if err := site.catalog.Register(definition); err != nil {
						t.Fatal(err)
					}
					var reads atomic.Int64
					reading := make(chan struct{})
					if err := site.executors.Register("test.reads", engine.ExecutorFunc(func(ctx context.Context, _ workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
						if test.acts {
							if err := request.Effects(ctx); err != nil {
								return nil, err
							}
						}
						if reads.Add(1) == 1 {
							close(reading)
							<-ctx.Done()
							return nil, ctx.Err()
						}
						return workflow.NodeOutput{input["main"]}, nil
					})); err != nil {
						t.Fatal(err)
					}
					workflows := repository.NewWorkflowStore(site.db.DB)
					if _, err := workflows.SaveDraft(site.ctx, site.tenant, workflow.Document{
						SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_reads", Name: "Reads", Settings: map[string]any{},
						Nodes: []workflow.Node{
							{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
							{ID: "read", Name: "Read", Type: "test.reads", TypeVersion: workflow.V(1)},
						},
						Connections: []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain,
							Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "read", Port: "main"}}},
					}); err != nil {
						t.Fatal(err)
					}
					stored, err := workflows.Activate(site.ctx, site.tenant, "wf_reads", site.catalog)
					if err != nil {
						t.Fatal(err)
					}

					first := site.process(t, "stops", site.store, time.Minute)
					var id string
					if !inline {
						record, err := site.store.QueueManualLatest(site.ctx, site.tenant, "wf_reads", site.catalog, "", json.RawMessage(`{"from":"caller"}`))
						if err != nil {
							t.Fatal(err)
						}
						id = record.ID
						if test.waited {
							defer first.Awaited(site.tenant, "wf_reads", id)()
						}
					} else if err := first.EnableInline(engine.InlineOptions{Concurrency: 4}); err != nil {
						t.Fatal(err)
					}
					if err := first.Start(site.ctx, 1); err != nil {
						t.Fatal(err)
					}
					if inline {
						run, err := first.StartInline(site.ctx, repository.WebhookBinding{TenantID: site.tenant.ID, WorkflowID: "wf_reads",
							WorkflowVersionID: stored.ActiveVersion.ID, NodeID: "start"}, engine.Payload{Text: []byte(`{"from":"caller"}`)}, true)
						if err != nil {
							t.Fatal(err)
						}
						id = run.ID
					}
					<-reading
					if test.cancelled {
						// As another process asks for it: this one has not heard of it yet.
						if err := site.db.Table("executions").Where("id = ?", id).Update("status", string(execution.StatusCancelling)).Error; err != nil {
							t.Fatal(err)
						}
					}
					window, over := context.WithTimeout(site.ctx, 200*time.Millisecond)
					defer over()
					_ = first.Drain(window)
					rest, over := context.WithTimeout(site.ctx, 10*time.Second)
					defer over()
					if err := first.Drain(rest); err != nil {
						t.Fatal(err)
					}

					ctx, stop := context.WithCancel(site.ctx)
					defer stop()
					if err := site.process(t, "next", site.store, time.Minute).Start(ctx, 1); err != nil {
						t.Fatal(err)
					}
					record := site.settled(t, id)
					again := int64(1)
					if test.want == execution.StatusSucceeded {
						again = 2
					}
					if record.Status != test.want || reads.Load() != again {
						t.Errorf("the run is %q %s after %d tries, want %q after %d", record.Status, record.Error, reads.Load(), test.want, again)
					}
					if test.want == execution.StatusSucceeded && !strings.Contains(string(record.Output), "caller") {
						t.Errorf("the run ended with %s, want what it was started with", record.Output)
					}
					steps := make([]string, 0, len(record.NodeRuns))
					for _, step := range record.NodeRuns {
						steps = append(steps, step.NodeID)
					}
					if !slices.Equal(steps, []string{"start", "read"}) {
						t.Errorf("the steps %v are stored, want each once", steps)
					}
				})
			})
		}
	}
}
