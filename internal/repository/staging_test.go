package repository_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func stage(t *testing.T, store *repository.GORMWorkflowStore, tenant, id, versionID string) repository.StagingState {
	t.Helper()
	state, err := store.StageRevision(context.Background(), repository.TenantScope{ID: tenant}, repository.StageRequest{WorkflowID: id, VersionID: versionID}, endpointCatalog())
	if err != nil {
		t.Fatalf("Stage(%s/%s) error = %v", tenant, id, err)
	}
	return state
}

func save(t *testing.T, store *repository.GORMWorkflowStore, tenant string, document workflow.Document) workflow.Version {
	t.Helper()
	stored, err := store.SaveDraft(context.Background(), repository.TenantScope{ID: tenant}, document)
	if err != nil {
		t.Fatalf("SaveDraft(%s/%s) error = %v", tenant, document.ID, err)
	}
	return stored.LatestVersion
}

func patterns(t *testing.T, list func(context.Context, repository.TenantScope) ([]repository.WebhookBinding, error), tenant string) string {
	t.Helper()
	bindings, err := list(context.Background(), repository.TenantScope{ID: tenant})
	if err != nil {
		t.Fatal(err)
	}
	all := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		all = append(all, binding.WorkflowID+" "+binding.Path)
	}
	return strings.Join(all, ",")
}

// A workflow answers one path on both sides, each with its own revision, and
// whatever lists, counts or reads workflows still knows the one.
func TestStagingStandsBesideProduction(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-st1"}
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id = ?`, tenant.ID) })
		store := newEndpointStore(db)
		users := endpointNode{"in", "GET", "v1", "/users"}
		if err := activateEndpoints(t, store, tenant.ID, endpointDocument("wf_st1", users)); err != nil {
			t.Fatal(err)
		}
		if state, err := store.Staging(ctx, tenant, "wf_st1"); err != nil || state.Active || state.Version != nil {
			t.Fatalf("before the first time: %+v, %v", state, err)
		}
		second := save(t, store, tenant.ID, endpointDocument("wf_st1", users, endpointNode{"new", "GET", "v1", "/new"}))
		state := stage(t, store, tenant.ID, "wf_st1", "")
		if !state.Active || state.Version.Document.Staging.VersionID != second.ID || state.Version.Document.Staging.Revision != 2 {
			t.Errorf("staged %+v, want revision 2 (%s)", state.Version.Document.Staging, second.ID)
		}
		staged := workflow.StagingID("wf_st1")
		if got := patterns(t, store.Endpoints, tenant.ID); got != "wf_st1 /v1/users" {
			t.Errorf("production serves %q", got)
		}
		if got := patterns(t, store.StagingEndpoints, tenant.ID); got != staged+" /v1/new,"+staged+" /v1/users" {
			t.Errorf("staging serves %q", got)
		}

		// The workflow's own draft, history and count know nothing of it.
		stored, err := store.Get(ctx, tenant, "wf_st1")
		if err != nil || stored.LatestVersion.ID != second.ID || stored.LatestVersion.Document.Staging != nil || stored.ActiveVersion.Revision != 1 {
			t.Errorf("the workflow: %+v, %v", stored, err)
		}
		if _, err := store.Get(ctx, tenant, staged); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("staging can be read as a workflow: %v", err)
		}
		page, err := store.ListSummaries(ctx, tenant, repository.WorkflowFilter{})
		if err != nil || len(page.Workflows) != 1 || page.Workflows[0].ID != "wf_st1" {
			t.Errorf("the list has %+v, %v", page.Workflows, err)
		}
		if _, err := store.SaveDraft(ctx, tenant, endpointDocument(staged, users)); err == nil {
			t.Error("a draft was saved over staging")
		}
		if _, err := store.Activate(ctx, tenant, staged, endpointCatalog()); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("staging was published as a workflow: %v", err)
		}
		if err := store.Delete(ctx, tenant, staged); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("staging was deleted as a workflow: %v", err)
		}
		if _, err := store.Staging(ctx, repository.TenantScope{ID: "drv-st1-other"}, "wf_st1"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("another workspace reads staging: %v", err)
		}
		if _, err := store.StageRevision(ctx, repository.TenantScope{ID: "drv-st1-other"}, repository.StageRequest{WorkflowID: "wf_st1"}, endpointCatalog()); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("another workspace stages it: %v", err)
		}

		// Saving changes neither side, and a stop ends staging alone.
		save(t, store, tenant.ID, endpointDocument("wf_st1", endpointNode{"in", "GET", "v1", "/third"}))
		if got := patterns(t, store.StagingEndpoints, tenant.ID); !strings.Contains(got, "/v1/new") {
			t.Errorf("a save moved staging: %q", got)
		}
		if state, err := store.StopStaging(ctx, tenant, "wf_st1"); err != nil || state.Active || state.Version == nil {
			t.Errorf("stopped: %+v, %v", state, err)
		}
		if got := patterns(t, store.StagingEndpoints, tenant.ID); got != "" {
			t.Errorf("staging still serves %q", got)
		}
		if got := patterns(t, store.Endpoints, tenant.ID); got != "wf_st1 /v1/users" {
			t.Errorf("a stop of staging left production with %q", got)
		}
		events, err := store.ListPublishEvents(ctx, tenant, "wf_st1")
		if err != nil {
			t.Fatal(err)
		}
		var actions []string
		for _, event := range events {
			actions = append(actions, string(event.Action))
		}
		if got := strings.Join(actions, ","); got != "unstaged,staged,published" {
			t.Errorf("the history says %s", got)
		}

		// Deleting the workflow takes staging with it.
		stage(t, store, tenant.ID, "wf_st1", second.ID)
		if _, err := store.Deactivate(ctx, tenant, "wf_st1"); err != nil {
			t.Fatal(err)
		}
		if got := patterns(t, store.StagingEndpoints, tenant.ID); got == "" {
			t.Error("switching production off switched staging off")
		}
		if err := store.Delete(ctx, tenant, "wf_st1"); err != nil {
			t.Fatal(err)
		}
		if got := patterns(t, store.StagingEndpoints, tenant.ID); got != "" {
			t.Errorf("a deleted workflow still serves %q", got)
		}
	})
}

// Only what the endpoints lead to runs on staging, and a workflow without one
// cannot go on it.
func TestStagingRunsTheEndpointsAlone(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := newEndpointStore(db)
		document := endpointDocument("wf_st2", endpointNode{"in", "GET", "v1", "/users"})
		hook := workflow.Node{ID: "hook", Name: "hook", Type: "kilasflow.webhook", TypeVersion: workflow.V(1), Parameters: map[string]any{"path": "x"}}
		document.Nodes = append(document.Nodes, hook)
		save(t, store, "drv-st2", document)
		for _, node := range stage(t, store, "drv-st2", "wf_st2", "").Version.Document.Nodes {
			if node.Disabled != (node.ID == "hook") {
				t.Errorf("node %s is off: %v", node.ID, node.Disabled)
			}
		}
		if got := patterns(t, store.StagingEndpoints, "drv-st2"); got != "wf_st2~staging /v1/users" {
			t.Errorf("staging serves %q", got)
		}
		document.ID, document.Name, document.Nodes = "wf_st2b", "wf_st2b", []workflow.Node{hook}
		save(t, store, "drv-st2", document)
		_, err := store.StageRevision(context.Background(), repository.TenantScope{ID: "drv-st2"}, repository.StageRequest{WorkflowID: "wf_st2b"}, endpointCatalog())
		if !errors.Is(err, repository.ErrNothingToStage) {
			t.Errorf("a workflow without an endpoint: %v", err)
		}
	})
}

// Two workflows cannot have one address on staging, as in production, and the
// refused one leaves no trace.
func TestTwoWorkflowsCannotStageOneAddress(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-st3"}
		store := newEndpointStore(db)
		save(t, store, tenant.ID, endpointDocument("wf_st3a", endpointNode{"in", "GET", "v1", "/users/:id"}))
		save(t, store, tenant.ID, endpointDocument("wf_st3b", endpointNode{"in", "GET", "v1", "/users/:user"}))
		stage(t, store, tenant.ID, "wf_st3a", "")
		if _, err := store.StageRevision(ctx, tenant, repository.StageRequest{WorkflowID: "wf_st3b"}, endpointCatalog()); err == nil {
			t.Fatal("two workflows answer one address on staging")
		}
		if state, err := store.Staging(ctx, tenant, "wf_st3b"); err != nil || state.Version != nil {
			t.Errorf("the refused one left %+v, %v", state, err)
		}
		// In production the address is still free.
		if _, err := store.Activate(ctx, tenant, "wf_st3b", endpointCatalog()); err != nil {
			t.Errorf("staging keeps an address from production: %v", err)
		}
	})
}

// The staging address is the workspace's own, stays the same, and says nothing
// about the other.
func TestTheStagingHandle(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-st4-%'`) })
		ctx := context.Background()
		store := newEndpointStore(db)
		a, b := repository.TenantScope{ID: "drv-st4-a"}, repository.TenantScope{ID: "drv-st4-b"}
		handles := make([]string, 16)
		var group sync.WaitGroup
		for index := range handles {
			group.Go(func() {
				var err error
				if handles[index], err = store.StagingHandle(ctx, a); err != nil {
					t.Errorf("StagingHandle() error = %v", err)
				}
			})
		}
		group.Wait()
		for _, handle := range handles {
			if handle != handles[0] {
				t.Fatalf("first requests at once were given %v", handles)
			}
		}
		other, err := store.StagingHandle(ctx, b)
		if err != nil || other == handles[0] {
			t.Errorf("the other workspace has %q, %v", other, err)
		}
		production, err := store.EndpointHandle(ctx, a)
		if err != nil || strings.Contains(handles[0], production) {
			t.Errorf("staging %q, production %q, %v", handles[0], production, err)
		}
		for handle, want := range map[string]string{handles[0]: a.ID, strings.ToUpper(handles[0]): "", production: a.ID, other: b.ID} {
			if want == "" {
				continue
			}
			if got, err := store.TenantForEndpointHandle(ctx, handle); err != nil || got != want {
				t.Errorf("TenantForEndpointHandle(%q) = %q, %v; want %q", handle, got, err, want)
			}
		}
	})
}

// Going back goes back one revision at a time, never to the one that was left.
func TestPreviousPublished(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-st5"}
		store := newEndpointStore(db)
		previous := func(want int) {
			t.Helper()
			found, err := store.PreviousPublished(ctx, tenant, "wf_st5")
			if err != nil {
				t.Fatal(err)
			}
			got := 0
			if found != nil {
				got = found.Revision
			}
			if got != want {
				t.Errorf("previous is revision %d, want %d", got, want)
			}
		}
		versions := []string{""}
		for revision := range 4 {
			versions = append(versions, save(t, store, tenant.ID, endpointDocument("wf_st5", endpointNode{"in", "GET", "v1", fmt.Sprintf("/r%d", revision+1)})).ID)
		}
		publish := func(revision int) {
			t.Helper()
			if _, err := store.PublishVersion(ctx, tenant, "wf_st5", versions[revision], endpointCatalog(), ""); err != nil {
				t.Fatal(err)
			}
		}
		previous(0)
		publish(1)
		previous(0)
		publish(2)
		previous(1)
		// Staging is no publish.
		stage(t, store, tenant.ID, "wf_st5", versions[4])
		previous(1)
		publish(3)
		previous(2)
		publish(2) // back once
		previous(1)
		publish(1) // back twice
		previous(0)
		publish(4) // forward again: back leads to what ran before
		previous(1)
		if _, err := store.Deactivate(ctx, tenant, "wf_st5"); err != nil {
			t.Fatal(err)
		}
		previous(0)
		if _, err := store.PreviousPublished(ctx, repository.TenantScope{ID: "drv-st5-other"}, "wf_st5"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("another workspace: %v", err)
		}
	})
}

// The revision on staging is not pruned from the workflow's history, or there
// would be nothing to promote.
func TestHistoryKeepsTheRevisionOnStaging(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-st6"}
		store := newEndpointStore(db).WithRetention(repository.RetentionPolicy{MaxVersions: 2})
		first := save(t, store, tenant.ID, endpointDocument("wf_st6", endpointNode{"in", "GET", "v1", "/users"}))
		stage(t, store, tenant.ID, "wf_st6", first.ID)
		for revision := range 6 {
			save(t, store, tenant.ID, endpointDocument("wf_st6", endpointNode{"in", "GET", "v1", fmt.Sprintf("/r%d", revision)}))
		}
		if _, err := store.GetVersionByID(ctx, tenant, "wf_st6", first.ID); err != nil {
			t.Errorf("the revision on staging is gone: %v", err)
		}
		if _, err := store.PublishVersion(ctx, tenant, "wf_st6", first.ID, endpointCatalog(), ""); err != nil {
			t.Errorf("it cannot be promoted: %v", err)
		}
		// Staged over and over, staging's own history stays as short, but for those that
		// were live within the hour.
		for range 6 {
			stage(t, store, tenant.ID, "wf_st6", first.ID)
		}
		if err := db.Table("workflow_versions").Where("workflow_id = ?", workflow.StagingID("wf_st6")).
			Update("created_at", time.Now().UTC().Add(-2*time.Hour)).Error; err != nil {
			t.Fatal(err)
		}
		stage(t, store, tenant.ID, "wf_st6", first.ID)
		var kept int64
		if err := db.Table("workflow_versions").Where("workflow_id = ?", workflow.StagingID("wf_st6")).Count(&kept).Error; err != nil || kept > 3 {
			t.Errorf("staging keeps %d revisions, %v", kept, err)
		}
	})
}

// Stages and publishes at once leave one whole state of each.
func TestStagingAndPublishingAtOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-st7"}
		store := newEndpointStore(db)
		var versions []workflow.Version
		for revision := range 3 {
			versions = append(versions, save(t, store, tenant.ID, endpointDocument("wf_st7", endpointNode{"in", "GET", "v1", fmt.Sprintf("/r%d", revision+1)})))
		}
		var group sync.WaitGroup
		for round := range 12 {
			version := versions[round%3]
			group.Go(func() {
				if _, err := store.StageRevision(ctx, tenant, repository.StageRequest{WorkflowID: "wf_st7", VersionID: version.ID}, endpointCatalog()); err != nil {
					t.Errorf("Stage() error = %v", err)
				}
			})
			group.Go(func() {
				if _, err := store.PublishVersion(ctx, tenant, "wf_st7", version.ID, endpointCatalog(), ""); err != nil {
					t.Errorf("PublishVersion() error = %v", err)
				}
			})
		}
		group.Wait()
		state, err := store.Staging(ctx, tenant, "wf_st7")
		if err != nil {
			t.Fatal(err)
		}
		if got, want := patterns(t, store.StagingEndpoints, tenant.ID), fmt.Sprintf("wf_st7~staging /v1/r%d", state.Version.Document.Staging.Revision); got != want {
			t.Errorf("staging serves %q, and says %q", got, want)
		}
		stored, err := store.Get(ctx, tenant, "wf_st7")
		if err != nil {
			t.Fatal(err)
		}
		if got, want := patterns(t, store.Endpoints, tenant.ID), fmt.Sprintf("wf_st7 /v1/r%d", stored.ActiveVersion.Revision); got != want {
			t.Errorf("production serves %q, and says %q", got, want)
		}
	})
}

// What a workflow names that does not exist, or what another workspace has, does
// not go on staging.
func TestStagingRefusesAScopeItCannotKeep(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := repository.TenantScope{ID: "drv-st8"}
		store := newEndpointStore(db)
		document := endpointDocument("wf_st8", endpointNode{"in", "GET", "v1", "/users"})
		document.Nodes[0].Credentials = map[string]string{"httpHeaderAuth": "cred_live"}
		save(t, store, tenant.ID, document)
		for name, scope := range map[string]workflow.StagingScope{
			"nothing chosen":       {},
			"one that is not":      {Credentials: map[string]string{"cred_live": "cred_nobodys"}},
			"two ways to read":     {Credentials: map[string]string{"cred_live": "a", "a": "b"}},
			"something unheard of": {Credentials: map[string]string{"cred_live": "cred_live"}, Allow: []string{"all"}},
		} {
			if state, err := store.StageRevision(context.Background(), tenant, repository.StageRequest{WorkflowID: "wf_st8", Scope: scope}, endpointCatalog()); err == nil {
				t.Errorf("%s: staged %+v", name, state)
			}
		}
		if state, err := store.Staging(context.Background(), tenant, "wf_st8"); err != nil || !reflect.DeepEqual(state, repository.StagingState{}) {
			t.Errorf("the refused ones left %+v, %v", state, err)
		}
	})
}

func TestIsStagingHandle(t *testing.T) {
	for segment, want := range map[string]bool{
		"staging-abcdefgh22223333": true, "Staging-ABCDEFGH22223333": true,
		"staging-": false, "staging-abcdefgh2222333": false, "staging-abcdefgh222233334": false,
		"staging-abcdefgh2222333!": false, "staging-abcdefgh11112222": false, "abcdefgh22": false, "": false,
	} {
		if repository.IsStagingHandle(segment) != want {
			t.Errorf("IsStagingHandle(%q) = %v", segment, !want)
		}
	}
}

// Staging runs a revision from before 0.2.0 with the results it has in
// production, and a new one with the new results.
func TestStagingKeepsTheResultsOfItsRevision(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, tenant := context.Background(), repository.TenantScope{ID: "drv-st-defaults"}
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id = ?`, tenant.ID) })
		store, main := newEndpointStore(db), func(name string) []workflow.Port { return []workflow.Port{{Name: name, Kind: workflow.ConnectionMain}} }
		catalog := endpointCatalog()
		catalog["kilasflow.httpRequest"] = workflow.NodeDefinition{Type: "kilasflow.httpRequest", Version: workflow.V(1), Inputs: main("main"), Outputs: main("main")}
		document := endpointDocument("wf_st_defaults", endpointNode{"in", "GET", "v1", "/users"})
		document.Nodes = append(document.Nodes, workflow.Node{ID: "call", Name: "call", Type: "kilasflow.httpRequest", TypeVersion: workflow.V(1), Parameters: map[string]any{}})
		document.Connections = []workflow.Connection{{ID: "c", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: "in", Port: "main"}, Target: workflow.Endpoint{NodeID: "call", Port: "main"}}}
		saved := save(t, store, tenant.ID, document)
		for _, old := range []bool{false, true} {
			if old {
				if err := db.Table("workflow_versions").Where("id = ?", saved.ID).Update("defaults_version", 0).Error; err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.StageRevision(ctx, tenant, repository.StageRequest{WorkflowID: document.ID}, catalog); err != nil {
				t.Fatal(err)
			}
			state, err := store.Staging(ctx, tenant, document.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got := workflow.KeepsOldResults(state.Version.Document.Nodes[1].Settings); got != old {
				t.Errorf("a revision from before = %v: staging gives the old results = %v", old, got)
			}
		}
	})
}
