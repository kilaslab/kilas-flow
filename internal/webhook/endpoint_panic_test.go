package webhook_test

import (
	"context"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// unwritable is a value whose own JSON method has a bug, as a custom node may
// put out. Nothing notices it before the run's record is made.
type unwritable struct{}

func (unwritable) MarshalJSON() ([]byte, error) { panic("PANIC-TEXT-MARKER-7714") }

// A run in the process that took the request has no worker to catch a panic
// after its last node. It must end like any failed run, in each of the ways
// such a run can end: the server goes on, the caller is answered, the record
// says why, and the place and the lease are free for the next run.
func TestAPanicAfterTheLastNodeFailsThatRunAlone(t *testing.T) {
	broken := map[string]struct {
		do     func()
		output any
		status int
		reason string
	}{
		"an output that panics": {func() {}, unwritable{}, http.StatusOK, "execution.persist_failed"},
		"the goroutine's end":   {runtime.Goexit, 1, http.StatusInternalServerError, "execution.failed"},
	}
	onEachDatabase(t, func(t *testing.T, h harness) {
		reads := h.reading(t)
		h, acts := fastHarness(t, h, engine.FastOptions{Concurrency: 1}, engine.InlineOptions{Concurrency: 1})
		for _, path := range []struct {
			name     string
			endpoint func(string, map[string]any) map[string]any
			step     *step
			node     workflow.Node
			takes    time.Duration
		}{
			{"fast", fastEndpoint, acts, acts.node("work"), 0},
			{"in memory", automaticEndpoint, reads, readingNode("work"), 0},
			{"stored", automaticEndpoint, acts, acts.node("work"), 0},
			{"shown", automaticEndpoint, acts, acts.node("work"), 1200 * time.Millisecond},
		} {
			router, base := h.endpointServer(t)
			for name, bug := range broken {
				t.Run(path.name+"/"+name, func(t *testing.T) {
					first := path.step.calls.Load() + 1
					path.step.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
						if path.step.calls.Load() != first {
							return workflow.NodeOutput{input["main"]}, nil
						}
						time.Sleep(path.takes)
						bug.do()
						return workflow.NodeOutput{{{JSON: map[string]any{"value": bug.output}}}}, nil
					}
					url := "/" + strings.ReplaceAll(strings.ToLower(t.Name()[strings.LastIndex(t.Name(), "/")+1:]+path.name), " ", "-")
					url = strings.NewReplacer("'", "", "_", "-").Replace(url)
					active := h.activate(t, endpointDocument(t.Name(), path.endpoint(url, nil), path.node, respondNode(`{"ok":true}`, 200)))
					if response := call(router, base+"/v1"+url); response.Code != bug.status {
						t.Errorf("answer = %d %s, want %d", response.Code, response.Body, bug.status)
					}
					if response := call(router, base+"/v1"+url); response.Code != http.StatusOK {
						t.Errorf("the next request got %d %s", response.Code, response.Body)
					}
					records := h.stored(t, active.ID, 2)
					if len(records) != 2 {
						t.Fatalf("%d runs were stored, want 2", len(records))
					}
					next, failed := records[0], records[1]
					if next.Status != execution.StatusSucceeded {
						t.Errorf("the next run is %s with %s", next.Status, next.Error)
					}
					if text := string(failed.Error); failed.Status != execution.StatusFailed || !strings.Contains(text, bug.reason) ||
						!strings.Contains(text, "stopped because of a bug in KilasFlow") || strings.Contains(text, "PANIC-TEXT-MARKER") {
						t.Errorf("the run is %s with %s", failed.Status, failed.Error)
					}
					for _, row := range h.rows(t, active.ID) {
						if row.LeaseOwner != "" || row.LeaseExpiresAt != nil {
							t.Errorf("run %s still has a lease", row.ID)
						}
					}
					// Run again by another worker, it would do everything twice.
					if calls := path.step.calls.Load() - first + 1; calls != 2 {
						t.Errorf("the step ran %d times in 2 runs", calls)
					}
				})
			}
		}
	})
}
