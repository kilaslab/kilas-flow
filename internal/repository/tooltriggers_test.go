package repository_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const toolTriggerType = "kilasflow.toolTrigger"

// toolDocument is a workflow with one tool trigger for each name.
func toolDocument(id string, names ...string) workflow.Document {
	document := listDocument(id, "Tools of "+id)
	document.Nodes = nil
	for _, name := range names {
		document.Nodes = append(document.Nodes, workflow.Node{
			ID: "n" + string(rune('a'+len(document.Nodes))), Name: "Tool " + string(rune('a'+len(document.Nodes))),
			Type: toolTriggerType, TypeVersion: workflow.V(1), Parameters: map[string]any{"name": name},
		})
	}
	document.Connections = []workflow.Connection{}
	return document
}

func parameterTools(document workflow.Document) []repository.ToolTrigger {
	var tools []repository.ToolTrigger
	for _, node := range document.Nodes {
		name, _ := node.Parameters["name"].(string)
		tools = append(tools, repository.ToolTrigger{
			NodeID: node.ID, Name: name, Description: "Does " + name,
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}
	return tools
}

func toolCatalog() activationCatalog {
	return activationCatalog{toolTriggerType: {
		Type: toolTriggerType, Version: workflow.V(1),
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
	}}
}

func toolNames(t *testing.T, store *repository.GORMWorkflowStore, tenant repository.TenantScope) []string {
	t.Helper()
	bindings, err := store.Tools(context.Background(), tenant)
	if err != nil {
		t.Fatalf("Tools() error = %v", err)
	}
	names := []string{}
	for _, binding := range bindings {
		names = append(names, binding.Name)
	}
	return names
}

// A tool is callable exactly while its workflow is active, at the revision
// that is active, and only in its own tenant.
func TestToolsFollowActivation(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, other := repository.TenantScope{ID: "drv-tools"}, repository.TenantScope{ID: "drv-tools-other"}
		store := repository.NewWorkflowStore(db.DB).WithTools(parameterTools)

		saved, err := store.SaveDraft(ctx, tenant, toolDocument("wf_tools", "register", "check_status"))
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		if names := toolNames(t, store, tenant); len(names) != 0 {
			t.Fatalf("a draft publishes %v", names)
		}
		active, err := store.Activate(ctx, tenant, saved.ID, toolCatalog())
		if err != nil {
			t.Fatalf("Activate() error = %v", err)
		}
		if _, err := store.SetMetadata(ctx, tenant, saved.ID, map[string]string{"agent": "mira"}); err != nil {
			t.Fatalf("SetMetadata() error = %v", err)
		}
		if names := toolNames(t, store, tenant); !reflect.DeepEqual(names, []string{"check_status", "register"}) {
			t.Fatalf("Tools() = %v, want both by name", names)
		}
		tool, err := store.Tool(ctx, tenant, "register")
		if err != nil {
			t.Fatalf("Tool() error = %v", err)
		}
		want := repository.ToolBinding{
			Name: "register", Description: "Does register",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			WorkflowID:  saved.ID, WorkflowVersionID: active.ActiveVersion.ID, WorkflowName: saved.Name,
			NodeID: "na", Metadata: map[string]string{"agent": "mira"},
		}
		if !reflect.DeepEqual(tool, want) {
			t.Errorf("Tool() = %+v\nwant %+v", tool, want)
		}
		if _, err := store.Tool(ctx, other, "register"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Tool(other tenant) error = %v, want ErrNotFound", err)
		}
		if names := toolNames(t, store, other); len(names) != 0 {
			t.Errorf("Tools(other tenant) = %v, want none", names)
		}

		// A new revision replaces what is published, name included.
		if _, err := store.SaveDraft(ctx, tenant, toolDocument("wf_tools", "enroll")); err != nil {
			t.Fatalf("SaveDraft(revised) error = %v", err)
		}
		if names := toolNames(t, store, tenant); len(names) != 2 {
			t.Errorf("saving a draft changed what is published: %v", names)
		}
		if _, err := store.Activate(ctx, tenant, saved.ID, toolCatalog()); err != nil {
			t.Fatalf("Activate(revised) error = %v", err)
		}
		if names := toolNames(t, store, tenant); !reflect.DeepEqual(names, []string{"enroll"}) {
			t.Errorf("Tools(after re-activation) = %v, want only the revised tool", names)
		}

		if _, err := store.Deactivate(ctx, tenant, saved.ID); err != nil {
			t.Fatalf("Deactivate() error = %v", err)
		}
		if names := toolNames(t, store, tenant); len(names) != 0 {
			t.Errorf("Tools(after deactivation) = %v, want none", names)
		}
		if _, err := store.Activate(ctx, tenant, saved.ID, toolCatalog()); err != nil {
			t.Fatalf("Activate(again) error = %v", err)
		}
		if err := store.Delete(ctx, tenant, saved.ID); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if names := toolNames(t, store, tenant); len(names) != 0 {
			t.Errorf("Tools(after deletion) = %v, want none", names)
		}
	})
}

// A name belongs to one tool of a tenant, and an activation it refuses leaves
// everything as it was.
func TestAToolNameIsTakenOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, other := repository.TenantScope{ID: "drv-tool-names"}, repository.TenantScope{ID: "drv-tool-names-other"}
		store := repository.NewWorkflowStore(db.DB).WithTools(parameterTools)
		save := func(tenant repository.TenantScope, id string, names ...string) string {
			t.Helper()
			saved, err := store.SaveDraft(ctx, tenant, toolDocument(id, names...))
			if err != nil {
				t.Fatalf("SaveDraft(%s) error = %v", id, err)
			}
			return saved.ID
		}
		owner := save(tenant, "wf_owner", "register")
		if _, err := store.Activate(ctx, tenant, owner, toolCatalog()); err != nil {
			t.Fatalf("Activate(owner) error = %v", err)
		}

		claimant := save(tenant, "wf_claimant", "free_name", "register")
		var conflict *repository.ToolConflictError
		if _, err := store.Activate(ctx, tenant, claimant, toolCatalog()); !errors.As(err, &conflict) {
			t.Fatalf("Activate(claimant) error = %v, want a *ToolConflictError", err)
		}
		if conflict.Name != "register" || conflict.WorkflowID != owner {
			t.Errorf("conflict = %+v, want the name and its owner", conflict)
		}
		if names := toolNames(t, store, tenant); !reflect.DeepEqual(names, []string{"register"}) {
			t.Errorf("Tools(after the refusal) = %v, want the owner's alone", names)
		}
		if stored, err := store.Get(ctx, tenant, claimant); err != nil || stored.Active {
			t.Errorf("the refused workflow is active (%v)", err)
		}

		twice := save(tenant, "wf_twice", "same", "same")
		if _, err := store.Activate(ctx, tenant, twice, toolCatalog()); !errors.As(err, &conflict) || conflict.WorkflowID != twice {
			t.Errorf("Activate(one name twice) error = %v, want a conflict with itself", err)
		}

		// Another tenant has names of its own, and the owner's survives its
		// own re-activation.
		if _, err := store.Activate(ctx, other, save(other, "wf_elsewhere", "register"), toolCatalog()); err != nil {
			t.Errorf("Activate(other tenant) error = %v", err)
		}
		if _, err := store.Activate(ctx, tenant, owner, toolCatalog()); err != nil {
			t.Errorf("Activate(owner again) error = %v", err)
		}
		if _, err := store.Deactivate(ctx, tenant, owner); err != nil {
			t.Fatalf("Deactivate(owner) error = %v", err)
		}
		if _, err := store.Activate(ctx, tenant, claimant, toolCatalog()); err != nil {
			t.Errorf("Activate(claimant, after the owner let go) error = %v", err)
		}
	})
}

// Two activations that claim the same names in opposite orders end with one
// owner and one conflict. In document order each would hold the name the other
// waits for, which PostgreSQL ends as a deadlock.
func TestActivationsClaimingTheSameNamesConflict(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-tool-race"}
		store := repository.NewWorkflowStore(db.DB).WithTools(parameterTools)
		var ids []string
		for id, names := range map[string][]string{"wf_race_a": {"one", "two"}, "wf_race_b": {"two", "one"}} {
			saved, err := store.SaveDraft(ctx, tenant, toolDocument(id, names...))
			if err != nil {
				t.Fatalf("SaveDraft(%s) error = %v", id, err)
			}
			ids = append(ids, saved.ID)
		}
		for round := range 10 {
			results := make(chan error, len(ids))
			for _, id := range ids {
				go func() {
					_, err := store.Activate(ctx, tenant, id, toolCatalog())
					results <- err
				}()
			}
			refused := 0
			for range ids {
				var conflict *repository.ToolConflictError
				if err := <-results; errors.As(err, &conflict) {
					refused++
				} else if err != nil {
					t.Fatalf("round %d: Activate() error = %v, want a conflict or none", round, err)
				}
			}
			if refused != 1 {
				t.Fatalf("round %d: %d activations were refused, want one", round, refused)
			}
			for _, id := range ids {
				if _, err := store.Deactivate(ctx, tenant, id); err != nil {
					t.Fatalf("Deactivate() error = %v", err)
				}
			}
		}
	})
}
