package repository_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sync/errgroup"

	"github.com/kilaslab/kilas-flow/internal/apiroute"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const endpointTestType = "kilasflow.apiEndpoint"

// endpointNode is one API Endpoint node of a fixture document.
type endpointNode struct {
	nodeID, method, version, path string
}

func endpointDocument(id string, nodes ...endpointNode) workflow.Document {
	out := make([]workflow.Node, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, workflow.Node{
			ID: n.nodeID, Name: n.nodeID, Type: endpointTestType,
			TypeVersion: workflow.V(1), Position: workflow.Position{},
			Parameters: map[string]any{"method": n.method, "version": n.version, "path": n.path},
		})
	}
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            id, Name: id, Nodes: out,
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	}
}

// endpointTriggers stands in for internal/webhook.Extract the way
// pathLabelTriggers does, parsing the pattern with the real parser so the key
// the unique index sees is the production one.
func endpointTriggers(document workflow.Document) []repository.WebhookTrigger {
	triggers := make([]repository.WebhookTrigger, 0, len(document.Nodes))
	for _, node := range document.Nodes {
		if node.Type != endpointTestType {
			continue
		}
		method, _ := node.Parameters["method"].(string)
		version, _ := node.Parameters["version"].(string)
		path, _ := node.Parameters["path"].(string)
		pattern, err := apiroute.Parse(version, path)
		if err != nil {
			continue
		}
		triggers = append(triggers, repository.WebhookTrigger{
			NodeID: node.ID, NodeType: node.Type, Method: method, Path: pattern.Display,
			Endpoint: &repository.EndpointRoute{Version: pattern.Version, Pattern: pattern.Display, Key: pattern.Key},
		})
	}
	return triggers
}

func endpointCatalog() activationCatalog {
	catalog := pathLabelCatalog()
	catalog[endpointTestType] = workflow.NodeDefinition{
		Type: endpointTestType, Version: workflow.V(1),
		Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}},
	}
	return catalog
}

// newEndpointStore extracts both endpoint nodes and plain webhook nodes, so a
// test can show the two kinds kept apart.
func newEndpointStore(db *database.DB) *repository.GORMWorkflowStore {
	return repository.NewWorkflowStore(db.DB).WithWebhooks(func(document workflow.Document) []repository.WebhookTrigger {
		return append(endpointTriggers(document), pathLabelTriggers(document)...)
	})
}

func activateEndpoints(t *testing.T, store *repository.GORMWorkflowStore, tenant string, document workflow.Document) error {
	t.Helper()
	ctx := context.Background()
	scope := repository.TenantScope{ID: tenant}
	if _, err := store.SaveDraft(ctx, scope, document); err != nil {
		t.Fatalf("SaveDraft(%s/%s) error = %v", tenant, document.ID, err)
	}
	_, err := store.Activate(ctx, scope, document.ID, endpointCatalog())
	return err
}

var handleShape = regexp.MustCompile(`^[a-z2-7]{10}$`)

// A tenant's handle is minted once and then never changes, so every URL given
// out stays valid; two tenants never share one, and the reverse lookup names
// exactly the tenant it was minted for.
func TestEndpointHandleIsStablePerTenantAndUniqueAcrossTenants(t *testing.T) {
	// Not parallel: eachDriver's PostgreSQL cleanup removes every drv- tenant's
	// rows, so two of these running at once would delete each other's.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-ep1-%'`) })
		store := newEndpointStore(db)
		ctx := context.Background()

		first, err := store.EndpointHandle(ctx, repository.TenantScope{ID: "drv-ep1-a"})
		if err != nil {
			t.Fatalf("EndpointHandle(a) error = %v", err)
		}
		if !handleShape.MatchString(first) {
			t.Errorf("handle %q is not ten lowercase base32 characters", first)
		}
		again, err := store.EndpointHandle(ctx, repository.TenantScope{ID: "drv-ep1-a"})
		if err != nil || again != first {
			t.Errorf("second EndpointHandle(a) = %q, %v; want the same %q", again, err, first)
		}
		other, err := store.EndpointHandle(ctx, repository.TenantScope{ID: "drv-ep1-b"})
		if err != nil {
			t.Fatalf("EndpointHandle(b) error = %v", err)
		}
		if other == first {
			t.Fatalf("two tenants share handle %q", first)
		}

		for handle, want := range map[string]string{first: "drv-ep1-a", other: "drv-ep1-b"} {
			got, err := store.TenantForEndpointHandle(ctx, handle)
			if err != nil || got != want {
				t.Errorf("TenantForEndpointHandle(%q) = %q, %v; want %q", handle, got, err, want)
			}
		}
		for _, unknown := range []string{"", "aaaaaaaaaa", "drv-ep1-a", first + "x", "AAAAAAAAAA"} {
			if got, err := store.TenantForEndpointHandle(ctx, unknown); err == nil {
				t.Errorf("TenantForEndpointHandle(%q) = %q, want an error", unknown, got)
			}
		}
		if _, err := store.EndpointHandle(ctx, repository.TenantScope{}); err == nil {
			t.Error("EndpointHandle with no tenant = nil error, want refusal")
		}
	})
}

// A workspace has at most one host, a host names at most one workspace, and a
// host another holds is refused with nothing changed. Its own test rather
// than a case of TestEndpointHandleIsStablePerTenantAndUniqueAcrossTenants:
// a host is set and cleared by the workspace, a handle never changes.
func TestEndpointHostIsOnePerWorkspaceAndHeldByOne(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_hosts WHERE tenant_id LIKE 'drv-eh1-%'`) })
		store := newEndpointStore(db)
		ctx := context.Background()
		a, b := repository.TenantScope{ID: "drv-eh1-a"}, repository.TenantScope{ID: "drv-eh1-b"}
		hostsOf := func() map[string]string {
			t.Helper()
			all, err := store.EndpointHosts(ctx)
			if err != nil {
				t.Fatalf("EndpointHosts() error = %v", err)
			}
			own := map[string]string{}
			for _, held := range all {
				if strings.HasPrefix(held.TenantID, "drv-eh1-") {
					own[held.Host] = held.TenantID
				}
			}
			return own
		}

		if err := store.SetEndpointHost(ctx, a, repository.EndpointHostClaim{Host: "eh1-a.example.test"}); err != nil {
			t.Fatalf("SetEndpointHost(a) error = %v", err)
		}
		if err := store.SetEndpointHost(ctx, a, repository.EndpointHostClaim{Host: "eh1-a2.example.test"}); err != nil {
			t.Fatalf("SetEndpointHost(a) again error = %v", err)
		}
		if err := store.SetEndpointHost(ctx, b, repository.EndpointHostClaim{Host: "eh1-b.example.test"}); err != nil {
			t.Fatalf("SetEndpointHost(b) error = %v", err)
		}
		if err := store.SetEndpointHost(ctx, b, repository.EndpointHostClaim{Host: "eh1-a2.example.test"}); !errors.Is(err, repository.ErrEndpointHostTaken) {
			t.Fatalf("SetEndpointHost(b, a's host) = %v, want ErrEndpointHostTaken", err)
		}
		if err := store.SetEndpointHost(ctx, a, repository.EndpointHostClaim{Host: "eh1-a2.example.test"}); err != nil {
			t.Fatalf("SetEndpointHost(a, its own host) error = %v", err)
		}
		want := map[string]string{"eh1-a2.example.test": "drv-eh1-a", "eh1-b.example.test": "drv-eh1-b"}
		if got := hostsOf(); !reflect.DeepEqual(got, want) {
			t.Errorf("hosts = %v, want %v: the replaced host is gone, and the refused change changed nothing", got, want)
		}
		if err := store.ClearEndpointHost(ctx, a); err != nil {
			t.Fatalf("ClearEndpointHost(a) error = %v", err)
		}
		if err := store.ClearEndpointHost(ctx, a); err != nil {
			t.Fatalf("ClearEndpointHost(a) with none error = %v", err)
		}
		if err := store.SetEndpointHost(ctx, b, repository.EndpointHostClaim{Host: "eh1-a2.example.test"}); err != nil {
			t.Fatalf("SetEndpointHost(b, a cleared host) error = %v", err)
		}
		if got := hostsOf(); !reflect.DeepEqual(got, map[string]string{"eh1-a2.example.test": "drv-eh1-b"}) {
			t.Errorf("hosts = %v, want only b at the host a cleared", got)
		}
		// A claim that names the holder takes the host from it, and from nobody
		// else, and says that it was proven.
		if err := store.SetEndpointHost(ctx, a, repository.EndpointHostClaim{Host: "eh1-a2.example.test", Proven: true, From: "drv-eh1-c"}); !errors.Is(err, repository.ErrEndpointHostTaken) {
			t.Fatalf("SetEndpointHost(a, from another) = %v, want ErrEndpointHostTaken", err)
		}
		if err := store.SetEndpointHost(ctx, a, repository.EndpointHostClaim{Host: "eh1-a2.example.test", Proven: true, From: "drv-eh1-b"}); err != nil {
			t.Fatalf("SetEndpointHost(a, from b) error = %v", err)
		}
		if got := hostsOf(); !reflect.DeepEqual(got, map[string]string{"eh1-a2.example.test": "drv-eh1-a"}) {
			t.Errorf("hosts = %v, want the host with a alone", got)
		}
		all, err := store.EndpointHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, held := range all {
			if held.TenantID == "drv-eh1-a" && held.ProvenAt == nil {
				t.Error("a proven host is not kept as one")
			}
		}
		if err := store.RemoveEndpointHost(ctx, "eh1-a2.example.test"); err != nil {
			t.Fatalf("RemoveEndpointHost() error = %v", err)
		}
		if err := store.RemoveEndpointHost(ctx, "eh1-a2.example.test"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("RemoveEndpointHost() again = %v, want ErrNotFound", err)
		}
		if err := store.SetEndpointHost(ctx, repository.TenantScope{}, repository.EndpointHostClaim{Host: "eh1-x.example.test"}); err == nil {
			t.Error("SetEndpointHost with no tenant = nil error, want refusal")
		}
	})
}

// Endpoints lists one tenant's endpoint bindings and nothing else: not plain
// webhooks, and never another tenant's endpoint on the very same pattern.
func TestEndpointsListsOnlyTheTenantsOwnEndpoints(t *testing.T) {
	// Not parallel: eachDriver's PostgreSQL cleanup removes every drv- tenant's
	// rows, so two of these running at once would delete each other's.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-ep2-%'`) })
		store := newEndpointStore(db)
		ctx := context.Background()

		shared := endpointDocument("ep2_wf_users",
			endpointNode{nodeID: "list", method: "GET", version: "v1", path: "/users"},
			endpointNode{nodeID: "get", method: "GET", version: "v1", path: "/users/:id"},
		)
		if err := activateEndpoints(t, store, "drv-ep2-a", shared); err != nil {
			t.Fatalf("activate in tenant-a: %v", err)
		}
		// The same document and patterns in another tenant are not a conflict:
		// each tenant has its own handle, so the URLs differ.
		other := shared
		other.ID = "ep2_wf_users_b"
		if err := activateEndpoints(t, store, "drv-ep2-b", other); err != nil {
			t.Fatalf("activate the same patterns in tenant-b: %v", err)
		}

		got, err := store.Endpoints(ctx, repository.TenantScope{ID: "drv-ep2-a"})
		if err != nil {
			t.Fatalf("Endpoints(a) error = %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("Endpoints(a) = %d bindings (%#v), want 2", len(got), got)
		}
		for _, binding := range got {
			if binding.TenantID != "drv-ep2-a" || binding.WorkflowID != "ep2_wf_users" {
				t.Errorf("Endpoints(a) returned %s/%s", binding.TenantID, binding.WorkflowID)
			}
			if binding.Endpoint == nil || binding.Endpoint.Version != "v1" {
				t.Errorf("binding %s has endpoint %#v, want v1", binding.NodeID, binding.Endpoint)
			}
		}
		if got[0].Endpoint.Pattern != "/v1/users" || got[1].Endpoint.Pattern != "/v1/users/:id" {
			t.Errorf("order = %q, %q; want /v1/users then /v1/users/:id", got[0].Endpoint.Pattern, got[1].Endpoint.Pattern)
		}

		// A plain webhook of the same tenant is not an endpoint, and an empty
		// tenant lists nothing rather than everything.
		if err := activateEndpoints(t, store, "drv-ep2-a", pathLabelDocument("ep2_wf_hook", "hook",
			pathLabelTrigger{nodeID: "hook", method: "POST", path: "users"})); err != nil {
			t.Fatalf("activate a plain webhook: %v", err)
		}
		got, err = store.Endpoints(ctx, repository.TenantScope{ID: "drv-ep2-a"})
		if err != nil || len(got) != 2 {
			t.Errorf("Endpoints(a) after a plain webhook = %d, %v; want still 2", len(got), err)
		}
		none, err := store.Endpoints(ctx, repository.TenantScope{ID: "drv-ep2-c"})
		if err != nil || len(none) != 0 {
			t.Errorf("Endpoints(c) = %#v, %v; want none", none, err)
		}
		if _, err := store.Endpoints(ctx, repository.TenantScope{}); err == nil {
			t.Error("Endpoints with no tenant = nil error, want refusal")
		}
	})
}

// Two workflows of one tenant cannot answer the same method on patterns that
// match the same requests: /users/:id and /users/:userId are one route. The
// refusal is the 409 webhook conflicts already get, it names the workflow
// already answering, and it leaves that workflow serving.
func TestEndpointConflictWithinOneTenant(t *testing.T) {
	// Not parallel: eachDriver's PostgreSQL cleanup removes every drv- tenant's
	// rows, so two of these running at once would delete each other's.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-ep3-%'`) })
		store := newEndpointStore(db)
		ctx := context.Background()

		owner := endpointDocument("ep3_wf_owner", endpointNode{nodeID: "get", method: "GET", version: "v1", path: "/users/:id"})
		if err := activateEndpoints(t, store, "drv-ep3-a", owner); err != nil {
			t.Fatalf("activate owner: %v", err)
		}

		claimant := endpointDocument("ep3_wf_claimant", endpointNode{nodeID: "get", method: "GET", version: "v1", path: "/users/:userId"})
		err := activateEndpoints(t, store, "drv-ep3-a", claimant)
		if !errors.Is(err, repository.ErrWebhookPathClaimed) {
			t.Fatalf("Activate(claimant) error = %v, want ErrWebhookPathClaimed", err)
		}
		var conflict *repository.EndpointConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("Activate(claimant) error = %v, want *EndpointConflictError", err)
		}
		if conflict.WorkflowID != "ep3_wf_owner" || conflict.Method != "GET" || conflict.Pattern != "/v1/users/:userId" {
			t.Errorf("conflict = %#v, want GET /v1/users/:userId held by wf_owner", conflict)
		}
		if bindings, _ := store.WebhookRoutes(ctx, repository.TenantScope{ID: "drv-ep3-a"}, "ep3_wf_claimant"); len(bindings) != 0 {
			t.Errorf("refused activation left %#v behind", bindings)
		}

		// What is not a conflict: another method on the same pattern, another
		// version, a literal beside the parameter, and re-activating the owner.
		for _, ok := range []workflow.Document{
			endpointDocument("ep3_wf_delete", endpointNode{nodeID: "del", method: "DELETE", version: "v1", path: "/users/:id"}),
			endpointDocument("ep3_wf_v2", endpointNode{nodeID: "get", method: "GET", version: "v2", path: "/users/:id"}),
			endpointDocument("ep3_wf_me", endpointNode{nodeID: "me", method: "GET", version: "v1", path: "/users/me"}),
			owner,
		} {
			if err := activateEndpoints(t, store, "drv-ep3-a", ok); err != nil {
				t.Errorf("Activate(%s) error = %v, want it allowed", ok.ID, err)
			}
		}
		listed, err := store.Endpoints(ctx, repository.TenantScope{ID: "drv-ep3-a"})
		if err != nil || len(listed) != 4 {
			t.Errorf("Endpoints(a) = %d, %v; want 4", len(listed), err)
		}
	})
}

// Deactivating a workflow stops its endpoints from being listed, which is
// what the router reads, so a deactivated endpoint stops answering.
func TestDeactivatedEndpointsAreNotListed(t *testing.T) {
	// Not parallel: eachDriver's PostgreSQL cleanup removes every drv- tenant's
	// rows, so two of these running at once would delete each other's.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-ep4-%'`) })
		store := newEndpointStore(db)
		ctx := context.Background()
		scope := repository.TenantScope{ID: "drv-ep4-a"}

		document := endpointDocument("ep4_wf_users", endpointNode{nodeID: "list", method: "GET", version: "", path: "/users"})
		if err := activateEndpoints(t, store, "drv-ep4-a", document); err != nil {
			t.Fatalf("activate: %v", err)
		}
		listed, err := store.Endpoints(ctx, scope)
		if err != nil || len(listed) != 1 || listed[0].Endpoint.Pattern != "/users" || listed[0].Endpoint.Version != "" {
			t.Fatalf("Endpoints = %#v, %v; want one unversioned /users", listed, err)
		}
		if _, err := store.Deactivate(ctx, scope, "ep4_wf_users"); err != nil {
			t.Fatalf("Deactivate() error = %v", err)
		}
		if listed, err := store.Endpoints(ctx, scope); err != nil || len(listed) != 0 {
			t.Errorf("Endpoints after deactivation = %#v, %v; want none", listed, err)
		}
	})
}

// Two workspaces that take each other's host at the same moment both get it or
// are told it is taken. PostgreSQL ended one of them as a deadlock.
func TestOneWorkspaceSetsItsHostManyTimesAtOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_hosts WHERE tenant_id LIKE 'drv-eh3-%'`) })
		store := newEndpointStore(db)
		tenant := repository.TenantScope{ID: "drv-eh3-a"}
		for round := range 10 {
			host := fmt.Sprintf("eh3-%d.example.test", round)
			var group errgroup.Group
			for range 8 {
				group.Go(func() error {
					return store.SetEndpointHost(t.Context(), tenant, repository.EndpointHostClaim{Host: host})
				})
			}
			if err := group.Wait(); err != nil {
				t.Fatalf("round %d: SetEndpointHost() = %v; nobody else has the host", round, err)
			}
		}
	})
}

func TestTwoWorkspacesTakeEachOthersHost(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		clean := func() { db.Exec(`DELETE FROM endpoint_hosts WHERE tenant_id LIKE 'drv-eh2-%'`) }
		t.Cleanup(clean)
		store := newEndpointStore(db)
		hosts := [2]string{"eh2-a.example.test", "eh2-b.example.test"}
		tenants := [2]repository.TenantScope{{ID: "drv-eh2-a"}, {ID: "drv-eh2-b"}}
		for range 20 {
			clean()
			for i := range tenants {
				if err := store.SetEndpointHost(t.Context(), tenants[i], repository.EndpointHostClaim{Host: hosts[i]}); err != nil {
					t.Fatal(err)
				}
			}
			var wait sync.WaitGroup
			var errs [2]error
			for i := range tenants {
				wait.Go(func() {
					errs[i] = store.SetEndpointHost(t.Context(), tenants[i], repository.EndpointHostClaim{Host: hosts[1-i], Proven: true, From: tenants[1-i].ID})
				})
			}
			wait.Wait()
			for _, err := range errs {
				if err != nil && !errors.Is(err, repository.ErrEndpointHostTaken) {
					t.Fatalf("SetEndpointHost() = %v", err)
				}
			}
		}
	})
}

// A database that is away is no workspace without a handle: the router answers
// 503 to the one and 404 to the other.
func TestAHandleThatCannotBeReadIsUnavailable(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := newEndpointStore(db).EndpointHandle(ctx, repository.TenantScope{ID: "drv-eh3-a"}); !errors.Is(err, repository.ErrUnavailable) {
			t.Errorf("EndpointHandle() = %v, want ErrUnavailable", err)
		}
	})
}
