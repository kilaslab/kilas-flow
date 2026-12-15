package repository_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// An activation made under WithoutEndpointOverlap may not serve an endpoint
// that matches some of the requests another workflow's endpoint answers, in
// either direction, unless the workflow already served it. Any other caller
// may, as before: the router picks the more specific route between the
// tenant's own workflows.
func TestEndpointOverlapPolicy(t *testing.T) {
	// Not parallel: eachDriver's PostgreSQL cleanup removes every drv- tenant's
	// rows, so two of these running at once would delete each other's.
	eachDriver(t, func(t *testing.T, db *database.DB) {
		t.Cleanup(func() { db.Exec(`DELETE FROM endpoint_handles WHERE tenant_id LIKE 'drv-ep9-%'`) })
		store := newEndpointStore(db)
		tenant := "drv-ep9-a"
		scope := repository.TenantScope{ID: tenant}

		save := func(t *testing.T, document workflow.Document, metadata map[string]string) {
			t.Helper()
			var err error
			if metadata == nil {
				_, err = store.SaveDraft(context.Background(), scope, document)
			} else {
				_, err = store.SaveDraftWithMetadata(context.Background(), scope, document, metadata)
			}
			if err != nil {
				t.Fatalf("SaveDraft(%s) error = %v", document.ID, err)
			}
		}
		activate := func(ctx context.Context, id string) error {
			_, err := store.Activate(ctx, scope, id, endpointCatalog())
			return err
		}
		confined := repository.WithoutEndpointOverlap(context.Background())
		refusedAsOverlap := func(t *testing.T, err error, pattern string) {
			t.Helper()
			var conflict *repository.EndpointConflictError
			if !errors.As(err, &conflict) || !errors.Is(err, repository.ErrWebhookPathClaimed) {
				t.Fatalf("error = %v, want an *EndpointConflictError", err)
			}
			if !conflict.Overlap || conflict.WorkflowID != "" || conflict.Pattern != pattern || conflict.Method != "GET" {
				t.Fatalf("conflict = %#v, want an overlap on GET %s naming no workflow", conflict, pattern)
			}
			if strings.Contains(err.Error(), "ep9_") {
				t.Fatalf("error %q names a workflow", err)
			}
		}

		// Customer b's workflow serves /v1/users/:id and /v1/orders/mine.
		save(t, endpointDocument("ep9_b",
			endpointNode{nodeID: "user", method: "GET", version: "v1", path: "/users/:id"},
			endpointNode{nodeID: "mine", method: "GET", version: "v1", path: "/orders/mine"},
		), map[string]string{"customer": "b"})
		if err := activate(context.Background(), "ep9_b"); err != nil {
			t.Fatalf("activate b: %v", err)
		}

		t.Run("a literal over another folder's parameter is refused", func(t *testing.T) {
			save(t, endpointDocument("ep9_a_me", endpointNode{nodeID: "me", method: "GET", version: "v1", path: "/users/me"}),
				map[string]string{"customer": "a"})
			refusedAsOverlap(t, activate(confined, "ep9_a_me"), "/v1/users/me")
			if routes, _ := store.WebhookRoutes(context.Background(), scope, "ep9_a_me"); len(routes) != 0 {
				t.Fatalf("refused activation left %#v behind", routes)
			}
		})

		t.Run("a parameter under another workflow's literal is allowed", func(t *testing.T) {
			// /v1/orders/mine still reaches b: the literal wins.
			save(t, endpointDocument("ep9_a_any", endpointNode{nodeID: "any", method: "GET", version: "v1", path: "/orders/:id"}),
				map[string]string{"customer": "a"})
			if err := activate(confined, "ep9_a_any"); err != nil {
				t.Fatalf("activate: %v", err)
			}
		})

		t.Run("the first segment that differs decides", func(t *testing.T) {
			save(t, endpointDocument("ep9_b_report", endpointNode{nodeID: "report", method: "GET", version: "v1", path: "/:kind/report"}),
				map[string]string{"customer": "b"})
			if err := activate(context.Background(), "ep9_b_report"); err != nil {
				t.Fatalf("activate b's report: %v", err)
			}
			// /v1/sales/report would reach /v1/sales/:period, which wins at
			// the first segment.
			save(t, endpointDocument("ep9_a_sales", endpointNode{nodeID: "sales", method: "GET", version: "v1", path: "/sales/:period"}),
				map[string]string{"customer": "a"})
			refusedAsOverlap(t, activate(confined, "ep9_a_sales"), "/v1/sales/:period")
			// /v1/:area/report is the same shape: the named conflict, which
			// the HTTP boundary does not name to a confined caller.
			save(t, endpointDocument("ep9_a_area", endpointNode{nodeID: "area", method: "GET", version: "v1", path: "/:area/report"}),
				map[string]string{"customer": "a"})
			var conflict *repository.EndpointConflictError
			if err := activate(confined, "ep9_a_area"); !errors.As(err, &conflict) || conflict.Overlap || conflict.WorkflowID != "ep9_b_report" {
				t.Fatalf("error = %v, want the same-shape conflict", err)
			}
		})

		t.Run("a path of only parameters is refused", func(t *testing.T) {
			for _, path := range []string{"/:a", "/:a/:b"} {
				save(t, endpointDocument("ep9_a_catchall", endpointNode{nodeID: "all", method: "GET", version: "v9", path: path}),
					map[string]string{"customer": "a"})
				err := activate(confined, "ep9_a_catchall")
				var unanchored *repository.EndpointUnanchoredError
				if !errors.As(err, &unanchored) || !errors.Is(err, repository.ErrEndpointUnanchored) || unanchored.Method != "GET" {
					t.Fatalf("activate %s: error = %v, want *EndpointUnanchoredError", path, err)
				}
			}
			// The tenant may activate one, and a session may then publish it
			// again unchanged.
			if err := activate(context.Background(), "ep9_a_catchall"); err != nil {
				t.Fatalf("activate as the tenant: %v", err)
			}
			if err := activate(confined, "ep9_a_catchall"); err != nil {
				t.Fatalf("re-activating a kept catch-all: %v", err)
			}
		})

		t.Run("one overlapping endpoint refuses the whole activation", func(t *testing.T) {
			save(t, endpointDocument("ep9_a_mixed",
				endpointNode{nodeID: "fine", method: "GET", version: "v1", path: "/invoices"},
				endpointNode{nodeID: "bad", method: "GET", version: "v1", path: "/users/me"},
			), map[string]string{"customer": "a"})
			refusedAsOverlap(t, activate(confined, "ep9_a_mixed"), "/v1/users/me")
			if routes, _ := store.WebhookRoutes(context.Background(), scope, "ep9_a_mixed"); len(routes) != 0 {
				t.Fatalf("refused activation left %#v behind", routes)
			}
		})

		t.Run("what does not overlap is allowed", func(t *testing.T) {
			for _, document := range []workflow.Document{
				endpointDocument("ep9_a_post", endpointNode{nodeID: "post", method: "POST", version: "v1", path: "/users/me"}),
				endpointDocument("ep9_a_v2", endpointNode{nodeID: "v2", method: "GET", version: "v2", path: "/users/me"}),
				endpointDocument("ep9_a_deeper", endpointNode{nodeID: "deep", method: "GET", version: "v1", path: "/users/me/settings"}),
				endpointDocument("ep9_a_other", endpointNode{nodeID: "other", method: "GET", version: "v1", path: "/payments/theirs"}),
			} {
				save(t, document, map[string]string{"customer": "a"})
				if err := activate(confined, document.ID); err != nil {
					t.Errorf("activate %s: %v", document.ID, err)
				}
			}
		})

		t.Run("an endpoint the workflow already served may stay", func(t *testing.T) {
			// The tenant activates a workflow beside b's /users/:id ...
			save(t, endpointDocument("ep9_kept", endpointNode{nodeID: "me", method: "GET", version: "v1", path: "/users/self"}),
				map[string]string{"customer": "a"})
			if err := activate(context.Background(), "ep9_kept"); err != nil {
				t.Fatalf("activate as the tenant: %v", err)
			}
			// ... and a confined caller publishes it again, endpoint unchanged:
			// what the tenant set up stays.
			if err := activate(confined, "ep9_kept"); err != nil {
				t.Fatalf("re-activating a kept endpoint: %v", err)
			}
			// A new overlapping endpoint in the same revision is still refused,
			// and the refusal leaves the kept one serving.
			save(t, endpointDocument("ep9_kept",
				endpointNode{nodeID: "me", method: "GET", version: "v1", path: "/users/self"},
				endpointNode{nodeID: "new", method: "GET", version: "v1", path: "/users/new"},
			), nil)
			refusedAsOverlap(t, activate(confined, "ep9_kept"), "/v1/users/new")
			routes, _ := store.WebhookRoutes(context.Background(), scope, "ep9_kept")
			if len(routes) != 1 {
				t.Fatalf("after the refusal the workflow serves %#v, want its one kept endpoint", routes)
			}
		})

		t.Run("re-activating a workflow does not count its own endpoints", func(t *testing.T) {
			save(t, endpointDocument("ep9_a_self",
				endpointNode{nodeID: "param", method: "GET", version: "v1", path: "/self/:id/x"},
				endpointNode{nodeID: "lit", method: "GET", version: "v1", path: "/self/me/x"},
			), map[string]string{"customer": "a"})
			for range 2 {
				if err := activate(confined, "ep9_a_self"); err != nil {
					t.Fatalf("activate self: %v", err)
				}
			}
		})

		t.Run("an unconfined caller may overlap any workflow", func(t *testing.T) {
			save(t, endpointDocument("ep9_owner_me", endpointNode{nodeID: "me", method: "GET", version: "v1", path: "/users/me"}), nil)
			if err := activate(context.Background(), "ep9_owner_me"); err != nil {
				t.Fatalf("activate as the tenant: %v", err)
			}
		})

		t.Run("the same shape is still the named conflict", func(t *testing.T) {
			save(t, endpointDocument("ep9_same", endpointNode{nodeID: "same", method: "GET", version: "v1", path: "/users/:userId"}), nil)
			err := activate(context.Background(), "ep9_same")
			var conflict *repository.EndpointConflictError
			if !errors.As(err, &conflict) || conflict.Overlap || conflict.WorkflowID != "ep9_b" {
				t.Fatalf("error = %#v, want the named conflict with ep9_b", err)
			}
		})
	})
}
