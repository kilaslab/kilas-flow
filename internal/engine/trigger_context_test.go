package engine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A trigger's filter reads the clock the run would. A version that is gone has
// the server's: queueing its run says that it is gone, and a refusal here would
// have the sender try again for ever. A database that is away is worth a retry.
func TestTriggerContextIsTheRunsOwn(t *testing.T) {
	sandbox := newEngineSandbox(t, "kilasflow.db")
	tenant := repository.TenantScope{ID: "tenant-zone"}
	save := func(id string, settings map[string]any) workflow.StoredWorkflow {
		t.Helper()
		stored, err := repository.NewWorkflowStore(sandbox.db.DB).SaveDraft(sandbox.ctx, tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: id, Settings: settings, Connections: []workflow.Connection{},
			Nodes: []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
		})
		if err != nil {
			t.Fatalf("SaveDraft(%s) error = %v", id, err)
		}
		return stored
	}
	named, plain := save("wf_named", map[string]any{"timezone": "America/Lima"}), save("wf_plain", map[string]any{})
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: sandbox.store, Catalog: sandbox.catalog, Runner: engine.NewRunner(sandbox.executors),
		WorkerID: "zones", DefaultTimezone: "Asia/Jakarta", DefaultTimeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	for name, test := range map[string]struct{ workflow, version, want string }{
		"the workflow's own":                {named.ID, named.LatestVersion.ID, "America/Lima"},
		"the server's, when it names none":  {plain.ID, plain.LatestVersion.ID, "Asia/Jakarta"},
		"the server's, for a version gone":  {named.ID, "ver_deleted", "Asia/Jakarta"},
		"the server's, for a workflow gone": {"wf_deleted", "ver_deleted_too", "Asia/Jakarta"},
	} {
		if got, err := service.TriggerContext(sandbox.ctx, tenant, test.workflow, test.version); err != nil || got.Timezone != test.want || got.NullsAsText {
			t.Errorf("%s: TriggerContext() = %+v, %v, want %q", name, got, err, test.want)
		}
	}

	// One saved before 0.2.0 has the mark, and its filter writes a null as its run does.
	before := save("wf_before", map[string]any{workflow.OldResultsSetting: true})
	if got, err := service.TriggerContext(sandbox.ctx, tenant, before.ID, before.LatestVersion.ID); err != nil || !got.NullsAsText {
		t.Errorf("TriggerContext() of a workflow from before = %+v, %v, want nulls as text", got, err)
	}

	_ = sandbox.db.Close()
	if got, err := service.TriggerContext(sandbox.ctx, tenant, named.ID, "ver_unread"); !errors.Is(err, repository.ErrUnavailable) {
		t.Errorf("TriggerContext() without a database = %+v, %v, want ErrUnavailable", got, err)
	}
}
