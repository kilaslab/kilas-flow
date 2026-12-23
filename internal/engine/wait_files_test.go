package engine_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A run that went on after a pause had no file storage at all: the first pass
// was given one and the pass after a wait was not, so every node behind a Wait
// that opened or made a file failed. The file made before the pause is read
// after it, another one is made, and that one is read too, by the process that
// paused the run and by another worker with nothing but the same directory.
func TestARunReadsAndMakesFilesAfterAPause(t *testing.T) {
	for name, restarted := range map[string]bool{"same process": false, "another worker": true} {
		t.Run(name, func(t *testing.T) {
			eachChatLimitSite(t, func(t *testing.T, site chatLimitSite) {
				root := t.TempDir()
				first := site.workerWithFiles(t, "worker-1", root)
				id := site.queueFilesAroundAPause(t)
				if record := site.work(t, first, id); record.Status != execution.StatusWaiting {
					t.Fatalf("status = %q (%s), want the run waiting", record.Status, record.Error)
				}
				second := first
				if restarted {
					second = site.workerWithFiles(t, "worker-2", root)
				}
				site.clock.Advance(time.Hour + time.Second)
				if settled, err := second.SweepWaits(site.ctx); err != nil || settled != 1 {
					t.Fatalf("SweepWaits() = (%d, %v), want the wait settled", settled, err)
				}
				record := site.work(t, second, id)
				if record.Status != execution.StatusSucceeded {
					t.Fatalf("status = %q (%s), want the run to succeed", record.Status, record.Error)
				}
				for node, want := range map[string]string{"read-before": "made before", "read-after": "made after"} {
					items := waitNodeOutput(t, chatLimitNodeRun(t, record, node).Output)
					if len(items) != 1 || items[0]["read"] != want {
						t.Errorf("%s = %v, want the file's own text %q", node, items, want)
					}
				}
			})
		})
	}
}

// workerWithFiles is a worker whose files are in root, through a store of its
// own: what processes that share a volume have.
func (site chatLimitSite) workerWithFiles(t *testing.T, name, root string) *engine.Service {
	t.Helper()
	files, err := binary.NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: site.store, Catalog: site.catalog, Runner: engine.NewRunner(site.executors),
		WorkerID: name, DefaultTimeout: 30 * time.Second, Binaries: files,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	service.SetClockForTest(site.clock.Now)
	service.SetTimerForTest((&waitTimerStub{}).AfterFunc)
	return service
}

func (site chatLimitSite) queueFilesAroundAPause(t *testing.T) string {
	t.Helper()
	makeFile := func(id, text string) []workflow.Node {
		return []workflow.Node{
			{ID: "text-" + id, Name: "Text " + id, Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"text": text}}},
			{ID: "make-" + id, Name: "Make " + id, Type: nodes.ConvertToFileNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"operation": nodes.ConvertToFileText, "sourceProperty": "text"}},
		}
	}
	readFile := func(id string) workflow.Node {
		return workflow.Node{ID: "read-" + id, Name: "Read " + id, Type: nodes.ExtractFromFileNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"operation": nodes.ExtractOperationText, "destinationKey": "read"}}
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_files_after_a_pause", Name: "Files around a pause",
		Settings: map[string]any{},
	}
	add := func(added ...workflow.Node) {
		for _, node := range added {
			if count := len(document.Nodes); count > 0 {
				before := document.Nodes[count-1].ID
				document.Connections = append(document.Connections, workflow.Connection{
					ID: before + "-" + node.ID, Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: before, Port: "main"}, Target: workflow.Endpoint{NodeID: node.ID, Port: "main"},
				})
			}
			document.Nodes = append(document.Nodes, node)
		}
	}
	add(workflow.Node{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)})
	add(makeFile("before", "made before")...)
	add(workflow.Node{ID: "pause", Name: "Pause", Type: "kilasflow.wait", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": 1.0, "unit": "hours"}})
	add(readFile("before"))
	add(makeFile("after", "made after")...)
	add(readFile("after"))

	saved, err := repository.NewWorkflowStore(site.db.DB).SaveDraft(site.ctx, site.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := site.store.QueueManualLatest(site.ctx, site.tenant, saved.ID, site.catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	return queued.ID
}
