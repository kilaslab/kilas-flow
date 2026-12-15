package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/nodes"
)

// withInternalListLoaders wires the two internal list loaders production
// registers (cmd/kilasflow/main.go): every workflow of the tenant, and every
// data table of the tenant, and the credential lookup the endpoint needs.
// The default auth harness wires none of them.
func withInternalListLoaders(t *testing.T, engineOut **datastore.Engine) func(*api.Deps) {
	return func(deps *api.Deps) {
		engine, err := datastore.NewEngine(deps.DB.(*database.DB), "")
		if err != nil {
			t.Fatalf("datastore.NewEngine() error = %v", err)
		}
		*engineOut = engine
		deps.Datastores = engine
		workflows := deps.Workflows.(*repository.GORMWorkflowStore)
		resolver := loadoptions.NewResolver(safehttp.DefaultPolicy(), time.Minute)
		if err := resolver.RegisterInternal(nodes.WorkflowListLoader, loadoptions.Workflows(
			func(ctx context.Context, tenant repository.TenantScope) ([]loadoptions.WorkflowOption, error) {
				page, err := workflows.ListSummaries(ctx, tenant, repository.WorkflowFilter{Limit: repository.MaxWorkflowPageSize})
				if err != nil {
					return nil, err
				}
				listed := make([]loadoptions.WorkflowOption, 0, len(page.Workflows))
				for _, candidate := range page.Workflows {
					listed = append(listed, loadoptions.WorkflowOption{ID: candidate.ID, Name: candidate.Name, Active: candidate.Active})
				}
				return listed, nil
			})); err != nil {
			t.Fatalf("register workflow loader: %v", err)
		}
		if err := resolver.RegisterInternal(loadoptions.DatastoreListLoader, loadoptions.Datastores(
			func(ctx context.Context, tenantID string) ([]loadoptions.DatastoreOption, error) {
				found, err := engine.ListDatastores(ctx, tenantID)
				if err != nil {
					return nil, err
				}
				listed := make([]loadoptions.DatastoreOption, 0, len(found))
				for _, candidate := range found {
					listed = append(listed, loadoptions.DatastoreOption{ID: candidate.ID, Name: candidate.Name})
				}
				return listed, nil
			})); err != nil {
			t.Fatalf("register datastore loader: %v", err)
		}
		deps.OptionLoader = resolver
		credentialStore := deps.Credentials.(*repository.GORMCredentialStore)
		deps.CredentialResolverFor = func(tenant repository.TenantScope) loadoptions.CredentialResolver {
			return credentialLookup{store: credentialStore, tenant: tenant}
		}
	}
}

// optionValues runs a list-mode load-options call and returns the option
// values, failing on any status but want.
func optionValues(t *testing.T, server *authenticatedAPI, key, nodeType, property string, body map[string]any, want int) []string {
	t.Helper()
	request := map[string]any{"property": property, "mode": "list"}
	for name, value := range body {
		request[name] = value
	}
	got := server.call(t, http.MethodPost, "/api/v1/node-types/"+nodeType+"/load-options", key, request)
	if got.Code != want {
		t.Fatalf("load-options %s.%s = %d, want %d (body: %s)", nodeType, property, got.Code, want, got.Body)
	}
	if want != http.StatusOK {
		return nil
	}
	var decoded struct {
		Options []struct {
			Value string `json:"value"`
		} `json:"options"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode load-options: %v (body: %s)", err, got.Body)
	}
	values := make([]string, 0, len(decoded.Options))
	for _, option := range decoded.Options {
		values = append(values, option.Value)
	}
	return values
}

func containsValue(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestABoundKeysOptionListsHoldToItsOwnWorkflow(t *testing.T) {
	var engine *datastore.Engine
	server, keys := newAuthenticatedAPIWith(t, withInternalListLoaders(t, &engine), "acme")
	tenantKey := keys["acme"]
	mine := server.createWorkflowAs(t, tenantKey, "Bound")
	sibling := server.createWorkflowAs(t, tenantKey, "Sibling")
	table, err := engine.Create(context.Background(), "acme", "salaries", []datastore.ColumnInput{{Name: "amount", Type: "number"}})
	if err != nil {
		t.Fatalf("create datastore: %v", err)
	}

	bound := mintScopedKey(t, server, tenantKey, "bound reader", map[string]any{
		"scopes": []string{"workflow:read", "datastore:read"}, "workflowId": mine,
	})

	// With no workflowId in the body, which is how the refusal used to be
	// side-stepped, the list is the key's own workflow only.
	listed := optionValues(t, server, bound, nodes.ExecuteWorkflowNodeType, "workflowId", nil, http.StatusOK)
	if containsValue(listed, sibling) || !containsValue(listed, mine) || len(listed) != 1 {
		t.Errorf("bound key workflow list = %v, want only its own workflow %s", listed, mine)
	}
	if tables := optionValues(t, server, bound, nodes.DatastoreNodeType, "dataTableId", nil, http.StatusOK); len(tables) != 0 {
		t.Errorf("bound key data table list = %v, want none (it is refused GET /datastores)", tables)
	}
	// Naming its own workflow is the same answer.
	if same := optionValues(t, server, bound, nodes.ExecuteWorkflowNodeType, "workflowId", map[string]any{"workflowId": mine}, http.StatusOK); len(same) != 1 || same[0] != mine {
		t.Errorf("bound key naming its own workflow = %v, want [%s]", same, mine)
	}
	// Naming another one is refused, not quietly narrowed.
	optionValues(t, server, bound, nodes.ExecuteWorkflowNodeType, "workflowId", map[string]any{"workflowId": sibling}, http.StatusForbidden)
	optionValues(t, server, bound, nodes.DatastoreNodeType, "dataTableId", map[string]any{"workflowId": sibling}, http.StatusForbidden)

	// The tenant's own key and an unbound scoped key are the tenant: both see
	// every workflow and table.
	unbound := mintScopedKey(t, server, tenantKey, "tenant reader", map[string]any{
		"scopes": []string{"workflow:read", "datastore:read"},
	})
	for name, key := range map[string]string{"tenant key": tenantKey, "unbound scoped key": unbound} {
		all := optionValues(t, server, key, nodes.ExecuteWorkflowNodeType, "workflowId", nil, http.StatusOK)
		if !containsValue(all, mine) || !containsValue(all, sibling) {
			t.Errorf("%s workflow list = %v, want both %s and %s", name, all, mine, sibling)
		}
		if tables := optionValues(t, server, key, nodes.DatastoreNodeType, "dataTableId", nil, http.StatusOK); !containsValue(tables, table.ID) {
			t.Errorf("%s data table list = %v, want %s", name, tables, table.ID)
		}
	}
}
