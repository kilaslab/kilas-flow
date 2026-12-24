package webhook_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An endpoint's run is held to the same memory in each way it can run. One that
// is refused fails and tells its caller so, and one that fits is answered and
// stored whole, although it is too large to be written at once.
func TestAnEndpointsRunKeepsToTheMemoryForRuns(t *testing.T) {
	const megabyte = 1 << 20
	test := func(t *testing.T, postgres bool) {
		pool := runmemory.New(64*megabyte, postgres)
		withPool := func(deps *engine.ServiceDeps) { deps.Memory = pool }
		h := harness{}
		if postgres {
			tenant := repository.TenantScope{ID: "endpoint-memory"}
			db, _ := splitPostgres(t, tenant)
			h = newHarnessConfigured(t, db, tenant, withPool)
		} else {
			h = newHarnessWith(t, withPool)
		}
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
		size := 0
		acts.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
			items := make([]workflow.Item, size)
			for index := range items {
				items[index].JSON = map[string]any{"text": string(rune('a'+index%26)) + strings.Repeat("x", megabyte)}
			}
			return workflow.NodeOutput{items}, nil
		}
		for _, mode := range []string{"fast", "automatic", "durable"} {
			// Three steps of 5 MB and what is handed on: too much for one write,
			// which is how a fast run is written.
			steps := []workflow.Node{acts.node("one"), acts.node("two"), acts.node("three"), respondNode(`{"ok":true}`, 200)}
			active := h.activate(t, endpointDocument("Memory "+mode, withExecution(fastEndpoint("/memory-"+mode, nil), mode), steps...))
			router, base := h.endpointServer(t)
			size = 40
			if response := call(router, base+"/v1/memory-"+mode); response.Code != http.StatusInternalServerError && response.Code != http.StatusBadGateway {
				t.Errorf("%s: a run of 40 MB is answered %d %s", mode, response.Code, response.Body)
			}
			refused := h.stored(t, active.ID, 1)[0]
			if refused.Status != execution.StatusFailed || !strings.Contains(string(refused.Error), runmemory.Setting) || len(refused.NodeRuns) != 2 {
				t.Errorf("%s: a run of 40 MB is stored as %s with %d steps: %s", mode, refused.Status, len(refused.NodeRuns), refused.Error)
			}
			size = 5
			if mode == "fast" {
				size = 1
			}
			if response := call(router, base+"/v1/memory-"+mode); response.Code != http.StatusOK || response.Body.String() != `{"ok":true}` {
				t.Errorf("%s: a run that fits is answered %d %.200s", mode, response.Code, response.Body)
			}
			whole := h.stored(t, active.ID, 2)[0]
			if whole.Status != execution.StatusSucceeded || len(whole.NodeRuns) != 5 || len(whole.NodeRuns[3].Output) < size*megabyte || len(whole.NodeRuns[3].Input) < size*megabyte {
				t.Errorf("%s: a run that fits is stored as %s with %d steps: %s", mode, whole.Status, len(whole.NodeRuns), whole.Error)
			}
			eventually(t, mode+": the run gives its memory back", func() bool { return pool.Taken() == 0 })
		}
	}
	t.Run("sqlite", func(t *testing.T) { test(t, false) })
	t.Run("postgres", func(t *testing.T) {
		if os.Getenv("KILASFLOW_TEST_POSTGRES_DSN") == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
		}
		test(t, true)
	})
}
